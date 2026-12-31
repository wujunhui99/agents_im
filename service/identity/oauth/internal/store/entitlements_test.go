package store

import (
	"testing"
	"time"
)

func TestEffectiveSeatsTimeWindowAndStatus(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	active := &AgentOwnerEntitlement{
		Status: AgentEntitlementStatusActive, AgentSeats: 12,
		StartsAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour),
	}
	if got := active.EffectiveSeats(now); got != 12 {
		t.Fatalf("active in window seats = %d, want 12", got)
	}
	if got := active.EffectiveSeats(now.Add(-2 * time.Hour)); got != 0 {
		t.Fatalf("before starts_at seats = %d, want 0", got)
	}
	if got := active.EffectiveSeats(now.Add(2 * time.Hour)); got != 0 {
		t.Fatalf("after expires_at seats = %d, want 0", got)
	}
	// starts_at is inclusive, expires_at is exclusive.
	if got := active.EffectiveSeats(active.StartsAt); got != 12 {
		t.Fatalf("at starts_at seats = %d, want 12", got)
	}
	if got := active.EffectiveSeats(active.ExpiresAt); got != 0 {
		t.Fatalf("at expires_at seats = %d, want 0", got)
	}

	revoked := *active
	revoked.Status = AgentEntitlementStatusRevoked
	if got := revoked.EffectiveSeats(now); got != 0 {
		t.Fatalf("revoked in window seats = %d, want 0", got)
	}
	var missing *AgentOwnerEntitlement
	if got := missing.EffectiveSeats(now); got != 0 {
		t.Fatalf("missing entitlement seats = %d, want 0", got)
	}
}

func TestEffectiveAgentQuotaAddsSeatsToFreeQuota(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	ent := &AgentOwnerEntitlement{
		Status: AgentEntitlementStatusActive, AgentSeats: 27,
		StartsAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour),
	}
	if got := EffectiveAgentQuota(0, ent, now); got != 30 {
		t.Fatalf("default free quota + 27 = %d, want 30", got)
	}
	if got := EffectiveAgentQuota(5, ent, now); got != 32 {
		t.Fatalf("configured free quota 5 + 27 = %d, want 32", got)
	}
	if got := EffectiveAgentQuota(3, nil, now); got != 3 {
		t.Fatalf("no entitlement = %d, want free quota 3", got)
	}
	if got := EffectiveAgentQuotaFromSeats(0, 0); got != 3 {
		t.Fatalf("default free quota = %d, want 3", got)
	}
	if got := EffectiveAgentQuotaFromSeats(4, 12); got != 16 {
		t.Fatalf("free 4 + 12 = %d, want 16", got)
	}
}
