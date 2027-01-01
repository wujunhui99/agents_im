//go:build integration

package credit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/publicid"
)

// creditTestLockKey serializes credit schema tests with the db-package
// migration test. go test runs package test binaries in parallel, and both touch
// credit.*; a session-level advisory lock keeps those two writers apart.
const creditTestLockKey int64 = 7040380001

// These tests need a PostgreSQL database with migrations 001..037 applied:
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55434/agents_im?sslmode=disable \
//	  go test -tags integration ./service/credit/... -count=1
//
// The helper applies 038 itself (twice, to prove idempotency), so the database
// only needs the pre-credit schema.

// TestMain holds one session-level advisory lock for the whole package so the
// db-package migration test (a separate test binary running in parallel) cannot
// apply 038 concurrently. Without it the two writers can deadlock on credit.*.
func TestMain(m *testing.M) {
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("AGENTS_IM_POSTGRES_DSN"))
	}
	if dsn == "" {
		os.Exit(m.Run())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "credit integration: parse dsn: %v\n", err)
		os.Exit(1)
	}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "credit integration: connect: %v\n", err)
		os.Exit(1)
	}
	if _, err := conn.Exec(ctx, `select pg_advisory_lock($1)`, creditTestLockKey); err != nil {
		fmt.Fprintf(os.Stderr, "credit integration: acquire advisory lock: %v\n", err)
		_ = conn.Close(ctx)
		os.Exit(1)
	}
	code := m.Run()
	unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 10*time.Second)
	_, _ = conn.Exec(unlockCtx, `select pg_advisory_unlock($1)`, creditTestLockKey)
	unlockCancel()
	_ = conn.Close(context.Background())
	os.Exit(code)
}

func integrationDSN(t *testing.T) string {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("AGENTS_IM_POSTGRES_DSN"))
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for credit integration tests")
	}
	return dsn
}

func applyCreditMigration(t *testing.T, dsn string) {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate test file")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))
	content, err := os.ReadFile(filepath.Join(root, "db", "migrations", "038_credit_service.sql"))
	if err != nil {
		t.Fatalf("read credit migration: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect for migration: %v", err)
	}
	defer conn.Close(ctx)
	for attempt := 1; attempt <= 2; attempt++ {
		if _, err := conn.Exec(ctx, string(content)); err != nil {
			t.Fatalf("apply credit migration (attempt %d): %v", attempt, err)
		}
	}
}

type testEnv struct {
	store     *PostgresStore
	service   *Service
	ownerType string
	ownerID   string
}

func newTestEnv(t *testing.T, ownerKind string) *testEnv {
	t.Helper()
	dsn := integrationDSN(t)
	applyCreditMigration(t, dsn)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := NewPostgresStore(ctx, dsn, "credit")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(store.Close)

	var kind publicid.Kind
	switch ownerKind {
	case "user":
		kind = publicid.KindHum
	case "agent":
		kind = publicid.KindAgt
	case "org":
		kind = publicid.KindOrg
	default:
		t.Fatalf("unknown owner kind %q", ownerKind)
	}
	ownerID, err := publicid.New(kind)
	if err != nil {
		t.Fatalf("mint owner id: %v", err)
	}

	env := &testEnv{
		store:     store,
		service:   NewService(store),
		ownerType: ownerKind,
		ownerID:   ownerID,
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if _, err := store.pool.Exec(cleanupCtx, `delete from credit.credit_account where owner_id = $1`, ownerID); err != nil {
			t.Logf("cleanup owner %s: %v", ownerID, err)
		}
	})
	return env
}

func (e *testEnv) grant(t *testing.T, amount string, days int, key string) GrantResult {
	t.Helper()
	return e.grantWithKind(t, string(GrantKindExpiring), amount, days, key)
}

func (e *testEnv) grantWithKind(t *testing.T, kind, amount string, days int, key string) GrantResult {
	t.Helper()
	result, err := e.service.Grant(context.Background(), GrantInput{
		OwnerType:      e.ownerType,
		OwnerID:        e.ownerID,
		Currency:       "USD",
		Amount:         amount,
		GrantKind:      kind,
		ExpiresInDays:  days,
		Reason:         "integration test",
		IdempotencyKey: key,
		OperatorID:     "tester",
	})
	if err != nil {
		t.Fatalf("grant %s (%s): %v", amount, kind, err)
	}
	e.assertInvariant(t)
	return result
}

func (e *testEnv) balance(t *testing.T) Account {
	t.Helper()
	result, err := e.service.Balance(context.Background(), BalanceInput{
		OwnerType: e.ownerType,
		OwnerID:   e.ownerID,
		Currency:  "USD",
	})
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	return result.Account
}

func (e *testEnv) spend(t *testing.T, amount, bizType, bizID string) (SpendResult, error) {
	t.Helper()
	return e.service.Spend(context.Background(), SpendInput{
		OwnerType:  e.ownerType,
		OwnerID:    e.ownerID,
		Currency:   "USD",
		Amount:     amount,
		BizType:    bizType,
		BizID:      bizID,
		Reason:     "integration test",
		OperatorID: "tester",
	})
}

func (e *testEnv) revoke(t *testing.T, amount, key string) (RevokeResult, error) {
	t.Helper()
	return e.service.Revoke(context.Background(), RevokeInput{
		OwnerType:      e.ownerType,
		OwnerID:        e.ownerID,
		Currency:       "USD",
		Amount:         amount,
		Reason:         "integration test",
		IdempotencyKey: key,
		OperatorID:     "tester",
	})
}

func (e *testEnv) assertInvariant(t *testing.T) {
	t.Helper()
	var violations int
	if err := e.store.pool.QueryRow(context.Background(), `
select count(*)
from credit.credit_account a
where a.owner_id = $1 and a.total_amount <> a.available_amount + a.frozen_amount + a.used_amount
`, e.ownerID).Scan(&violations); err != nil {
		t.Fatalf("check invariant: %v", err)
	}
	if violations != 0 {
		t.Fatalf("balance invariant violated for owner %s", e.ownerID)
	}
}

func (e *testEnv) grantMeta(t *testing.T, grantID string) (kind string, expiresAt *time.Time) {
	t.Helper()
	if err := e.store.pool.QueryRow(context.Background(), `
select grant_kind, expires_at from credit.credit_grant where grant_id = $1
`, grantID).Scan(&kind, &expiresAt); err != nil {
		t.Fatalf("read grant meta: %v", err)
	}
	return kind, expiresAt
}

func (e *testEnv) grantState(t *testing.T, grantID string) (available, used, expired, status string) {
	t.Helper()
	if err := e.store.pool.QueryRow(context.Background(), `
select available_amount::text, used_amount::text, expired_amount::text, status
from credit.credit_grant where grant_id = $1
`, grantID).Scan(&available, &used, &expired, &status); err != nil {
		t.Fatalf("read grant state: %v", err)
	}
	return available, used, expired, status
}

func (e *testEnv) ledgerCount(t *testing.T, bizType string) int {
	t.Helper()
	var count int
	if err := e.store.pool.QueryRow(context.Background(), `
select count(*)
from credit.credit_ledger l
join credit.credit_account a on a.account_id = l.account_id
where a.owner_id = $1 and l.biz_type = $2
`, e.ownerID, bizType).Scan(&count); err != nil {
		t.Fatalf("count ledger %s: %v", bizType, err)
	}
	return count
}

func (e *testEnv) expireGrant(t *testing.T, grantID string) {
	t.Helper()
	if _, err := e.store.pool.Exec(context.Background(), `
update credit.credit_grant set expires_at = now() - interval '1 minute' where grant_id = $1
`, grantID); err != nil {
		t.Fatalf("expire grant %s: %v", grantID, err)
	}
	// Keep the next_expiry_at invariant exactly as the service would: the
	// earliest active grant now points into the past.
	if _, err := e.store.pool.Exec(context.Background(), `
update credit.credit_account a
set next_expiry_at = (
  select min(g.expires_at) from credit.credit_grant g
  where g.account_id = a.account_id and g.status = 'active'
)
where a.account_id = (select account_id from credit.credit_grant where grant_id = $1)
`, grantID); err != nil {
		t.Fatalf("recompute next_expiry_at for %s: %v", grantID, err)
	}
}

func TestIntegrationGrantBalanceAndIdempotency(t *testing.T) {
	env := newTestEnv(t, "user")

	result := env.grant(t, "100", 28, "grant-1")
	if result.Replayed {
		t.Fatal("first grant must not be a replay")
	}
	if result.Account.Total != "100.0000" || result.Account.Available != "100.0000" {
		t.Fatalf("grant account = %+v", result.Account)
	}
	if result.Account.Used != "0.0000" || result.Account.Frozen != "0.0000" {
		t.Fatalf("grant used/frozen = %+v", result.Account)
	}

	account := env.balance(t)
	if account.Total != "100.0000" || account.Available != "100.0000" || account.Version != 1 {
		t.Fatalf("balance = %+v", account)
	}

	replayed := env.grant(t, "100", 28, "grant-1")
	if !replayed.Replayed {
		t.Fatal("same idempotency key must replay")
	}
	if replayed.Grant.GrantID != result.Grant.GrantID {
		t.Fatalf("replayed grant id = %s, want %s", replayed.Grant.GrantID, result.Grant.GrantID)
	}
	if replayed.Account.Total != "100.0000" || replayed.Account.Available != "100.0000" {
		t.Fatalf("replayed account = %+v", replayed.Account)
	}
	if got := env.ledgerCount(t, "grant"); got != 1 {
		t.Fatalf("grant ledger rows = %d, want 1", got)
	}
	env.assertInvariant(t)
}

func TestIntegrationBalanceCacheStaysConsistentWithWrites(t *testing.T) {
	env := newTestEnv(t, "user")
	env.grant(t, "10", 28, "cache-grant-1")

	// The first read fills the process cache. A write must invalidate it so the
	// very next read observes the write even though the TTL has not elapsed.
	if account := env.balance(t); account.Available != "10.0000" {
		t.Fatalf("balance after first grant = %+v", account)
	}
	if _, ok := env.store.balance.get(balanceCacheKey(env.ownerType, env.ownerID, "USD")); !ok {
		t.Fatal("balance read did not populate the snapshot cache")
	}

	env.grant(t, "5", 28, "cache-grant-2")
	if account := env.balance(t); account.Available != "15.0000" {
		t.Fatalf("balance after grant = %s, want 15.0000 (stale cache?)", account.Available)
	}

	if _, err := env.spend(t, "4", "mcp_call", "cache-spend-1"); err != nil {
		t.Fatalf("spend: %v", err)
	}
	if account := env.balance(t); account.Available != "11.0000" {
		t.Fatalf("balance after spend = %s, want 11.0000 (stale cache?)", account.Available)
	}

	if _, err := env.revoke(t, "1", "cache-revoke-1"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if account := env.balance(t); account.Available != "10.0000" {
		t.Fatalf("balance after revoke = %s, want 10.0000 (stale cache?)", account.Available)
	}
	env.assertInvariant(t)
}

func TestIntegrationLazyExpiryOnBalanceRead(t *testing.T) {
	env := newTestEnv(t, "user")
	result := env.grant(t, "10", 1, "grant-expire-read")
	env.expireGrant(t, result.Grant.GrantID)

	account := env.balance(t)
	if account.Total != "0.0000" || account.Available != "0.0000" || account.Used != "0.0000" {
		t.Fatalf("balance after expiry = %+v", account)
	}
	available, used, expired, status := env.grantState(t, result.Grant.GrantID)
	if available != "0.0000" || used != "0.0000" || expired != "10.0000" || status != "expired" {
		t.Fatalf("grant after expiry = available=%s used=%s expired=%s status=%s", available, used, expired, status)
	}
	if got := env.ledgerCount(t, "expire"); got != 1 {
		t.Fatalf("expire ledger rows = %d, want 1", got)
	}

	// A second read must not write a second expire row.
	_ = env.balance(t)
	if got := env.ledgerCount(t, "expire"); got != 1 {
		t.Fatalf("expire ledger rows after second read = %d, want 1", got)
	}
	env.assertInvariant(t)
}

func TestIntegrationLazyExpiryOnSpend(t *testing.T) {
	env := newTestEnv(t, "user")
	expiring := env.grant(t, "5", 1, "grant-expire-spend")
	_ = env.grant(t, "5", 10, "grant-future")
	env.expireGrant(t, expiring.Grant.GrantID)

	result, err := env.spend(t, "3", "mcp_call", "call-expire-spend")
	if err != nil {
		t.Fatalf("spend: %v", err)
	}
	if result.Account.Total != "5.0000" || result.Account.Available != "2.0000" || result.Account.Used != "3.0000" {
		t.Fatalf("account after expiry+spend = %+v", result.Account)
	}
	available, _, expired, status := env.grantState(t, expiring.Grant.GrantID)
	if available != "0.0000" || expired != "5.0000" || status != "expired" {
		t.Fatalf("expiring grant = available=%s expired=%s status=%s", available, expired, status)
	}
	if got := env.ledgerCount(t, "expire"); got != 1 {
		t.Fatalf("expire ledger rows = %d, want 1", got)
	}
	env.assertInvariant(t)
}

func TestIntegrationFEFO(t *testing.T) {
	env := newTestEnv(t, "user")
	late := env.grant(t, "5", 10, "grant-late")
	early := env.grant(t, "5", 1, "grant-early")

	result, err := env.spend(t, "6", "mcp_call", "call-fefo")
	if err != nil {
		t.Fatalf("spend: %v", err)
	}
	if len(result.Allocations) != 2 {
		t.Fatalf("allocations = %d, want 2", len(result.Allocations))
	}
	if result.Allocations[0].GrantID != early.Grant.GrantID || result.Allocations[0].Amount != "5.0000" {
		t.Fatalf("first allocation = %+v, want early grant 5", result.Allocations[0])
	}
	if result.Allocations[1].GrantID != late.Grant.GrantID || result.Allocations[1].Amount != "1.0000" {
		t.Fatalf("second allocation = %+v, want late grant 1", result.Allocations[1])
	}
	if result.Account.Total != "10.0000" || result.Account.Available != "4.0000" || result.Account.Used != "6.0000" {
		t.Fatalf("account after FEFO = %+v", result.Account)
	}

	earlyAvailable, earlyUsed, _, earlyStatus := env.grantState(t, early.Grant.GrantID)
	if earlyAvailable != "0.0000" || earlyUsed != "5.0000" || earlyStatus != "exhausted" {
		t.Fatalf("early grant = available=%s used=%s status=%s", earlyAvailable, earlyUsed, earlyStatus)
	}
	lateAvailable, lateUsed, _, lateStatus := env.grantState(t, late.Grant.GrantID)
	if lateAvailable != "4.0000" || lateUsed != "1.0000" || lateStatus != "active" {
		t.Fatalf("late grant = available=%s used=%s status=%s", lateAvailable, lateUsed, lateStatus)
	}
	env.assertInvariant(t)
}

func TestIntegrationRevokeFEFOAndIdempotency(t *testing.T) {
	env := newTestEnv(t, "user")
	early := env.grant(t, "5", 1, "grant-revoke-early")
	late := env.grant(t, "5", 10, "grant-revoke-late")

	result, err := env.revoke(t, "6", "revoke-1")
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if result.Revoked != "6.0000" {
		t.Fatalf("revoked = %s, want 6.0000", result.Revoked)
	}
	if result.Account.Total != "4.0000" || result.Account.Available != "4.0000" || result.Account.Used != "0.0000" {
		t.Fatalf("account after revoke = %+v", result.Account)
	}
	earlyAvailable, _, _, earlyStatus := env.grantState(t, early.Grant.GrantID)
	if earlyAvailable != "0.0000" || earlyStatus != "revoked" {
		t.Fatalf("early grant after revoke = available=%s status=%s", earlyAvailable, earlyStatus)
	}
	lateAvailable, _, _, lateStatus := env.grantState(t, late.Grant.GrantID)
	if lateAvailable != "4.0000" || lateStatus != "active" {
		t.Fatalf("late grant after revoke = available=%s status=%s", lateAvailable, lateStatus)
	}

	replayed, err := env.revoke(t, "6", "revoke-1")
	if err != nil {
		t.Fatalf("replayed revoke: %v", err)
	}
	if !replayed.Replayed || replayed.Account.Available != "4.0000" {
		t.Fatalf("replayed revoke = %+v", replayed)
	}
	if got := env.ledgerCount(t, "revoke"); got != 2 {
		t.Fatalf("revoke ledger rows = %d, want 2 (one per touched grant)", got)
	}

	_, err = env.revoke(t, "10", "revoke-too-much")
	var insufficient *InsufficientCreditError
	if !errors.As(err, &insufficient) {
		t.Fatalf("revoke over balance error = %v, want InsufficientCreditError", err)
	}
	account := env.balance(t)
	if account.Available != "4.0000" {
		t.Fatalf("balance changed after rejected revoke: %+v", account)
	}
	env.assertInvariant(t)
}

func TestIntegrationConcurrentSpendDoesNotOverdraw(t *testing.T) {
	env := newTestEnv(t, "agent")
	env.grant(t, "10", 28, "grant-concurrent")

	const attempts = 20
	var wait sync.WaitGroup
	wait.Add(attempts)
	results := make(chan error, attempts)
	for i := 0; i < attempts; i++ {
		go func(index int) {
			defer wait.Done()
			_, err := env.service.Spend(context.Background(), SpendInput{
				OwnerType: env.ownerType,
				OwnerID:   env.ownerID,
				Currency:  "USD",
				Amount:    "1",
				BizType:   "mcp_call",
				BizID:     "concurrent-" + time.Now().Format("150405.000000000") + "-" + intString(index),
			})
			results <- err
		}(i)
	}
	wait.Wait()
	close(results)

	success := 0
	insufficient := 0
	for err := range results {
		var creditErr *InsufficientCreditError
		switch {
		case err == nil:
			success++
		case errors.As(err, &creditErr):
			insufficient++
		default:
			t.Fatalf("unexpected spend error: %v", err)
		}
	}
	if success != 10 || insufficient != 10 {
		t.Fatalf("success=%d insufficient=%d, want 10/10", success, insufficient)
	}
	account := env.balance(t)
	if account.Total != "10.0000" || account.Available != "0.0000" || account.Used != "10.0000" {
		t.Fatalf("account after concurrent spends = %+v", account)
	}
	if got := env.ledgerCount(t, "mcp_call"); got != 10 {
		t.Fatalf("spend ledger rows = %d, want 10", got)
	}
	env.assertInvariant(t)
}

func TestIntegrationConcurrentIdempotentGrant(t *testing.T) {
	env := newTestEnv(t, "user")

	const attempts = 10
	var wait sync.WaitGroup
	wait.Add(attempts)
	type grantOutcome struct {
		result GrantResult
		err    error
	}
	outcomes := make(chan grantOutcome, attempts)
	for i := 0; i < attempts; i++ {
		go func() {
			defer wait.Done()
			result, err := env.service.Grant(context.Background(), GrantInput{
				OwnerType:      env.ownerType,
				OwnerID:        env.ownerID,
				Currency:       "USD",
				Amount:         "100",
				ExpiresInDays:  28,
				IdempotencyKey: "same-key",
			})
			outcomes <- grantOutcome{result: result, err: err}
		}()
	}
	wait.Wait()
	close(outcomes)

	var grantID string
	for outcome := range outcomes {
		if outcome.err != nil {
			t.Fatalf("concurrent grant: %v", outcome.err)
		}
		if grantID == "" {
			grantID = outcome.result.Grant.GrantID
		}
		if outcome.result.Grant.GrantID != grantID {
			t.Fatalf("grant ids differ: %s vs %s", outcome.result.Grant.GrantID, grantID)
		}
	}

	var grants int
	if err := env.store.pool.QueryRow(context.Background(), `
select count(*) from credit.credit_grant g
join credit.credit_account a on a.account_id = g.account_id
where a.owner_id = $1 and g.source_biz_id = 'same-key'
`, env.ownerID).Scan(&grants); err != nil {
		t.Fatalf("count grants: %v", err)
	}
	if grants != 1 {
		t.Fatalf("grant rows = %d, want 1", grants)
	}
	if got := env.ledgerCount(t, "grant"); got != 1 {
		t.Fatalf("grant ledger rows = %d, want 1", got)
	}
	account := env.balance(t)
	if account.Total != "100.0000" || account.Available != "100.0000" {
		t.Fatalf("account after concurrent grant = %+v", account)
	}
	env.assertInvariant(t)
}

func TestIntegrationLedgerPagination(t *testing.T) {
	env := newTestEnv(t, "user")
	env.grant(t, "10", 28, "grant-page")
	for i := 0; i < 5; i++ {
		if _, err := env.spend(t, "1", "mcp_call", "page-"+intString(i)); err != nil {
			t.Fatalf("spend %d: %v", i, err)
		}
	}

	seen := map[string]bool{}
	var cursor *LedgerCursor
	for page := 0; page < 10; page++ {
		result, err := env.service.Ledger(context.Background(), LedgerInput{
			OwnerType: env.ownerType,
			OwnerID:   env.ownerID,
			Currency:  "USD",
			Limit:     2,
			Cursor:    cursor,
		})
		if err != nil {
			t.Fatalf("ledger page %d: %v", page, err)
		}
		for _, item := range result.Items {
			if seen[item.TxID] {
				t.Fatalf("duplicate ledger item %s", item.TxID)
			}
			seen[item.TxID] = true
		}
		if result.NextCursor == "" {
			break
		}
		decoded, err := DecodeLedgerCursor(result.NextCursor)
		if err != nil {
			t.Fatalf("decode next cursor: %v", err)
		}
		cursor = &decoded
	}
	if len(seen) != 6 {
		t.Fatalf("ledger items = %d, want 6", len(seen))
	}
}

func TestIntegrationMissingAccountIsZeroAndNotCreated(t *testing.T) {
	env := newTestEnv(t, "user")

	account := env.balance(t)
	if account.AccountID != "" || account.Total != "0.0000" || account.Available != "0.0000" {
		t.Fatalf("missing balance = %+v", account)
	}
	page, err := env.service.Ledger(context.Background(), LedgerInput{
		OwnerType: env.ownerType,
		OwnerID:   env.ownerID,
		Currency:  "USD",
		Limit:     10,
	})
	if err != nil {
		t.Fatalf("missing ledger: %v", err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("missing ledger items = %d, want 0", len(page.Items))
	}
	var accounts int
	if err := env.store.pool.QueryRow(context.Background(), `
select count(*) from credit.credit_account where owner_id = $1
`, env.ownerID).Scan(&accounts); err != nil {
		t.Fatalf("count accounts: %v", err)
	}
	if accounts != 0 {
		t.Fatalf("reads created %d account rows", accounts)
	}
}

func (e *testEnv) nextExpiryAt(t *testing.T) *time.Time {
	t.Helper()
	var next *time.Time
	if err := e.store.pool.QueryRow(context.Background(), `
select next_expiry_at from credit.credit_account where owner_id = $1
`, e.ownerID).Scan(&next); err != nil {
		t.Fatalf("read next_expiry_at: %v", err)
	}
	return next
}

func (e *testEnv) grantExpiresAt(t *testing.T, grantID string) time.Time {
	t.Helper()
	var expires time.Time
	if err := e.store.pool.QueryRow(context.Background(), `
select expires_at from credit.credit_grant where grant_id = $1
`, grantID).Scan(&expires); err != nil {
		t.Fatalf("read grant expires_at: %v", err)
	}
	return expires
}

func (e *testEnv) forceExpire(t *testing.T, grantID, key string) (ForceExpireResult, error) {
	t.Helper()
	return e.service.ForceExpire(context.Background(), ForceExpireInput{
		OwnerType:      e.ownerType,
		OwnerID:        e.ownerID,
		Currency:       "USD",
		GrantID:        grantID,
		Reason:         "force expire test",
		IdempotencyKey: key,
		OperatorID:     "admin",
	})
}

func nearTime(t *testing.T, got time.Time, want time.Time) {
	t.Helper()
	if delta := got.Sub(want); delta < -2*time.Second || delta > 2*time.Second {
		t.Fatalf("timestamp %s differs from %s by %s", got, want, delta)
	}
}

func intString(value int) string {
	if value == 0 {
		return "0"
	}
	var digits []byte
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

func TestIntegrationNextExpiryAtMaintenance(t *testing.T) {
	env := newTestEnv(t, "user")
	early := env.grant(t, "5", 1, "next-early")
	next := env.nextExpiryAt(t)
	if next == nil {
		t.Fatal("next_expiry_at is null after grant")
	}
	nearTime(t, *next, env.grantExpiresAt(t, early.Grant.GrantID))

	late := env.grant(t, "5", 10, "next-late")
	next = env.nextExpiryAt(t)
	nearTime(t, *next, env.grantExpiresAt(t, early.Grant.GrantID))

	// Gate miss: a normal balance read must not enter the expiry path.
	_ = env.balance(t)
	if got := env.ledgerCount(t, "expire"); got != 0 {
		t.Fatalf("expire ledger rows before due = %d, want 0", got)
	}
	next = env.nextExpiryAt(t)
	nearTime(t, *next, env.grantExpiresAt(t, early.Grant.GrantID))

	// Force-expiring the earliest grant recomputes the pointer to the late grant.
	if _, err := env.forceExpire(t, early.Grant.GrantID, "next-force-early"); err != nil {
		t.Fatalf("force expire early: %v", err)
	}
	next = env.nextExpiryAt(t)
	if next == nil {
		t.Fatal("next_expiry_at is null with one active grant remaining")
	}
	nearTime(t, *next, env.grantExpiresAt(t, late.Grant.GrantID))

	if _, err := env.forceExpire(t, late.Grant.GrantID, "next-force-late"); err != nil {
		t.Fatalf("force expire late: %v", err)
	}
	if next := env.nextExpiryAt(t); next != nil {
		t.Fatalf("next_expiry_at = %s, want null after all grants expired", next)
	}
}

func TestIntegrationExpiryGateHitRecomputesStalePointer(t *testing.T) {
	env := newTestEnv(t, "user")
	grant := env.grant(t, "5", 28, "gate-stale")

	// Simulate a stale pointer: it says due but no grant is actually due. The
	// gate must enter the expiry path, find nothing, and recompute the pointer.
	if _, err := env.store.pool.Exec(context.Background(), `
update credit.credit_account set next_expiry_at = now() - interval '1 minute' where owner_id = $1
`, env.ownerID); err != nil {
		t.Fatalf("set stale next_expiry_at: %v", err)
	}
	_ = env.balance(t)
	if got := env.ledgerCount(t, "expire"); got != 0 {
		t.Fatalf("expire ledger rows = %d, want 0", got)
	}
	next := env.nextExpiryAt(t)
	if next == nil {
		t.Fatal("next_expiry_at was not recomputed")
	}
	nearTime(t, *next, env.grantExpiresAt(t, grant.Grant.GrantID))
}

func TestIntegrationForceExpireAllAndReplay(t *testing.T) {
	env := newTestEnv(t, "user")
	first := env.grant(t, "5", 1, "force-first")
	second := env.grant(t, "7", 10, "force-second")

	result, err := env.forceExpire(t, "", "force-all")
	if err != nil {
		t.Fatalf("force expire all: %v", err)
	}
	if result.Replayed {
		t.Fatal("first force expire must not replay")
	}
	if result.Expired != "12.0000" {
		t.Fatalf("expired = %s, want 12.0000", result.Expired)
	}
	if result.Account.Total != "0.0000" || result.Account.Available != "0.0000" {
		t.Fatalf("account after force expire = %+v", result.Account)
	}
	if next := env.nextExpiryAt(t); next != nil {
		t.Fatalf("next_expiry_at = %s, want null", next)
	}
	for _, grantID := range []string{first.Grant.GrantID, second.Grant.GrantID} {
		available, _, expired, status := env.grantState(t, grantID)
		if available != "0.0000" || status != "expired" || expired == "0.0000" {
			t.Fatalf("grant %s after force expire = available=%s expired=%s status=%s", grantID, available, expired, status)
		}
	}
	if got := env.ledgerCount(t, "expire"); got != 2 {
		t.Fatalf("expire ledger rows = %d, want 2", got)
	}

	replayed, err := env.forceExpire(t, "", "force-all")
	if err != nil {
		t.Fatalf("replayed force expire: %v", err)
	}
	if !replayed.Replayed || replayed.Expired != "12.0000" {
		t.Fatalf("replayed result = %+v", replayed)
	}
	if got := env.ledgerCount(t, "expire"); got != 2 {
		t.Fatalf("expire ledger rows after replay = %d, want 2", got)
	}
	env.assertInvariant(t)
}

func TestIntegrationForceExpireSingleGrantAndErrors(t *testing.T) {
	env := newTestEnv(t, "user")
	early := env.grant(t, "5", 1, "force-single-early")
	late := env.grant(t, "7", 10, "force-single-late")

	result, err := env.forceExpire(t, early.Grant.GrantID, "force-single")
	if err != nil {
		t.Fatalf("force expire single: %v", err)
	}
	if result.Expired != "5.0000" || result.Account.Total != "7.0000" || result.Account.Available != "7.0000" {
		t.Fatalf("force expire single result = %+v", result)
	}
	available, _, _, status := env.grantState(t, early.Grant.GrantID)
	if available != "0.0000" || status != "expired" {
		t.Fatalf("early grant = available=%s status=%s", available, status)
	}
	lateAvailable, _, _, lateStatus := env.grantState(t, late.Grant.GrantID)
	if lateAvailable != "7.0000" || lateStatus != "active" {
		t.Fatalf("late grant = available=%s status=%s", lateAvailable, lateStatus)
	}

	_, err = env.forceExpire(t, "grt_AAAAAAAAAAAAAAAAAAAAAA", "force-unknown-grant")
	if apperror.HTTPStatus(err) != 404 {
		t.Fatalf("unknown grant error = %v, want 404", err)
	}

	empty := newTestEnv(t, "user")
	_, err = empty.forceExpire(t, "", "force-missing-account")
	if apperror.HTTPStatus(err) != 404 {
		t.Fatalf("missing account error = %v, want 404", err)
	}
}

func TestIntegrationReconcile(t *testing.T) {
	env := newTestEnv(t, "user")
	env.grant(t, "10", 28, "reconcile-grant")
	if _, err := env.spend(t, "3", "mcp_call", "reconcile-spend"); err != nil {
		t.Fatalf("spend: %v", err)
	}
	if _, err := env.revoke(t, "2", "reconcile-revoke"); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	result, err := env.service.Reconcile(context.Background(), ReconcileInput{
		OwnerType: "user", OwnerID: env.ownerID, Currency: "USD",
	})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if !result.Consistent {
		t.Fatalf("reconcile reported inconsistency: %+v", result)
	}
	if result.Ledger.Total != "8.0000" || result.Ledger.Available != "5.0000" || result.Ledger.Used != "3.0000" {
		t.Fatalf("ledger balance = %+v", result.Ledger)
	}
	if result.Entries != 3 {
		t.Fatalf("ledger entries = %d, want 3", result.Entries)
	}

	// Introduce a real account/ledger drift (invariant still holds) and verify
	// reconcile reports it without fixing it.
	if _, err := env.store.pool.Exec(context.Background(), `
update credit.credit_account
set total_amount = total_amount + 1,
    available_amount = available_amount + 1,
    expiring_available = expiring_available + 1
where owner_id = $1
`, env.ownerID); err != nil {
		t.Fatalf("corrupt account: %v", err)
	}
	result, err = env.service.Reconcile(context.Background(), ReconcileInput{
		OwnerType: "user", OwnerID: env.ownerID, Currency: "USD",
	})
	if err != nil {
		t.Fatalf("reconcile corrupted: %v", err)
	}
	if result.Consistent {
		t.Fatal("reconcile did not detect the injected drift")
	}
	if result.Differences.Total != "1.0000" || result.Differences.Available != "1.0000" ||
		result.Differences.Used != "0.0000" || result.Differences.Frozen != "0.0000" {
		t.Fatalf("differences = %+v", result.Differences)
	}
}

func TestIntegrationReconcileDoesNotExpire(t *testing.T) {
	env := newTestEnv(t, "user")
	grant := env.grant(t, "5", 1, "reconcile-no-expire")
	env.expireGrant(t, grant.Grant.GrantID)

	result, err := env.service.Reconcile(context.Background(), ReconcileInput{
		OwnerType: "user", OwnerID: env.ownerID, Currency: "USD",
	})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if !result.Consistent || result.Account.Available != "5.0000" {
		t.Fatalf("read-only reconcile changed state: %+v", result)
	}
	if got := env.ledgerCount(t, "expire"); got != 0 {
		t.Fatalf("reconcile wrote %d expire rows, want 0", got)
	}
	_, _, _, status := env.grantState(t, grant.Grant.GrantID)
	if status != "active" {
		t.Fatalf("grant status = %s, want active (reconcile must not expire)", status)
	}
}

func TestIntegrationAdminGrantPermanent(t *testing.T) {
	env := newTestEnv(t, "user")

	result := env.grantWithKind(t, string(GrantKindPermanent), "100", 999, "permanent-1")
	if result.Grant.GrantKind != string(GrantKindPermanent) {
		t.Fatalf("grant kind = %q", result.Grant.GrantKind)
	}
	if result.Grant.ExpiresAt != nil {
		t.Fatalf("permanent grant expires_at = %s, want null", result.Grant.ExpiresAt)
	}
	if result.Account.PermanentAvailable != "100.0000" || result.Account.ExpiringAvailable != "0.0000" {
		t.Fatalf("grant account split = %+v", result.Account)
	}
	if result.Account.NextExpiryAt != nil {
		t.Fatalf("permanent grant set next_expiry_at = %s", result.Account.NextExpiryAt)
	}
	kind, expiresAt := env.grantMeta(t, result.Grant.GrantID)
	if kind != string(GrantKindPermanent) || expiresAt != nil {
		t.Fatalf("stored grant = kind %s expires %v", kind, expiresAt)
	}

	account := env.balance(t)
	if account.Total != "100.0000" || account.Available != "100.0000" ||
		account.PermanentAvailable != "100.0000" || account.ExpiringAvailable != "0.0000" {
		t.Fatalf("balance = %+v", account)
	}
	if account.NextExpiryAt != nil {
		t.Fatalf("balance next_expiry_at = %s, want null", account.NextExpiryAt)
	}
}

func TestIntegrationPermanentAndExpiringFEFO(t *testing.T) {
	env := newTestEnv(t, "user")
	permanent := env.grantWithKind(t, string(GrantKindPermanent), "5", 0, "mix-permanent")
	expiring := env.grant(t, "5", 1, "mix-expiring")

	result, err := env.spend(t, "6", "mcp_call", "mix-spend")
	if err != nil {
		t.Fatalf("spend: %v", err)
	}
	if len(result.Allocations) != 2 {
		t.Fatalf("allocations = %d, want 2", len(result.Allocations))
	}
	if result.Allocations[0].GrantID != expiring.Grant.GrantID ||
		result.Allocations[0].GrantKind != string(GrantKindExpiring) ||
		result.Allocations[0].Amount != "5.0000" {
		t.Fatalf("first allocation = %+v, want expiring grant 5", result.Allocations[0])
	}
	if result.Allocations[1].GrantID != permanent.Grant.GrantID ||
		result.Allocations[1].GrantKind != string(GrantKindPermanent) ||
		result.Allocations[1].Amount != "1.0000" {
		t.Fatalf("second allocation = %+v, want permanent grant 1", result.Allocations[1])
	}
	if result.Account.Available != "4.0000" ||
		result.Account.PermanentAvailable != "4.0000" ||
		result.Account.ExpiringAvailable != "0.0000" ||
		result.Account.Used != "6.0000" {
		t.Fatalf("account after mixed spend = %+v", result.Account)
	}
	expiringAvailable, expiringUsed, _, expiringStatus := env.grantState(t, expiring.Grant.GrantID)
	if expiringAvailable != "0.0000" || expiringUsed != "5.0000" || expiringStatus != "exhausted" {
		t.Fatalf("expiring grant = available=%s used=%s status=%s", expiringAvailable, expiringUsed, expiringStatus)
	}
	permanentAvailable, permanentUsed, _, permanentStatus := env.grantState(t, permanent.Grant.GrantID)
	if permanentAvailable != "4.0000" || permanentUsed != "1.0000" || permanentStatus != "active" {
		t.Fatalf("permanent grant = available=%s used=%s status=%s", permanentAvailable, permanentUsed, permanentStatus)
	}
	env.assertInvariant(t)
}

func TestIntegrationPermanentNeverExpires(t *testing.T) {
	env := newTestEnv(t, "user")
	permanent := env.grantWithKind(t, string(GrantKindPermanent), "10", 0, "never-permanent")
	expiring := env.grant(t, "5", 1, "never-expiring")
	env.expireGrant(t, expiring.Grant.GrantID)

	account := env.balance(t)
	if account.Total != "10.0000" || account.Available != "10.0000" ||
		account.PermanentAvailable != "10.0000" || account.ExpiringAvailable != "0.0000" {
		t.Fatalf("balance after expiring grant expired = %+v", account)
	}
	if account.NextExpiryAt != nil {
		t.Fatalf("next_expiry_at = %s, want null (permanent ignored)", account.NextExpiryAt)
	}
	kind, expiresAt := env.grantMeta(t, permanent.Grant.GrantID)
	if kind != string(GrantKindPermanent) || expiresAt != nil {
		t.Fatalf("permanent grant changed: kind=%s expires=%v", kind, expiresAt)
	}
	available, _, _, status := env.grantState(t, permanent.Grant.GrantID)
	if available != "10.0000" || status != "active" {
		t.Fatalf("permanent grant = available=%s status=%s", available, status)
	}
	if got := env.ledgerCount(t, "expire"); got != 1 {
		t.Fatalf("expire ledger rows = %d, want 1 (expiring only)", got)
	}
	env.assertInvariant(t)
}

func TestIntegrationMixedRevokeFEFO(t *testing.T) {
	env := newTestEnv(t, "user")
	permanent := env.grantWithKind(t, string(GrantKindPermanent), "10", 0, "mix-revoke-permanent")
	expiring := env.grant(t, "5", 1, "mix-revoke-expiring")

	result, err := env.revoke(t, "6", "mix-revoke")
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if len(result.Allocations) != 2 {
		t.Fatalf("allocations = %d, want 2", len(result.Allocations))
	}
	if result.Allocations[0].GrantID != expiring.Grant.GrantID || result.Allocations[0].Amount != "5.0000" {
		t.Fatalf("first allocation = %+v, want expiring grant 5", result.Allocations[0])
	}
	if result.Allocations[1].GrantID != permanent.Grant.GrantID || result.Allocations[1].Amount != "1.0000" {
		t.Fatalf("second allocation = %+v, want permanent grant 1", result.Allocations[1])
	}
	if result.Account.Total != "9.0000" ||
		result.Account.Available != "9.0000" ||
		result.Account.PermanentAvailable != "9.0000" ||
		result.Account.ExpiringAvailable != "0.0000" ||
		result.Account.Used != "0.0000" {
		t.Fatalf("account after mixed revoke = %+v", result.Account)
	}
	env.assertInvariant(t)
}
