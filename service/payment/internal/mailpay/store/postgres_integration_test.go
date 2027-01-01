//go:build integration

package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/wujunhui99/agents_im/service/payment/internal/mailpay/payment"
)

// TestPostgresStoreMailpayLifecycle exercises the real SQL against a database
// that already has db/migrations/046_mailpay.sql applied. It is opt-in:
//
//	MAILPAY_TEST_DATABASE_URL='postgres://...' go test -tags integration ./service/mailpay/internal/store -run TestPostgresStoreMailpayLifecycle -count=1
func TestPostgresStoreMailpayLifecycle(t *testing.T) {
	dsn := os.Getenv("MAILPAY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("MAILPAY_TEST_DATABASE_URL is not set; skipping mailpay PostgreSQL integration test")
	}
	ctx := context.Background()
	postgres, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPostgresStore: %v", err)
	}
	defer postgres.Close()
	if err := postgres.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatalf("random order id: %v", err)
	}
	orderID := "mord_" + hex.EncodeToString(random[:])
	dedupePrefix := "integration:" + orderID + ":"
	t.Cleanup(func() {
		_, _ = postgres.pool.Exec(context.Background(), `delete from mailpay.events where dedupe_key like $1`, dedupePrefix+"%")
		_, _ = postgres.pool.Exec(context.Background(), `delete from mailpay.orders where id = $1`, orderID)
	})

	if _, ok, err := postgres.GetOrder(ctx, orderID); err != nil || ok {
		t.Fatalf("missing order: ok=%v err=%v", ok, err)
	}

	createdAt := time.Now().UTC().Truncate(time.Microsecond)
	order := payment.Order{
		ID:             orderID,
		BuyerAccountID: "hum_integration_buyer",
		BuyerEmail:     "integration@example.test",
		OwnerAccountID: "hum_integration_owner",
		AgentID:        "agt_integration_agent",
		Quantity:       20,
		UnitPriceCents: 20,
		AmountCents:    400,
		Currency:       "USD",
		TermMonths:     12,
		Provider:       "waffo",
		Status:         payment.StatusPending,
		CreatedAt:      createdAt,
		UpdatedAt:      createdAt,
	}
	if err := postgres.CreateOrder(ctx, order); err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if err := postgres.CreateOrder(ctx, order); err == nil {
		t.Fatal("duplicate order insert must fail the primary key constraint")
	}
	bad := order
	bad.ID = orderID + "x"
	if err := postgres.CreateOrder(ctx, bad); err == nil {
		t.Fatal("invalid order id shape/amount must fail a database constraint")
	}

	loaded, ok, err := postgres.GetOrder(ctx, orderID)
	if err != nil || !ok {
		t.Fatalf("GetOrder: ok=%v err=%v", ok, err)
	}
	if loaded.Status != payment.StatusPending || loaded.AmountCents != 400 || loaded.UnitPriceCents != 20 ||
		loaded.Currency != "USD" || loaded.TermMonths != 12 || loaded.Provider != "waffo" ||
		loaded.OwnerAccountID != "hum_integration_owner" || loaded.AgentID != "agt_integration_agent" ||
		loaded.BuyerEmail != "integration@example.test" || loaded.ExpiresAt != nil || loaded.PaidAt != nil || loaded.GrantedAt != nil {
		t.Fatalf("loaded order = %+v", loaded)
	}

	expires := createdAt.Add(time.Hour)
	if err := postgres.UpdateOrderCheckout(ctx, orderID, "sess_integration", "https://checkout.example.test/1", &expires, createdAt.Add(time.Second)); err != nil {
		t.Fatalf("UpdateOrderCheckout: %v", err)
	}
	loaded, _, _ = postgres.GetOrder(ctx, orderID)
	if loaded.ProviderSessionID != "sess_integration" || loaded.CheckoutURL != "https://checkout.example.test/1" ||
		loaded.ExpiresAt == nil || !loaded.ExpiresAt.Equal(expires) {
		t.Fatalf("checkout fields = %+v", loaded)
	}

	if err := postgres.MarkOrderFailed(ctx, orderID, "checkout_failed", createdAt.Add(2*time.Second)); err != nil {
		t.Fatalf("MarkOrderFailed: %v", err)
	}
	loaded, _, _ = postgres.GetOrder(ctx, orderID)
	if loaded.Status != payment.StatusFailed || loaded.FailureReason != "checkout_failed" {
		t.Fatalf("failed order = %+v", loaded)
	}

	paidAt := createdAt.Add(3 * time.Second)
	if err := postgres.RecordProviderPayment(ctx, orderID, "ORD_integration", "PAY_integration", "waffo:evt_integration", paidAt); err != nil {
		t.Fatalf("RecordProviderPayment: %v", err)
	}
	loaded, _, _ = postgres.GetOrder(ctx, orderID)
	if loaded.Status != payment.StatusPaid || loaded.PaidAt == nil || !loaded.PaidAt.Equal(paidAt) ||
		loaded.ProviderOrderID != "ORD_integration" || loaded.ProviderPaymentID != "PAY_integration" ||
		loaded.GrantIdempotencyKey != "waffo:evt_integration" || loaded.FailureReason != "" {
		t.Fatalf("paid order = %+v", loaded)
	}
	// A second payment delivery with another provider order id/event key must not
	// overwrite the first ids, paid_at or canonical grant idempotency key.
	if err := postgres.RecordProviderPayment(ctx, orderID, "ORD_other", "PAY_other", "waffo:evt_second", paidAt.Add(time.Hour)); err != nil {
		t.Fatalf("second RecordProviderPayment: %v", err)
	}
	loaded, _, _ = postgres.GetOrder(ctx, orderID)
	if loaded.ProviderOrderID != "ORD_integration" || loaded.ProviderPaymentID != "PAY_integration" ||
		loaded.GrantIdempotencyKey != "waffo:evt_integration" ||
		loaded.PaidAt == nil || !loaded.PaidAt.Equal(paidAt) {
		t.Fatalf("paid order after duplicate payment = %+v", loaded)
	}
	if err := postgres.UpdateOrderCheckout(ctx, orderID, "sess_other", "https://checkout.example.test/2", nil, paidAt); err == nil {
		t.Fatal("checkout update after payment must fail")
	}

	grantedAt := createdAt.Add(4 * time.Second)
	if err := postgres.MarkOrderGranted(ctx, orderID, grantedAt); err != nil {
		t.Fatalf("MarkOrderGranted: %v", err)
	}
	loaded, _, _ = postgres.GetOrder(ctx, orderID)
	if loaded.Status != payment.StatusGranted || loaded.GrantedAt == nil || !loaded.GrantedAt.Equal(grantedAt) {
		t.Fatalf("granted order = %+v", loaded)
	}
	if err := postgres.MarkOrderGranted(ctx, orderID, grantedAt.Add(time.Hour)); err != nil {
		t.Fatalf("second MarkOrderGranted: %v", err)
	}
	loaded, _, _ = postgres.GetOrder(ctx, orderID)
	if loaded.GrantedAt == nil || !loaded.GrantedAt.Equal(grantedAt) {
		t.Fatalf("granted_at must keep the first value: %+v", loaded)
	}

	// Event deduplication and retry state.
	key := dedupePrefix + "processed"
	eventPayload := []byte(`{"provider":"waffo","order_id":"` + orderID + `"}`)
	state, err := postgres.ClaimEvent(ctx, payment.Event{
		DedupeKey: key, Provider: "waffo", EventType: "order.completed", EventID: "evt_integration",
		OrderID: orderID, Payload: eventPayload,
	})
	if err != nil || state.Status != payment.EventProcessing || state.Attempts != 1 {
		t.Fatalf("first ClaimEvent = %+v err=%v", state, err)
	}
	if err := postgres.MarkEventFailed(ctx, key, "grant_failed"); err != nil {
		t.Fatalf("MarkEventFailed: %v", err)
	}
	state, err = postgres.ClaimEvent(ctx, payment.Event{
		DedupeKey: key, Provider: "waffo", EventType: "order.completed", EventID: "evt_integration",
		OrderID: orderID, Payload: eventPayload,
	})
	if err != nil || state.Status != payment.EventProcessing || state.Attempts != 2 {
		t.Fatalf("retry ClaimEvent = %+v err=%v", state, err)
	}
	processedAt := createdAt.Add(5 * time.Second)
	if err := postgres.MarkEventProcessed(ctx, key, processedAt); err != nil {
		t.Fatalf("MarkEventProcessed: %v", err)
	}
	state, err = postgres.ClaimEvent(ctx, payment.Event{
		DedupeKey: key, Provider: "waffo", EventType: "order.completed", EventID: "evt_integration",
		OrderID: orderID, Payload: eventPayload,
	})
	if err != nil || state.Status != payment.EventProcessed || state.Attempts != 2 {
		t.Fatalf("redelivery ClaimEvent = %+v err=%v", state, err)
	}
	if err := postgres.MarkEventFailed(ctx, key, "late_failure"); err != nil {
		t.Fatalf("MarkEventFailed on processed: %v", err)
	}
	var eventStatus, lastError string
	var attempts int
	var gotProcessedAt pgtype.Timestamptz
	if err := postgres.pool.QueryRow(ctx, `
select status, attempts, last_error, processed_at from mailpay.events where dedupe_key = $1`, key,
	).Scan(&eventStatus, &attempts, &lastError, &gotProcessedAt); err != nil {
		t.Fatalf("read event: %v", err)
	}
	if eventStatus != payment.EventProcessed || attempts != 2 || lastError != "" || !gotProcessedAt.Valid || !gotProcessedAt.Time.Equal(processedAt) {
		t.Fatalf("event row = status %q attempts %d last_error %q processed_at %v", eventStatus, attempts, lastError, gotProcessedAt)
	}
	if err := postgres.MarkEventProcessed(ctx, dedupePrefix+"missing", processedAt); err == nil {
		t.Fatal("MarkEventProcessed for a missing event must fail")
	}
}
