package config

import (
	"strings"
	"testing"
)

func TestResolveAgentOwnerFreeQuota(t *testing.T) {
	t.Setenv(EnvAgentOwnerFreeQuota, "")
	got, err := ResolveAgentOwnerFreeQuota(0)
	if err != nil || got != DefaultAgentOwnerFreeQuota {
		t.Fatalf("default quota = %d err=%v, want %d", got, err, DefaultAgentOwnerFreeQuota)
	}
	got, err = ResolveAgentOwnerFreeQuota(7)
	if err != nil || got != 7 {
		t.Fatalf("configured quota = %d err=%v, want 7", got, err)
	}
	t.Setenv(EnvAgentOwnerFreeQuota, "5")
	got, err = ResolveAgentOwnerFreeQuota(7)
	if err != nil || got != 5 {
		t.Fatalf("env override quota = %d err=%v, want 5", got, err)
	}
	for _, raw := range []string{"0", "-1", "abc", "3.5"} {
		t.Setenv(EnvAgentOwnerFreeQuota, raw)
		if _, err := ResolveAgentOwnerFreeQuota(3); err == nil || !strings.Contains(err.Error(), EnvAgentOwnerFreeQuota) {
			t.Fatalf("invalid quota %q err = %v, want %s error", raw, err, EnvAgentOwnerFreeQuota)
		}
	}
}
