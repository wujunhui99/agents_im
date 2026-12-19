package grpcserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/service/credit/internal/credit"
	creditv1 "github.com/wujunhui99/agents_im/service/credit/pb/creditv1"
)

type fakeCreditStore struct {
	lastGrant  credit.GrantInput
	grantCalls int
}

func (f *fakeCreditStore) Grant(_ context.Context, in credit.GrantInput) (credit.GrantResult, error) {
	f.grantCalls++
	f.lastGrant = in
	return credit.GrantResult{
		Account: credit.Account{AccountID: "acc_1", OwnerType: "user", OwnerID: in.OwnerID, Currency: "USD"},
		Grant:   credit.Grant{GrantID: "grt_1", GrantKind: "expiring", Amount: in.Amount, Status: "active"},
	}, nil
}
func (f *fakeCreditStore) Revoke(context.Context, credit.RevokeInput) (credit.RevokeResult, error) {
	return credit.RevokeResult{}, errors.New("unused")
}
func (f *fakeCreditStore) Spend(context.Context, credit.SpendInput) (credit.SpendResult, error) {
	return credit.SpendResult{}, errors.New("unused")
}
func (f *fakeCreditStore) ForceExpire(context.Context, credit.ForceExpireInput) (credit.ForceExpireResult, error) {
	return credit.ForceExpireResult{}, errors.New("unused")
}
func (f *fakeCreditStore) Balance(context.Context, credit.BalanceInput) (credit.BalanceResult, error) {
	return credit.BalanceResult{}, errors.New("unused")
}
func (f *fakeCreditStore) Ledger(context.Context, credit.LedgerInput) (credit.LedgerPage, error) {
	return credit.LedgerPage{}, errors.New("unused")
}
func (f *fakeCreditStore) Reconcile(context.Context, credit.ReconcileInput) (credit.ReconcileResult, error) {
	return credit.ReconcileResult{}, errors.New("unused")
}
func (f *fakeCreditStore) Ping(context.Context) error { return nil }

func authedContext(token string) context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-internal-token", token))
}

func TestGrantRequiresInternalToken(t *testing.T) {
	store := &fakeCreditStore{}
	srv := New(credit.NewService(store), "secret-token")
	req := &creditv1.GrantRequest{OwnerType: "user", OwnerId: "hum_1", Amount: "5.00", IdempotencyKey: "creem:e"}
	if _, err := srv.Grant(context.Background(), req); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("missing token code = %v", status.Code(err))
	}
	if _, err := srv.Grant(authedContext("wrong"), req); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("wrong token code = %v", status.Code(err))
	}
	if store.grantCalls != 0 {
		t.Fatalf("unauthenticated call reached the store")
	}
	empty := New(credit.NewService(store), "")
	if _, err := empty.Grant(authedContext(""), req); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("empty configured token must fail closed, got %v", status.Code(err))
	}
}

func TestGrantMapsRequestToCreditServiceAndReturnsExistingFields(t *testing.T) {
	store := &fakeCreditStore{}
	srv := New(credit.NewService(store), "secret-token")
	expires := time.Now().Add(90 * 24 * time.Hour).UTC().Format(time.RFC3339)
	resp, err := srv.Grant(authedContext("secret-token"), &creditv1.GrantRequest{
		OwnerType: "user", OwnerId: "hum_1", Currency: "USD", Amount: "5.00",
		GrantKind: "expiring", ExpiresAt: expires, Reason: "waffo:pay_1",
		IdempotencyKey: "waffo:evt_1", OperatorId: "payment",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetGrantId() != "grt_1" || resp.GetAccountId() != "acc_1" || resp.GetAmount() != "5.0000" ||
		resp.GetGrantKind() != "expiring" || resp.GetStatus() != "active" || resp.GetReplayed() {
		t.Fatalf("response = %+v", resp)
	}
	if store.grantCalls != 1 {
		t.Fatalf("grant calls = %d", store.grantCalls)
	}
	got := store.lastGrant
	wantExpires, _ := time.Parse(time.RFC3339, expires)
	if got.OwnerType != "user" || got.OwnerID != "hum_1" || got.Currency != "USD" || got.Amount != "5.0000" ||
		got.GrantKind != "expiring" || got.IdempotencyKey != "waffo:evt_1" || got.Reason != "waffo:pay_1" ||
		got.OperatorID != "payment" || got.ExpiresAt == nil || !got.ExpiresAt.Equal(wantExpires) {
		t.Fatalf("grant input = %+v", got)
	}
}

func TestGrantMapsValidationErrorsAndMalformedExpiry(t *testing.T) {
	store := &fakeCreditStore{}
	srv := New(credit.NewService(store), "secret-token")
	_, err := srv.Grant(authedContext("secret-token"), &creditv1.GrantRequest{
		OwnerType: "user", OwnerId: "hum_1", Amount: "not-an-amount", IdempotencyKey: "creem:e",
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid amount code = %v err=%v", status.Code(err), err)
	}
	_, err = srv.Grant(authedContext("secret-token"), &creditv1.GrantRequest{
		OwnerType: "user", OwnerId: "hum_1", Amount: "5.00", IdempotencyKey: "creem:e", ExpiresAt: "not-time",
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("malformed expiry code = %v", status.Code(err))
	}
}
