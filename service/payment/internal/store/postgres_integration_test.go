//go:build integration

package store

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// These tests need PostgreSQL with migration 044 applied (in the schema
// selected by the connection's search_path, e.g. UAT role search_path=uat):
//
//	DATABASE_URL=postgres://... go test -tags integration ./service/payment/internal/store -count=1
func integrationDSN(t *testing.T) string {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("PAYMENT_TEST_DATABASE_URL"))
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("DATABASE_URL"))
	}
	if dsn == "" {
		t.Skip("DATABASE_URL is required for payment store integration tests")
	}
	return dsn
}

func TestPostgresStoreWebhookClaimFinishAndReplay(t *testing.T) {
	dsn := integrationDSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := NewPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var hasTable bool
	if err := s.pool.QueryRow(ctx, `SELECT to_regclass('payment_topups') IS NOT NULL`).Scan(&hasTable); err != nil {
		t.Fatal(err)
	}
	if !hasTable {
		t.Skip("migration 044_payment_go.sql is not applied in this database/search_path")
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	id := "topup_" + suffix
	eventKey := "creem:integration_" + suffix
	now := time.Now().UTC()
	topup := &Topup{
		ID: id, Kind: KindTopup, BuyerIdentity: "hum_integration", BuyerEmail: "b@example.test",
		AmountUSD: "1.05", AmountCNY: "7.04", Currency: "USD", PointsPerUSD: 200, USDToCNY: "6.70",
		CreditAmount: 210, Environment: "uat", Status: StatusPending,
		CheckoutURL: "https://test.invalid/checkout", Provider: "creem", ProviderSessionID: "chk_" + suffix,
		ProviderMetadata: map[string]string{"topup_id": id, "credit_amount": "210"},
		CreatedAt:        now,
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = s.pool.Exec(cleanupCtx, `DELETE FROM payment_events WHERE dedupe_key = $1`, eventKey)
		_, _ = s.pool.Exec(cleanupCtx, `DELETE FROM payment_topups WHERE id = $1`, id)
	})
	if err := s.InsertTopup(ctx, topup); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetTopup(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.AmountUSD != "1.05" || got.AmountCNY != "7.04" || got.CreditAmount != 210 || got.Currency != "USD" ||
		got.USDToCNY != "6.70" || got.Provider != "creem" || got.ProviderMetadata["credit_amount"] != "210" {
		t.Fatalf("round-tripped topup = %+v", got)
	}

	state, err := s.ClaimEvent(ctx, eventKey, "creem", "checkout.completed", "evt_"+suffix, now)
	if err != nil || state != ClaimAcquired {
		t.Fatalf("first claim = %v err=%v", state, err)
	}
	state, err = s.ClaimEvent(ctx, eventKey, "creem", "checkout.completed", "evt_"+suffix, now.Add(time.Second))
	if err != nil || state != ClaimInProgress {
		t.Fatalf("in-flight claim = %v err=%v", state, err)
	}
	if err := s.FinishEvent(ctx, eventKey, &FinalizeTopup{TopupID: id, OrderID: "ord_1", PaymentID: "pay_1", CompletedAt: now}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetTopup(ctx, id)
	if got.Status != StatusCompleted || got.OrderID != "ord_1" || got.PaymentID != "pay_1" || got.CompletedAt == nil {
		t.Fatalf("completed topup = %+v", got)
	}
	state, err = s.ClaimEvent(ctx, eventKey, "creem", "checkout.completed", "evt_"+suffix, now.Add(2*time.Second))
	if err != nil || state != ClaimAlreadyProcessed {
		t.Fatalf("replay claim = %v err=%v", state, err)
	}

	// A stale processing claim (e.g. crashed pod) can be taken over for retry.
	staleKey := eventKey + "_stale"
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = s.pool.Exec(cleanupCtx, `DELETE FROM payment_events WHERE dedupe_key = $1`, staleKey)
	})
	if state, err := s.ClaimEvent(ctx, staleKey, "waffo", "order.completed", "evt_stale", now); err != nil || state != ClaimAcquired {
		t.Fatalf("stale initial claim = %v err=%v", state, err)
	}
	if state, err := s.ClaimEvent(ctx, staleKey, "waffo", "order.completed", "evt_stale", now.Add(3*time.Minute)); err != nil || state != ClaimAcquired {
		t.Fatalf("stale takeover claim = %v err=%v", state, err)
	}
}
