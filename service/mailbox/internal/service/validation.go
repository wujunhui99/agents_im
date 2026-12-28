package service

import (
	"strings"

	"github.com/google/uuid"
)

const (
	minPrefixLen = 3
	maxPrefixLen = 32

	agentIDPrefix    = "agt_"
	maxAgentIDLength = 4 + 64 // "agt_" plus at most 64 characters
)

// Reserved prefixes cannot be claimed. They are compared after the prefix has
// been trimmed and validated as lowercase.
var reservedPrefixes = map[string]struct{}{
	"admin":         {},
	"administrator": {},
	"postmaster":    {},
	"abuse":         {},
	"noreply":       {},
	"no-reply":      {},
	"root":          {},
	"support":       {},
	"mailer-daemon": {},
	"security":      {},
	"hostmaster":    {},
	"webmaster":     {},
	"www":           {},
	"mail":          {},
	"system":        {},
	"daemon":        {},
}

// NormalizePrefix trims and validates a requested mailbox prefix.
func NormalizePrefix(raw string) (string, error) {
	prefix := strings.TrimSpace(raw)
	if len(prefix) < minPrefixLen || len(prefix) > maxPrefixLen {
		return "", invalidArgument("prefix", "prefix must be 3-32 characters")
	}
	for i := 0; i < len(prefix); i++ {
		ch := prefix[i]
		if !isLowerAlphaNumeric(ch) && ch != '.' && ch != '_' && ch != '-' {
			return "", invalidArgument("prefix", "prefix may contain only lowercase letters, digits, '.', '_' and '-'")
		}
	}
	if !isLowerAlphaNumeric(prefix[0]) || !isLowerAlphaNumeric(prefix[len(prefix)-1]) {
		return "", invalidArgument("prefix", "prefix must start and end with a lowercase letter or digit")
	}
	if strings.Contains(prefix, "..") {
		return "", invalidArgument("prefix", "prefix must not contain consecutive dots")
	}
	if _, reserved := reservedPrefixes[prefix]; reserved {
		return "", invalidArgument("prefix", "prefix is reserved")
	}
	return prefix, nil
}

// ValidAgentID reports whether id has the public Agent-ID shape. Agent IDs are
// opaque strings minted by identity; this service only validates the prefix and
// bounded length to avoid coupling to identity's storage.
func ValidAgentID(id string) bool {
	id = strings.TrimSpace(id)
	if !strings.HasPrefix(id, agentIDPrefix) {
		return false
	}
	body := id[len(agentIDPrefix):]
	if len(body) < 1 || len(body) > maxAgentIDLength-len(agentIDPrefix) {
		return false
	}
	for i := 0; i < len(body); i++ {
		ch := body[i]
		if !isAlphaNumeric(ch) && ch != '_' && ch != '-' {
			return false
		}
	}
	return true
}

func isLowerAlphaNumeric(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')
}

func isAlphaNumeric(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
}

const messageIDPrefix = "msg_"

// ExternalMessageID renders the opaque API message identifier.
func ExternalMessageID(id uuid.UUID) string {
	return messageIDPrefix + strings.ReplaceAll(id.String(), "-", "")
}

// ParseMessageID parses the API form of a message identifier. Both a 32-hex
// UUID body and a canonical 36-character UUID body are accepted.
func ParseMessageID(raw string) (uuid.UUID, bool) {
	if !strings.HasPrefix(raw, messageIDPrefix) {
		return uuid.Nil, false
	}
	body := raw[len(messageIDPrefix):]
	if len(body) != 32 && len(body) != 36 {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(body)
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}
