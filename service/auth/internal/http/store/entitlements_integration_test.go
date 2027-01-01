//go:build integration

package store

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/publicid"
)

func requireEntitlementSchema(t *testing.T, f *ownershipFixture) {
	t.Helper()
	var hasTable, hasColumn bool
	if err := f.db.QueryRowContext(f.ctx, `
select exists(select 1 from information_schema.tables
              where table_schema = current_schema() and table_name = 'agent_owner_entitlements')`).Scan(&hasTable); err != nil {
		t.Fatalf("check agent_owner_entitlements table: %v", err)
	}
	if err := f.db.QueryRowContext(f.ctx, `
select exists(select 1 from information_schema.columns
              where table_schema = current_schema() and table_name = 'agent_owners' and column_name = 'suspended_at')`).Scan(&hasColumn); err != nil {
		t.Fatalf("check agent_owners.suspended_at column: %v", err)
	}
	if !hasTable || !hasColumn {
		t.Skip("migration 055_agent_plan_entitlements.sql is not applied to this database")
	}
}

func (f *ownershipFixture) seedOwnedAgent(ownerAccountID, suffix string, createdAt time.Time) string {
	f.t.Helper()
	agentID := fmt.Sprintf("it-ent-%d-%s", f.uniq, suffix)
	publicID, err := publicid.New(publicid.KindAgt)
	if err != nil {
		f.t.Fatalf("mint agent public id: %v", err)
	}
	if _, err := f.db.ExecContext(f.ctx, `
insert into accounts (account_id, public_id, account_type, email_normalized)
values ($1, $2, 2, '')`, agentID, publicID); err != nil {
		f.t.Fatalf("seed agent account: %v", err)
	}
	if _, err := f.db.ExecContext(f.ctx, `
insert into agent_owners (agent_account_id, owner_account_id, created_at)
values ($1, $2, $3)`, agentID, ownerAccountID, createdAt); err != nil {
		f.t.Fatalf("seed agent owner: %v", err)
	}
	f.agents = append(f.agents, agentID)
	return agentID
}

func (f *ownershipFixture) suspendedAt(agentAccountID string) *time.Time {
	f.t.Helper()
	var at *time.Time
	if err := f.db.QueryRowContext(f.ctx, `select suspended_at from agent_owners where agent_account_id = $1`, agentAccountID).Scan(&at); err != nil {
		f.t.Fatalf("read suspended_at: %v", err)
	}
	return at
}

func TestAgentOwnerEntitlementSyncReconcilePostgres(t *testing.T) {
	f := newOwnershipFixture(t)
	requireEntitlementSchema(t, f)
	human := f.newHuman("ent")
	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	agents := make([]string, 0, 5)
	// a3 and a4 share created_at so agent_account_id breaks the tie.
	for i := 0; i < 5; i++ {
		created := base.Add(time.Duration(i) * time.Minute)
		if i == 4 {
			created = base.Add(3 * time.Minute)
		}
		agents = append(agents, f.seedOwnedAgent(human.AccountID, fmt.Sprintf("a%d", i+1), created))
	}
	now := time.Now().UTC()
	starts := now.Add(-time.Hour)
	expires := now.Add(time.Hour)
	input := AgentEntitlementInput{
		OwnerPublicID: human.PublicID, SubscriptionID: "sub_it_1", AgentSeats: 0,
		Status: AgentEntitlementStatusActive, StartsAt: starts, ExpiresAt: expires, IdempotencyKey: fmt.Sprintf("it-key-1-%d", f.uniq),
	}
	result, err := f.st.UpsertAgentOwnerEntitlementAndReconcile(f.ctx, input, 3, now)
	if err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	if result.EffectiveAgentLimit != 3 || len(result.SuspendedAgents) != 2 {
		t.Fatalf("first reconcile limit=%d suspended=%v", result.EffectiveAgentLimit, result.SuspendedAgents)
	}
	if got := f.suspendedAt(agents[2]); got != nil {
		t.Fatalf("agent 3 suspended_at = %v, want nil", got)
	}
	firstAt := f.suspendedAt(agents[3])
	if firstAt == nil {
		t.Fatal("agent 4 must be suspended at limit 3")
	}
	if got := f.suspendedAt(agents[4]); got == nil {
		t.Fatal("agent 5 must be suspended at limit 3")
	}

	// New subscription with 1 paid seat (limit 4) unsuspends agent 4 and keeps
	// agent 5 suspended with its existing timestamp.
	input.SubscriptionID = "sub_it_2"
	input.AgentSeats = 1
	input.IdempotencyKey = fmt.Sprintf("it-key-2-%d", f.uniq)
	result, err = f.st.UpsertAgentOwnerEntitlementAndReconcile(f.ctx, input, 3, now)
	if err != nil {
		t.Fatalf("upgrade upsert: %v", err)
	}
	if result.EffectiveAgentLimit != 4 || len(result.SuspendedAgents) != 1 || result.SuspendedAgents[0] != f.suspendedPublicID(agents[4]) {
		t.Fatalf("upgrade reconcile limit=%d suspended=%v", result.EffectiveAgentLimit, result.SuspendedAgents)
	}
	if got := f.suspendedAt(agents[3]); got != nil {
		t.Fatalf("agent 4 still suspended after upgrade: %v", got)
	}
	if got := f.suspendedAt(agents[4]); got == nil || !got.Equal(*firstAt) {
		t.Fatalf("agent 5 suspended_at changed: %v -> %v", firstAt, got)
	}

	// Same key replay with a different payload returns the current state.
	replayInput := input
	replayInput.AgentSeats = 99
	replayInput.Status = AgentEntitlementStatusRevoked
	replay, err := f.st.UpsertAgentOwnerEntitlementAndReconcile(f.ctx, replayInput, 3, now)
	if err != nil {
		t.Fatalf("replay upsert: %v", err)
	}
	if replay.EffectiveAgentLimit != 4 || replay.Entitlement == nil || replay.Entitlement.AgentSeats != 1 || replay.Entitlement.Status != AgentEntitlementStatusActive {
		t.Fatalf("replay result = %+v", replay)
	}

	// Read paths reflect the active window and suspended state.
	if got, err := f.st.EffectiveAgentLimit(f.ctx, human.AccountID, 3, now); err != nil || got != 4 {
		t.Fatalf("EffectiveAgentLimit = %d err=%v, want 4", got, err)
	}
	if got, err := f.st.EffectiveAgentLimit(f.ctx, human.AccountID, 3, expires.Add(time.Second)); err != nil || got != 3 {
		t.Fatalf("expired EffectiveAgentLimit = %d err=%v, want 3", got, err)
	}
	if suspended, err := f.st.IsAgentSuspended(f.ctx, agents[4]); err != nil || !suspended {
		t.Fatalf("IsAgentSuspended(agent5) = %v err=%v, want true", suspended, err)
	}
	if suspended, err := f.st.IsAgentSuspended(f.ctx, agents[3]); err != nil || suspended {
		t.Fatalf("IsAgentSuspended(agent4) = %v err=%v, want false", suspended, err)
	}
	view, err := f.st.FindAgentOwnerEntitlement(f.ctx, human.PublicID, 3, now)
	if err != nil {
		t.Fatalf("FindAgentOwnerEntitlement: %v", err)
	}
	if view.EffectiveAgentLimit != 4 || view.Entitlement == nil || view.Entitlement.AgentSeats != 1 || len(view.SuspendedAgents) != 1 {
		t.Fatalf("FindAgentOwnerEntitlement = %+v", view)
	}

	// Reusing the same idempotency key for another owner is rejected.
	other := f.newHuman("ent2")
	conflictInput := input
	conflictInput.OwnerPublicID = other.PublicID
	if _, err := f.st.UpsertAgentOwnerEntitlementAndReconcile(f.ctx, conflictInput, 3, now); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("cross-owner idempotency error = %v, want ErrIdempotencyConflict", err)
	}
	if view, err := f.st.FindAgentOwnerEntitlement(f.ctx, other.PublicID, 3, now); err != nil || view.Entitlement != nil || view.EffectiveAgentLimit != 3 {
		t.Fatalf("other owner entitlement = %+v err=%v", view, err)
	}
}

func (f *ownershipFixture) suspendedPublicID(agentAccountID string) string {
	f.t.Helper()
	var publicID string
	if err := f.db.QueryRowContext(f.ctx, `select public_id from accounts where account_id = $1`, agentAccountID).Scan(&publicID); err != nil {
		f.t.Fatalf("read agent public id: %v", err)
	}
	return publicID
}

func TestEnsureAgentAndSaveGrantUsesPaidSeatsAndRejectsSuspendedPostgres(t *testing.T) {
	f := newOwnershipFixture(t)
	requireEntitlementSchema(t, f)
	human := f.newHuman("grant")
	now := time.Now().UTC()
	input := AgentEntitlementInput{
		OwnerPublicID: human.PublicID, SubscriptionID: "sub_it_grant", AgentSeats: 1,
		Status: AgentEntitlementStatusActive, StartsAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour),
		IdempotencyKey: fmt.Sprintf("it-grant-key-1-%d", f.uniq),
	}
	if _, err := f.st.UpsertAgentOwnerEntitlementAndReconcile(f.ctx, input, 3, now); err != nil {
		t.Fatalf("seed entitlement: %v", err)
	}
	clients := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		clientID := f.newDCRClient(fmt.Sprintf("ent%d", i+1))
		clients = append(clients, clientID)
		if _, err := f.grant(human, clientID, 3, AgentSelection{CreateNew: true}, f.newProvision(fmt.Sprintf("ent%d", i+1)), fmt.Sprintf("ent%d", i+1)); err != nil {
			t.Fatalf("grant %d with 1 paid seat: %v", i+1, err)
		}
	}
	if _, err := f.grant(human, f.newDCRClient("ent5"), 3, AgentSelection{CreateNew: true}, f.newProvision("ent5"), "ent5"); !errors.Is(err, ErrAgentQuotaExceeded) {
		t.Fatalf("fifth grant error = %v, want ErrAgentQuotaExceeded", err)
	}

	// Drop paid seats to 0: the newest owned Agent is suspended and cannot be re-authorized.
	input.AgentSeats = 0
	input.IdempotencyKey = fmt.Sprintf("it-grant-key-2-%d", f.uniq)
	if _, err := f.st.UpsertAgentOwnerEntitlementAndReconcile(f.ctx, input, 3, time.Now().UTC()); err != nil {
		t.Fatalf("revoke entitlement: %v", err)
	}
	newestAgentID := f.binding(human.AccountID, clients[3])
	if newestAgentID == "" {
		t.Fatal("newest client has no bound agent")
	}
	if _, err := f.grant(human, clients[3], 3, AgentSelection{AgentPublicID: f.suspendedPublicID(newestAgentID)}, AgentProvision{}, "reuse"); !errors.Is(err, ErrAgentSuspended) {
		t.Fatalf("re-authorize suspended agent error = %v, want ErrAgentSuspended", err)
	}
}
