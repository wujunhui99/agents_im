// Package scope is the single registry of MCP OAuth scopes.
//
// One scope string is one capability (e.g. "mcp:message.write"). The registry is
// deliberately closed: the OAuth authorization server, the agent registration
// RPC and the MCP gateway all validate against it, so a typo cannot silently
// produce a token that grants nothing (or a tool that checks a scope nobody can
// ever receive).
package scope

import (
	"sort"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

const (
	// MessageRead allows pulling messages and reading conversation state.
	MessageRead = "mcp:message.read"
	// MessageWrite allows sending messages and marking conversations read.
	MessageWrite = "mcp:message.write"
	// GroupRead allows listing groups and their members.
	GroupRead = "mcp:group.read"
	// GroupWrite allows creating groups and changing membership (P2+ tools).
	GroupWrite = "mcp:group.write"
	// ContactRead allows listing contacts and looking up agent profiles.
	ContactRead = "mcp:contact.read"
	// ContactWrite allows adding contacts (P2+ tools).
	ContactWrite = "mcp:contact.write"
	// MediaWrite allows creating upload intents and reading media URLs (P2+ tools).
	MediaWrite = "mcp:media.write"
	// Presence allows reading/writing presence (P2+ tools).
	Presence = "mcp:presence"
	// AgentInvoke allows task invocation tools (P3).
	AgentInvoke = "mcp:agent.invoke"
	// AgentManage allows agent profile management (P4).
	AgentManage = "mcp:agent.manage"
	// MailRead allows reading an agent's mailbox and its messages.
	MailRead = "mcp:mail.read"
	// MailWrite allows claiming an agent mailbox (and, later, sending mail).
	MailWrite = "mcp:mail.write"
)

// All is every scope an agent credential may hold. Order is stable so callers
// (well-known metadata, admin pages) can render a deterministic list.
var All = []string{
	MessageRead,
	MessageWrite,
	GroupRead,
	GroupWrite,
	ContactRead,
	ContactWrite,
	MediaWrite,
	Presence,
	AgentInvoke,
	AgentManage,
	MailRead,
	MailWrite,
}

// DefaultAgentScopes is the scope set an Agent receives when registration does
// not ask for a narrower one (P0 behaviour, kept for compatibility).
var DefaultAgentScopes = []string{
	MessageRead,
	MessageWrite,
	GroupRead,
	GroupWrite,
	ContactRead,
	ContactWrite,
	MediaWrite,
	// Profile self-management (get_my_profile/update_my_profile/update_my_avatar)
	// is part of the default user-capability set since issue #715.
	AgentManage,
	Presence,
	MailRead,
	MailWrite,
}

// MailScopes is the closed scope set of the Agent Mail-only MCP surface
// (https://mail.agtim.io/mcp). Human OAuth tokens are limited to this set.
var MailScopes = []string{MailRead, MailWrite}

// IsMailOnly reports whether raw is a non-empty space-delimited scope list whose
// every entry is one of the mail scopes (mcp:mail.read / mcp:mail.write).
// Unknown entries fail closed (the safety check must not be bypassed by an
// unregistered scope). An empty scope list never qualifies: the mail-only OAuth
// flow is selected only by explicit mail scopes or the mail-only resource
// indicator, so an empty default scope stays on the full Agent flow.
func IsMailOnly(raw string) bool {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return false
	}
	for _, field := range fields {
		if field != MailRead && field != MailWrite {
			return false
		}
	}
	return true
}

// FilterMailOnly returns the mail read/write scopes present in raw in
// first-seen order, de-duplicated. Non-mail and unregistered scopes are
// dropped; an empty result means no mail scope can be granted.
func FilterMailOnly(raw string) []string {
	fields := strings.Fields(raw)
	out := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		if field != MailRead && field != MailWrite {
			continue
		}
		if _, dup := seen[field]; dup {
			continue
		}
		seen[field] = struct{}{}
		out = append(out, field)
	}
	return out
}

var registry = func() map[string]struct{} {
	set := make(map[string]struct{}, len(All))
	for _, value := range All {
		set[value] = struct{}{}
	}
	return set
}()

// Registered reports whether value is a known scope.
func Registered(value string) bool {
	_, ok := registry[strings.TrimSpace(value)]
	return ok
}

// Parse splits a space-delimited scope string, keeping only known scopes and
// preserving first-seen order.
func Parse(raw string) []string {
	fields := strings.Fields(raw)
	out := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		if !Registered(field) {
			continue
		}
		if _, dup := seen[field]; dup {
			continue
		}
		seen[field] = struct{}{}
		out = append(out, field)
	}
	return out
}

// String joins scopes with the RFC 6749 space delimiter.
func String(scopes []string) string {
	return strings.Join(scopes, " ")
}

// Contains reports whether granted (space-delimited) includes required.
func Contains(granted, required string) bool {
	required = strings.TrimSpace(required)
	if required == "" {
		return true
	}
	for _, value := range Parse(granted) {
		if value == required {
			return true
		}
	}
	return false
}

// IsSubset reports whether every requested scope is present in allowed.
func IsSubset(requested, allowed string) bool {
	for _, value := range Parse(requested) {
		if !Contains(allowed, value) {
			return false
		}
	}
	return true
}

// Intersect returns the requested scopes that are also allowed, in requested
// order. An empty requested means "everything allowed" (RFC 6749 default).
func Intersect(requested, allowed string) []string {
	if strings.TrimSpace(requested) == "" {
		return Parse(allowed)
	}
	out := make([]string, 0, len(All))
	for _, value := range Parse(requested) {
		if Contains(allowed, value) {
			out = append(out, value)
		}
	}
	return out
}

// NormalizeRequested validates a client-requested scope list against the
// registry and de-duplicates it. An empty request falls back to defaults.
func NormalizeRequested(requested []string, defaults []string) (string, error) {
	cleaned := make([]string, 0, len(requested))
	seen := make(map[string]struct{}, len(requested))
	for _, raw := range requested {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if !Registered(value) {
			return "", apperror.InvalidArgument("unknown agent scope: " + value)
		}
		if _, dup := seen[value]; dup {
			continue
		}
		seen[value] = struct{}{}
		cleaned = append(cleaned, value)
	}
	if len(cleaned) == 0 {
		cleaned = append(cleaned, defaults...)
	}
	return String(cleaned), nil
}

// Sorted returns all registered scopes sorted lexicographically (metadata
// endpoints do not care about the business order).
func Sorted() []string {
	out := append([]string(nil), All...)
	sort.Strings(out)
	return out
}
