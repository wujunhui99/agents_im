//go:build integration

package store

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

// TestPostgresStoreEndToEnd is the opt-in PostgreSQL integration test. It is
// excluded from the default test build by the integration build tag and skips
// unless MAILBOX_TEST_DATABASE_URL points at a disposable database that already
// has migration 044_mailbox.sql applied. It never reads DATABASE_URL, so a
// normal service environment cannot be used accidentally.
func TestPostgresStoreEndToEnd(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("MAILBOX_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("MAILBOX_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	postgres, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(postgres.Close)

	nonce := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	const domain = "mailbox-it.test"
	agentA := "agt_it_a_" + nonce
	agentB := "agt_it_b_" + nonce
	agentC := "agt_it_c_" + nonce
	prefixA := "ita-" + nonce
	prefixB := "itb-" + nonce
	t.Cleanup(func() {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancelCleanup()
		if _, err := postgres.pool.Exec(cleanupCtx,
			`delete from mail.mailboxes where agent_id = any($1::text[])`,
			[]string{agentA, agentB, agentC},
		); err != nil {
			t.Logf("cleanup integration mailboxes: %v", err)
		}
	})

	svc := service.New(postgres, service.Options{Domain: domain})
	mailboxA, err := svc.Claim(ctx, agentA, prefixA)
	if err != nil {
		t.Fatalf("Claim A: %v", err)
	}
	if mailboxA.ID == uuid.Nil || mailboxA.Address != prefixA+"@"+domain || mailboxA.CreatedAt.IsZero() {
		t.Fatalf("unexpected mailbox A: %#v", mailboxA)
	}
	if again, err := svc.Claim(ctx, agentA, prefixA); err != nil || again.ID != mailboxA.ID {
		t.Fatalf("idempotent claim = %#v, %v; want id %v", again, err, mailboxA.ID)
	}
	if _, err := svc.Claim(ctx, agentA, prefixB); !integrationError(err, service.CodeAlreadyExists, "prefix") {
		t.Fatalf("same-agent different-prefix error = %v", err)
	}
	mailboxB, err := svc.Claim(ctx, agentB, prefixB)
	if err != nil {
		t.Fatalf("Claim B: %v", err)
	}
	if _, err := svc.Claim(ctx, agentC, prefixA); !integrationError(err, service.CodeAlreadyExists, "prefix") {
		t.Fatalf("cross-agent address conflict error = %v", err)
	}

	initialSubject := "IT inbound " + nonce
	bodyText := "Integration body text"
	attachment := []byte("fake attachment bytes for integration test")
	raw := integrationInboundRaw(
		strings.ToUpper(mailboxA.Address)+", nobody-"+nonce+"@"+domain+", outsider@example.com",
		mailboxB.Address+", "+strings.ToUpper(mailboxA.Address),
		initialSubject,
		nonce,
		bodyText,
		attachment,
	)
	result, err := svc.Inbound(ctx, raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 2 || result.Ignored != 2 {
		t.Fatalf("Inbound result = %+v, want delivered=2 ignored=2", result)
	}

	// Verify the bytes and metadata actually landed in PostgreSQL through the
	// JSONB and BYTEA columns.
	var (
		rawStored      []byte
		rawSize        int
		subject        string
		snippet        string
		direction      string
		attachmentsRaw []byte
		headersRaw     []byte
		toRaw          []byte
		ccRaw          []byte
		readAt         *time.Time
	)
	if err := postgres.pool.QueryRow(ctx, `
select raw_mime, raw_size_bytes, subject, snippet, direction,
       attachments, headers, to_addresses, cc_addresses, read_at
from mail.mail_messages
where mailbox_id = $1`, mailboxA.ID).Scan(
		&rawStored,
		&rawSize,
		&subject,
		&snippet,
		&direction,
		&attachmentsRaw,
		&headersRaw,
		&toRaw,
		&ccRaw,
		&readAt,
	); err != nil {
		t.Fatalf("query stored message: %v", err)
	}
	if !bytes.Equal(rawStored, raw) {
		t.Fatal("raw_mime differs from the signed request bytes")
	}
	if rawSize != len(raw) {
		t.Fatalf("raw_size_bytes = %d, want %d", rawSize, len(raw))
	}
	if subject != initialSubject || direction != "inbound" || snippet != bodyText {
		t.Fatalf("stored subject/direction/snippet = %q/%q/%q", subject, direction, snippet)
	}
	if readAt != nil {
		t.Fatalf("new message read_at = %v, want null", readAt)
	}
	var storedAttachments []service.Attachment
	if err := json.Unmarshal(attachmentsRaw, &storedAttachments); err != nil {
		t.Fatalf("decode stored attachments: %v", err)
	}
	if len(storedAttachments) != 1 || storedAttachments[0].Filename != "report.pdf" ||
		storedAttachments[0].ContentType != "application/pdf" ||
		storedAttachments[0].Size != int64(len(attachment)) {
		t.Fatalf("stored attachments = %#v", storedAttachments)
	}
	var storedHeaders map[string][]string
	if err := json.Unmarshal(headersRaw, &storedHeaders); err != nil {
		t.Fatalf("decode stored headers: %v", err)
	}
	if len(storedHeaders["Subject"]) == 0 {
		t.Fatalf("stored headers lost Subject: %#v", storedHeaders)
	}
	var storedTo, storedCc []string
	if err := json.Unmarshal(toRaw, &storedTo); err != nil {
		t.Fatalf("decode stored to: %v", err)
	}
	if err := json.Unmarshal(ccRaw, &storedCc); err != nil {
		t.Fatalf("decode stored cc: %v", err)
	}
	if len(storedTo) != 3 || storedTo[0] != mailboxA.Address || len(storedCc) != 2 || storedCc[0] != mailboxB.Address {
		t.Fatalf("stored to/cc = %v / %v", storedTo, storedCc)
	}

	// Add three messages only to A so pagination and mailbox isolation are
	// exercised on real mail_seq ordering.
	for i := 0; i < 3; i++ {
		simple := []byte(fmt.Sprintf(
			"From: sender@example.com\r\nTo: %s\r\nSubject: page-%d %s\r\n\r\npage body %d",
			mailboxA.Address, i, nonce, i,
		))
		delivered, err := svc.Inbound(ctx, simple)
		if err != nil {
			t.Fatalf("Inbound page %d: %v", i, err)
		}
		if delivered.Delivered != 1 || delivered.Ignored != 0 {
			t.Fatalf("Inbound page %d result = %+v", i, delivered)
		}
	}

	page1, err := svc.ListInbox(ctx, agentA, service.InboxQuery{Limit: "2"})
	if err != nil {
		t.Fatalf("ListInbox page 1: %v", err)
	}
	if len(page1.Messages) != 2 || page1.NextCursor == "" ||
		page1.Messages[0].Subject != "page-2 "+nonce ||
		page1.Messages[1].Subject != "page-1 "+nonce {
		t.Fatalf("page 1 = %#v", page1)
	}
	page2, err := svc.ListInbox(ctx, agentA, service.InboxQuery{Limit: "2", Cursor: page1.NextCursor})
	if err != nil {
		t.Fatalf("ListInbox page 2: %v", err)
	}
	if len(page2.Messages) != 2 || page2.NextCursor != "" ||
		page2.Messages[0].Subject != "page-0 "+nonce ||
		page2.Messages[1].Subject != initialSubject {
		t.Fatalf("page 2 = %#v", page2)
	}
	initialA := page2.Messages[1]
	if !initialA.HasAttachments || initialA.ReadAt != nil ||
		initialA.ID == uuid.Nil || initialA.Seq <= 0 {
		t.Fatalf("initial message projection = %#v", initialA)
	}

	pageB, err := svc.ListInbox(ctx, agentB, service.InboxQuery{Limit: "50"})
	if err != nil {
		t.Fatalf("ListInbox B: %v", err)
	}
	if len(pageB.Messages) != 1 || pageB.Messages[0].Subject != initialSubject || pageB.Messages[0].ReadAt != nil {
		t.Fatalf("B inbox = %#v", pageB.Messages)
	}
	initialB := pageB.Messages[0]

	// A cannot read B's message id, and that probe must not mark B's copy.
	if _, err := svc.GetMessage(ctx, agentA, service.ExternalMessageID(initialB.ID)); !integrationError(err, service.CodeNotFound, "") {
		t.Fatalf("cross-mailbox read error = %v", err)
	}
	if pageB, err := svc.ListInbox(ctx, agentB, service.InboxQuery{Limit: "50", UnreadOnly: "true"}); err != nil {
		t.Fatalf("B unread after probe: %v", err)
	} else if len(pageB.Messages) != 1 {
		t.Fatalf("B copy was marked read by A's probe: %#v", pageB.Messages)
	}

	readA, err := svc.GetMessage(ctx, agentA, service.ExternalMessageID(initialA.ID))
	if err != nil {
		t.Fatalf("GetMessage A: %v", err)
	}
	if readA.ReadAt == nil || readA.ID != initialA.ID ||
		readA.Subject != initialSubject || readA.TextBody != bodyText ||
		readA.Cc == nil || readA.FromAddress != "sender@example.com" {
		t.Fatalf("read message A = %#v", readA)
	}
	if len(readA.Attachments) != 1 || readA.Attachments[0].Filename != "report.pdf" {
		t.Fatalf("read attachments = %#v", readA.Attachments)
	}
	readAgain, err := svc.GetMessage(ctx, agentA, service.ExternalMessageID(initialA.ID))
	if err != nil {
		t.Fatalf("second GetMessage A: %v", err)
	}
	if readAgain.ReadAt == nil || !readAgain.ReadAt.Equal(*readA.ReadAt) {
		t.Fatalf("second read changed read_at: %v -> %v", readA.ReadAt, readAgain.ReadAt)
	}
	unreadA, err := svc.ListInbox(ctx, agentA, service.InboxQuery{Limit: "50", UnreadOnly: "true"})
	if err != nil {
		t.Fatalf("A unread: %v", err)
	}
	if len(unreadA.Messages) != 3 {
		t.Fatalf("A unread count = %d, want 3", len(unreadA.Messages))
	}
	for _, message := range unreadA.Messages {
		if message.Subject == initialSubject {
			t.Fatal("read message still appears under unread_only")
		}
	}
	readB, err := svc.GetMessage(ctx, agentB, service.ExternalMessageID(initialB.ID))
	if err != nil || readB.ReadAt == nil {
		t.Fatalf("GetMessage B = %#v, %v", readB, err)
	}
	rawB, err := svc.Inbound(ctx, raw)
	if err != nil || rawB.Delivered != 2 || rawB.Ignored != 2 {
		t.Fatalf("second inbound delivery = %+v, %v", rawB, err)
	}
	// The retry creates another copy (no webhook dedupe); this documents the
	// MVP behavior verified against PostgreSQL.
	allA, err := svc.ListInbox(ctx, agentA, service.InboxQuery{Limit: "50"})
	if err != nil {
		t.Fatalf("A all after retry: %v", err)
	}
	if len(allA.Messages) != 5 {
		t.Fatalf("A message count after retry = %d, want 5", len(allA.Messages))
	}
}

func integrationError(err error, code service.Code, field string) bool {
	var domainErr *service.Error
	if !errors.As(err, &domainErr) {
		return false
	}
	return domainErr.Code == code && domainErr.Field == field
}

func integrationInboundRaw(to, cc, subject, nonce, bodyText string, attachment []byte) []byte {
	const boundary = "integration-boundary"
	lines := []string{
		"From: Sender <sender@example.com>",
		"To: " + to,
		"Cc: " + cc,
		"Subject: " + subject,
		"Message-ID: <" + nonce + "@mailbox-it.test>",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="integration-boundary"`,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte(bodyText)),
		"--" + boundary,
		"Content-Type: application/pdf",
		`Content-Disposition: attachment; filename="report.pdf"`,
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString(attachment),
		"--" + boundary + "--",
		"",
	}
	return []byte(strings.Join(lines, "\r\n"))
}
