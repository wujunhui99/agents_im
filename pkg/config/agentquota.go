package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	// EnvAgentOwnerFreeQuota overrides the default number of free Agent
	// identities one human owner may create/own.
	EnvAgentOwnerFreeQuota = "AGENT_OWNER_FREE_QUOTA"
	// DefaultAgentOwnerFreeQuota is the PRD default free quota (3 owned Agents).
	DefaultAgentOwnerFreeQuota = 3
)

// ResolveAgentOwnerFreeQuota resolves the configured quota (0/empty means
// default) and applies the AGENT_OWNER_FREE_QUOTA environment override.
// Non-positive or non-numeric values fail startup instead of silently falling
// back, so a typo cannot weaken or disable the quota.
func ResolveAgentOwnerFreeQuota(configured int) (int, error) {
	if configured <= 0 {
		configured = DefaultAgentOwnerFreeQuota
	}
	raw := strings.TrimSpace(os.Getenv(EnvAgentOwnerFreeQuota))
	if raw == "" {
		return configured, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", EnvAgentOwnerFreeQuota)
	}
	return n, nil
}
