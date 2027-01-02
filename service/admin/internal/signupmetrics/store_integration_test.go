//go:build integration

package signupmetrics

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// TestActivationFunnelAndAttributionAgainstPostgres verifies the real
// signup-attribution read model against a migrated PostgreSQL database:
//   - the funnel counts only account_type=1 human users in the cohort window;
//   - admin, test, agent and @test.local accounts are excluded;
//   - each stage is cumulative for the same signup cohort;
//   - attribution lookup works by both internal and public account id;
//   - an unattributed real human is grouped under the unknown channel.
func TestActivationFunnelAndAttributionAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for signup metrics integration tests")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()

	uniq := time.Now().UTC().UnixNano()
	cohortAt := time.Now().UTC().Add(72 * time.Hour).Truncate(time.Microsecond).Add(time.Duration(uniq%997) * time.Microsecond)
	// Internal account ids must be numeric: mail.mailboxes.owner_account_id
	// enforces ^[0-9]+$ (or a public id) in production schema.
	humanID := fmt.Sprintf("%d", uniq)
	humanPublic := fmt.Sprintf("hum_%022d", uniq%1_000_000_000_000_000_000)
	otherID := fmt.Sprintf("%d", uniq+1)
	otherPublic := fmt.Sprintf("hum_%022d", (uniq+1)%1_000_000_000_000_000_000)
	adminID := fmt.Sprintf("%d", uniq+2)
	adminPublic := fmt.Sprintf("hum_%022d", (uniq+2)%1_000_000_000_000_000_000)
	testID := fmt.Sprintf("%d", uniq+3)
	testPublic := fmt.Sprintf("hum_%022d", (uniq+3)%1_000_000_000_000_000_000)
	synthID := fmt.Sprintf("%d", uniq+4)
	synthPublic := fmt.Sprintf("hum_%022d", (uniq+4)%1_000_000_000_000_000_000)
	flaggedID := fmt.Sprintf("%d", uniq+5)
	flaggedPublic := fmt.Sprintf("hum_%022d", (uniq+5)%1_000_000_000_000_000_000)
	agentID := fmt.Sprintf("%d", uniq+6)
	agentPublic := fmt.Sprintf("agt_%022d", uniq%1_000_000_000_000_000_000)
	adminAgentID := fmt.Sprintf("%d", uniq+7)
	adminAgentPublic := fmt.Sprintf("agt_%022d", (uniq+1)%1_000_000_000_000_000_000)
	messageID := uniq
	adminMessageID := uniq + 1
	address := fmt.Sprintf("it-utm-%d@agtsi.xyz", uniq)
	prefix := fmt.Sprintf("it-utm-%d", uniq)
	if len(prefix) > 32 {
		prefix = prefix[:32]
		address = prefix + "@agtsi.xyz"
	}

	seededAccounts := []string{humanID, otherID, adminID, testID, synthID, flaggedID, agentID, adminAgentID}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = db.ExecContext(cleanupCtx, `delete from mail.mail_messages where mailbox_id in (select id from mail.mailboxes where owner_account_id = any($1::text[]))`, seededAccounts)
		_, _ = db.ExecContext(cleanupCtx, `delete from mail.mailboxes where owner_account_id = any($1::text[])`, seededAccounts)
		_, _ = db.ExecContext(cleanupCtx, `delete from messages where message_id = any($1::bigint[])`, []int64{messageID, adminMessageID})
		_, _ = db.ExecContext(cleanupCtx, `delete from accounts where account_id = any($1::text[])`, seededAccounts)
	})

	// Real human accounts in the cohort window: one attributed, one unknown.
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, public_id, account_type, email_normalized, created_at)
values
  ($1, $2, 1, $3, $4),
  ($5, $6, 1, $7, $4),
  ($8, $9, 0, $10, $4),
  ($11, $12, 3, $13, $4),
  ($14, $15, 1, $16, $4),
  ($17, $18, 1, $19, $4),
  ($20, $21, 2, '', $4),
  ($22, $23, 2, '', $4)`,
		humanID, humanPublic, fmt.Sprintf("it-utm-%d@example.test", uniq), cohortAt,
		otherID, otherPublic, fmt.Sprintf("it-utm-other-%d@example.test", uniq),
		adminID, adminPublic, fmt.Sprintf("it-utm-admin-%d@example.test", uniq),
		testID, testPublic, fmt.Sprintf("it-utm-test-%d@example.test", uniq),
		synthID, synthPublic, fmt.Sprintf("it-utm-synth-%d@test.local", uniq),
		flaggedID, flaggedPublic, fmt.Sprintf("it-utm-flagged-%d@example.test", uniq),
		agentID, agentPublic,
		adminAgentID, adminAgentPublic,
	); err != nil {
		t.Fatalf("seed accounts: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into account_signup_attribution (account_id, signup_origin, utm_source, utm_medium, utm_campaign, referrer)
values ($1, 'agtim.io', 'hackernews', 'launch', 'first-users-2027-01', 'https://news.ycombinator.com/item'),
       ($2, 'mail.agtim.io', 'youtube', 'launch', 'first-users-2027-01', ''),
       ($3, 'mail.agtim.io', 'producthunt', 'launch', 'first-users-2027-01', ''),
       ($4, 'mail.agtim.io', 'youtube', 'launch', 'first-users-2027-01', '')`,
		humanID, adminID, testID, flaggedID); err != nil {
		t.Fatalf("seed attribution: %v", err)
	}
	if _, err := db.ExecContext(ctx, `insert into account_internal_flags (account_id) values ($1)`, flaggedID); err != nil {
		t.Fatalf("seed internal flag: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into agent_owners (agent_account_id, owner_account_id)
values ($1, $2), ($3, $4)`, agentID, humanID, adminAgentID, adminID); err != nil {
		t.Fatalf("seed agent owners: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into messages (message_id, client_msg_id, sender_account_id, conversation_id, seq, conversation_type, content_type, content, payload_hash)
values ($1, 'it-utm-msg', $2, $3, 1, 1, 1, '{}'::jsonb, 'it'),
       ($4, 'it-utm-admin-msg', $5, $6, 1, 1, 1, '{}'::jsonb, 'it')`,
		messageID, humanID, fmt.Sprintf("it-utm-conv-%d", uniq),
		adminMessageID, adminID, fmt.Sprintf("it-utm-admin-conv-%d", uniq)); err != nil {
		t.Fatalf("seed messages: %v", err)
	}
	var mailboxID string
	if err := db.QueryRowContext(ctx, `
insert into mail.mailboxes (owner_account_id, address, prefix, domain)
values ($1, $2, $3, 'agtsi.xyz') returning id::text`, humanID, address, prefix).Scan(&mailboxID); err != nil {
		t.Fatalf("seed mailbox: %v", err)
	}
	if _, err := db.ExecContext(ctx, `insert into mail.mail_messages (mailbox_id, direction) values ($1::uuid, 'inbound')`, mailboxID); err != nil {
		t.Fatalf("seed inbound mail: %v", err)
	}

	store, err := New(dsn)
	if err != nil {
		t.Fatalf("build store: %v", err)
	}
	rows, err := store.ActivationFunnel(ctx, cohortAt, cohortAt.Add(time.Microsecond))
	if err != nil {
		t.Fatalf("ActivationFunnel: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("funnel rows = %+v, want attributed row + unknown row", rows)
	}
	bySource := map[string]ChannelFunnel{}
	for _, row := range rows {
		bySource[row.UTMSource] = row
	}
	got, ok := bySource["hackernews"]
	if !ok {
		t.Fatalf("missing hackernews row: %+v", rows)
	}
	if got.SignupOrigin != "agtim.io" || got.UTMMedium != "launch" || got.UTMCampaign != "first-users-2027-01" ||
		got.Signups != 1 || got.OwnsAgent != 1 || got.FirstMessage != 1 || got.MailboxClaimed != 1 || got.FirstInboundEmail != 1 || got.Activated != 1 {
		t.Fatalf("attributed funnel row = %+v", got)
	}
	unknown, ok := bySource[""]
	if !ok {
		t.Fatalf("missing unknown channel row: %+v", rows)
	}
	if unknown.Signups != 1 || unknown.OwnsAgent != 0 || unknown.FirstMessage != 0 || unknown.MailboxClaimed != 0 || unknown.FirstInboundEmail != 0 || unknown.Activated != 0 {
		t.Fatalf("unknown channel row = %+v", unknown)
	}
	for _, row := range rows {
		if row.SignupOrigin == "mail.agtim.io" || row.UTMSource == "youtube" || row.UTMSource == "producthunt" {
			t.Fatalf("admin/test accounts were counted in the real funnel: %+v", row)
		}
	}

	attrs, err := store.Attributions(ctx, []string{humanPublic, humanID, otherPublic, "hum_missing_account"})
	if err != nil {
		t.Fatalf("Attributions: %v", err)
	}
	for _, ref := range []string{humanPublic, humanID} {
		attr, ok := attrs[ref]
		if !ok || attr.UTMSource != "hackernews" || attr.SignupOrigin != "agtim.io" {
			t.Fatalf("attribution[%s] = %+v, ok=%v", ref, attr, ok)
		}
	}
	if attr, ok := attrs[otherPublic]; !ok || attr.SignupOrigin != "" || attr.UTMSource != "" {
		t.Fatalf("unattributed human lookup = %+v, ok=%v", attr, ok)
	}
	if _, ok := attrs["hum_missing_account"]; ok {
		t.Fatal("unknown account should be absent from the attribution map")
	}
}
