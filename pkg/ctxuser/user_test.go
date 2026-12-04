package ctxuser

import (
	"context"
	"testing"
)

func TestPublicUserIDPrefersUIDAndFallsBackToInternal(t *testing.T) {
	ctx := context.WithValue(context.Background(), UserIDClaim, "121951902360403968")
	if got, err := PublicUserID(ctx); err != nil || got != "121951902360403968" {
		t.Fatalf("fallback = %q, %v; want internal", got, err)
	}
	ctx = context.WithValue(ctx, PublicUserIDClaim, "hum_AAAAAAAAAAAAAAAAAAAAAA")
	if got, err := PublicUserID(ctx); err != nil || got != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("uid = %q, %v; want public", got, err)
	}
}

func TestAccountTypeDefaultsToHumanAndReadsAgent(t *testing.T) {
	ctx := context.Background()
	if got := AccountType(ctx); got != AccountTypeHuman {
		t.Fatalf("missing claim = %q, want human", got)
	}
	ctx = context.WithValue(ctx, AccountTypeClaim, AccountTypeAgent)
	if got := AccountType(ctx); got != AccountTypeAgent || !IsAgent(ctx) {
		t.Fatalf("agent claim = %q, want agent", got)
	}
	ctx = context.WithValue(context.Background(), AccountTypeClaim, "unknown")
	if got := AccountType(ctx); got != AccountTypeHuman {
		t.Fatalf("unknown claim = %q, want human fallback", got)
	}
}
