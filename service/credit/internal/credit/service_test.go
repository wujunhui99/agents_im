package credit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNormalizeAmount(t *testing.T) {
	valid := map[string]string{
		"100":                   "100.0000",
		"100.5":                 "100.5000",
		"0.0001":                "0.0001",
		"000100":                "100.0000",
		"9999999999999999.9999": "9999999999999999.9999",
	}
	for raw, want := range valid {
		got, err := NormalizeAmount(raw)
		if err != nil {
			t.Fatalf("NormalizeAmount(%q): %v", raw, err)
		}
		if got != want {
			t.Fatalf("NormalizeAmount(%q) = %q, want %q", raw, got, want)
		}
	}

	invalid := []string{"", "-1", "+1", "1e2", "1.23456", "1,000", "10000000000000000", " 1 2 ", ".5"}
	for _, raw := range invalid {
		if _, err := NormalizeAmount(raw); err == nil {
			t.Fatalf("NormalizeAmount(%q) accepted an invalid amount", raw)
		}
	}
}

func TestIsZeroAmount(t *testing.T) {
	if !IsZeroAmount("0.0000") {
		t.Fatal("0.0000 must be zero")
	}
	if IsZeroAmount("0.0001") {
		t.Fatal("0.0001 must not be zero")
	}
}

func TestLedgerCursorRoundTrip(t *testing.T) {
	cursor := LedgerCursor{
		CreatedAt: time.Date(2026, time.December, 5, 1, 2, 3, 456789000, time.UTC),
		TxID:      "ctx_AAAAAAAAAAAAAAAAAAAAAA",
	}
	encoded := EncodeLedgerCursor(cursor)
	if encoded == "" {
		t.Fatal("encoded cursor is empty")
	}
	decoded, err := DecodeLedgerCursor(encoded)
	if err != nil {
		t.Fatalf("decode cursor: %v", err)
	}
	if !decoded.CreatedAt.Equal(cursor.CreatedAt) || decoded.TxID != cursor.TxID {
		t.Fatalf("decoded cursor = %+v, want %+v", decoded, cursor)
	}

	for _, raw := range []string{"", "not-base64", "e30", strings.Repeat("a", 600)} {
		if _, err := DecodeLedgerCursor(raw); err == nil {
			t.Fatalf("DecodeLedgerCursor(%q) accepted an invalid cursor", raw)
		}
	}
}

type fakeStore struct {
	grantInput  GrantInput
	grantResult GrantResult
	grantErr    error

	revokeInput RevokeInput
	revokeErr   error

	spendInput SpendInput
	spendErr   error

	forceExpireInput ForceExpireInput
	forceExpireErr   error

	reconcileInput ReconcileInput
	reconcileErr   error

	balanceInput BalanceInput
	balanceErr   error

	ledgerInput LedgerInput
	ledgerErr   error

	pingErr error
}

func (f *fakeStore) Grant(_ context.Context, in GrantInput) (GrantResult, error) {
	f.grantInput = in
	return f.grantResult, f.grantErr
}

func (f *fakeStore) Revoke(_ context.Context, in RevokeInput) (RevokeResult, error) {
	f.revokeInput = in
	return RevokeResult{}, f.revokeErr
}

func (f *fakeStore) Spend(_ context.Context, in SpendInput) (SpendResult, error) {
	f.spendInput = in
	return SpendResult{}, f.spendErr
}

func (f *fakeStore) ForceExpire(_ context.Context, in ForceExpireInput) (ForceExpireResult, error) {
	f.forceExpireInput = in
	return ForceExpireResult{}, f.forceExpireErr
}

func (f *fakeStore) Balance(_ context.Context, in BalanceInput) (BalanceResult, error) {
	f.balanceInput = in
	return BalanceResult{}, f.balanceErr
}

func (f *fakeStore) Ledger(_ context.Context, in LedgerInput) (LedgerPage, error) {
	f.ledgerInput = in
	return LedgerPage{}, f.ledgerErr
}

func (f *fakeStore) Reconcile(_ context.Context, in ReconcileInput) (ReconcileResult, error) {
	f.reconcileInput = in
	return ReconcileResult{}, f.reconcileErr
}

func (f *fakeStore) Ping(context.Context) error { return f.pingErr }

func TestServiceGrantNormalizesInput(t *testing.T) {
	store := &fakeStore{}
	service := NewService(store)

	_, err := service.Grant(context.Background(), GrantInput{
		OwnerType:      " USER ",
		OwnerID:        " hum_AAAAAAAAAAAAAAAAAAAAAA ",
		Amount:         "100",
		Reason:         "  welcome  ",
		IdempotencyKey: " grant-1 ",
	})
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	got := store.grantInput
	if got.OwnerType != "user" || got.OwnerID != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("owner = %s/%s", got.OwnerType, got.OwnerID)
	}
	if got.Currency != "USD" {
		t.Fatalf("currency = %q, want USD", got.Currency)
	}
	if got.Amount != "100.0000" {
		t.Fatalf("amount = %q, want 100.0000", got.Amount)
	}
	if got.ExpiresInDays != 28 {
		t.Fatalf("expires_in_days = %d, want the 28-day default", got.ExpiresInDays)
	}
	if got.Reason != "welcome" || got.IdempotencyKey != "grant-1" || got.OperatorID != "admin" {
		t.Fatalf("normalized input = %+v", got)
	}
	if got.GrantKind != string(GrantKindExpiring) {
		t.Fatalf("grant kind = %q, want expiring", got.GrantKind)
	}
}

func TestServiceGrantRejectsInvalidInput(t *testing.T) {
	cases := map[string]GrantInput{
		"bad owner type":      {OwnerType: "bot", OwnerID: "hum_A", Amount: "1", IdempotencyKey: "k"},
		"owner prefix":        {OwnerType: "user", OwnerID: "agt_A", Amount: "1", IdempotencyKey: "k"},
		"bad owner id":        {OwnerType: "user", OwnerID: "hum_", Amount: "1", IdempotencyKey: "k"},
		"amount float":        {OwnerType: "user", OwnerID: "hum_A", Amount: "1.23456", IdempotencyKey: "k"},
		"amount zero":         {OwnerType: "user", OwnerID: "hum_A", Amount: "0", IdempotencyKey: "k"},
		"amount negative":     {OwnerType: "user", OwnerID: "hum_A", Amount: "-1", IdempotencyKey: "k"},
		"missing key":         {OwnerType: "user", OwnerID: "hum_A", Amount: "1"},
		"key with whitespace": {OwnerType: "user", OwnerID: "hum_A", Amount: "1", IdempotencyKey: "a b"},
		"bad currency":        {OwnerType: "user", OwnerID: "hum_A", Amount: "1", Currency: "US", IdempotencyKey: "k"},
		"expires too long":    {OwnerType: "user", OwnerID: "hum_A", Amount: "1", ExpiresInDays: MaxExpiresInDays + 1, IdempotencyKey: "k"},
		"expires negative":    {OwnerType: "user", OwnerID: "hum_A", Amount: "1", ExpiresInDays: -1, IdempotencyKey: "k"},
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{}
			service := NewService(store)
			if _, err := service.Grant(context.Background(), input); err == nil {
				t.Fatal("expected validation error")
			}
			if store.grantInput.IdempotencyKey != "" {
				t.Fatal("store must not be called for invalid input")
			}
		})
	}
}

func TestServiceSpendRejectsReservedBizTypesAndMissingBizID(t *testing.T) {
	for _, bizType := range []string{"grant", "revoke", "expire"} {
		store := &fakeStore{}
		service := NewService(store)
		_, err := service.Spend(context.Background(), SpendInput{
			OwnerType: "agent",
			OwnerID:   "agt_AAAAAAAAAAAAAAAAAAAAAA",
			Amount:    "1",
			BizType:   bizType,
			BizID:     "b1",
		})
		if err == nil {
			t.Fatalf("biz_type %q must be reserved", bizType)
		}
	}

	store := &fakeStore{}
	service := NewService(store)
	if _, err := service.Spend(context.Background(), SpendInput{
		OwnerType: "agent",
		OwnerID:   "agt_AAAAAAAAAAAAAAAAAAAAAA",
		Amount:    "1",
		BizType:   "mcp_call",
	}); err == nil {
		t.Fatal("missing biz_id must be rejected")
	}
}

func TestServiceSpendNormalizesAndForwards(t *testing.T) {
	store := &fakeStore{}
	service := NewService(store)
	_, err := service.Spend(context.Background(), SpendInput{
		OwnerType: "agent",
		OwnerID:   "agt_AAAAAAAAAAAAAAAAAAAAAA",
		Amount:    "1",
		BizType:   "mcp_call",
		BizID:     "call-1",
	})
	if err != nil {
		t.Fatalf("spend: %v", err)
	}
	if store.spendInput.Amount != "1.0000" || store.spendInput.Currency != "USD" {
		t.Fatalf("normalized spend = %+v", store.spendInput)
	}
	if store.spendInput.OperatorID != "internal" {
		t.Fatalf("operator = %q, want internal", store.spendInput.OperatorID)
	}
}

func TestServiceBalanceAndLedgerNormalize(t *testing.T) {
	store := &fakeStore{}
	service := NewService(store)

	if _, err := service.Balance(context.Background(), BalanceInput{
		OwnerType: "user",
		OwnerID:   "hum_AAAAAAAAAAAAAAAAAAAAAA",
	}); err != nil {
		t.Fatalf("balance: %v", err)
	}
	if store.balanceInput.Currency != "USD" {
		t.Fatalf("balance currency = %q", store.balanceInput.Currency)
	}

	if _, err := service.Ledger(context.Background(), LedgerInput{
		OwnerType: "user",
		OwnerID:   "hum_AAAAAAAAAAAAAAAAAAAAAA",
		Limit:     1000,
	}); err != nil {
		t.Fatalf("ledger: %v", err)
	}
	if store.ledgerInput.Limit != MaxLedgerLimit {
		t.Fatalf("ledger limit = %d, want %d", store.ledgerInput.Limit, MaxLedgerLimit)
	}

	if _, err := service.Ledger(context.Background(), LedgerInput{
		OwnerType: "user",
		OwnerID:   "hum_AAAAAAAAAAAAAAAAAAAAAA",
		Limit:     -1,
	}); err == nil {
		t.Fatal("negative limit must be rejected")
	}
}

func TestServicePropagatesInsufficientCredit(t *testing.T) {
	store := &fakeStore{
		spendErr: &InsufficientCreditError{Available: "1.0000", Required: "2.0000"},
	}
	service := NewService(store)
	_, err := service.Spend(context.Background(), SpendInput{
		OwnerType: "agent",
		OwnerID:   "agt_AAAAAAAAAAAAAAAAAAAAAA",
		Amount:    "2",
		BizType:   "mcp_call",
		BizID:     "call-1",
	})
	var insufficient *InsufficientCreditError
	if !errors.As(err, &insufficient) {
		t.Fatalf("error = %v, want InsufficientCreditError", err)
	}
	if insufficient.Available != "1.0000" || insufficient.Required != "2.0000" {
		t.Fatalf("insufficient error = %+v", insufficient)
	}
}

func TestServiceForceExpireNormalizesInput(t *testing.T) {
	store := &fakeStore{}
	service := NewService(store)
	_, err := service.ForceExpire(context.Background(), ForceExpireInput{
		OwnerType:      "user",
		OwnerID:        "hum_AAAAAAAAAAAAAAAAAAAAAA",
		Currency:       "usd",
		GrantID:        "grt_AAAAAAAAAAAAAAAAAAAAAA",
		Reason:         " abuse ",
		IdempotencyKey: " expire-1 ",
	})
	if err != nil {
		t.Fatalf("force expire: %v", err)
	}
	if store.forceExpireInput.Currency != "USD" ||
		store.forceExpireInput.Reason != "abuse" ||
		store.forceExpireInput.IdempotencyKey != "expire-1" ||
		store.forceExpireInput.OperatorID != "admin" {
		t.Fatalf("force expire input = %+v", store.forceExpireInput)
	}

	if _, err := service.ForceExpire(context.Background(), ForceExpireInput{
		OwnerType: "user",
		OwnerID:   "hum_AAAAAAAAAAAAAAAAAAAAAA",
		GrantID:   "grt_AAAAAAAAAAAAAAAAAAAAAA",
	}); err == nil {
		t.Fatal("missing idempotency key must be rejected")
	}
}

func TestServiceReconcileNormalizesInput(t *testing.T) {
	store := &fakeStore{}
	service := NewService(store)
	if _, err := service.Reconcile(context.Background(), ReconcileInput{
		OwnerType: "org",
		OwnerID:   "org_AAAAAAAAAAAAAAAAAAAAAA",
	}); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if store.reconcileInput.Currency != "USD" {
		t.Fatalf("reconcile input = %+v", store.reconcileInput)
	}
}

func TestServiceGrantPermanentIgnoresExpiryDays(t *testing.T) {
	store := &fakeStore{}
	service := NewService(store)
	_, err := service.Grant(context.Background(), GrantInput{
		OwnerType:      "user",
		OwnerID:        "hum_AAAAAAAAAAAAAAAAAAAAAA",
		Amount:         "100",
		GrantKind:      " PERMANENT ",
		ExpiresInDays:  999,
		IdempotencyKey: "permanent-1",
	})
	if err != nil {
		t.Fatalf("permanent grant: %v", err)
	}
	if store.grantInput.GrantKind != string(GrantKindPermanent) {
		t.Fatalf("grant kind = %q", store.grantInput.GrantKind)
	}
	if store.grantInput.ExpiresInDays != 0 {
		t.Fatalf("permanent grant expires_in_days = %d, want ignored/0", store.grantInput.ExpiresInDays)
	}
}

func TestServiceGrantRejectsUnknownKind(t *testing.T) {
	store := &fakeStore{}
	service := NewService(store)
	if _, err := service.Grant(context.Background(), GrantInput{
		OwnerType:      "user",
		OwnerID:        "hum_AAAAAAAAAAAAAAAAAAAAAA",
		Amount:         "1",
		GrantKind:      "forever",
		IdempotencyKey: "k",
	}); err == nil {
		t.Fatal("unknown grant_kind must be rejected")
	}
}
