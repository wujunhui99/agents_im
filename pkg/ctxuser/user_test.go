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
