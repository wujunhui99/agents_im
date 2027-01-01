package service

import (
	"strings"

	"github.com/google/uuid"

	"github.com/wujunhui99/agents_im/pkg/publicid"
)

const (
	minPrefixLen = 3
	maxPrefixLen = 32

	agentIDPrefix    = "agt_"
	humanIDPrefix    = "hum_"
	maxAgentIDLength = 4 + 64 // "agt_" plus at most 64 characters
	maxDomainLength  = 253
)

// publicReservedPrefixes are the only reserved mailbox local parts published
// publicly. They match Gmail's publicly named reserved usernames and are
// compared after the prefix has been trimmed and validated as lowercase.
var publicReservedPrefixes = map[string]struct{}{
	"abuse":      {},
	"postmaster": {},
}

// privateReservedPrefixes are internal/system names reserved as private
// anti-abuse rules. They are not published as a public list, but validation
// rejects them alongside the public set.
var privateReservedPrefixes = map[string]struct{}{
	"admin":         {},
	"administrator": {},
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

// isReservedPrefix reports whether prefix belongs to the public or private
// reserved set.
func isReservedPrefix(prefix string) bool {
	if _, reserved := publicReservedPrefixes[prefix]; reserved {
		return true
	}
	_, reserved := privateReservedPrefixes[prefix]
	return reserved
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
	if isReservedPrefix(prefix) {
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

// ValidHumanAccountID reports whether id has the public human-account shape
// (hum_ followed by 1-64 letters, digits, '_' or '-'). The value is opaque; no
// identity-owned table is consulted.
func ValidHumanAccountID(id string) bool {
	return validPublicID(id, humanIDPrefix)
}

// ValidOwnerID accepts a public human/Agent id, an internal numeric account id,
// or a legacy alias key. The store resolves it to the canonical owner account.
func ValidOwnerID(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	if ValidAgentID(id) || ValidHumanAccountID(id) {
		return true
	}
	if len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return true
}

// ValidOrganizationID reports whether id is a well-formed organization public
// id (org_ + 22 base62). No organizations-owned table is consulted: the BFF
// resolves the organization and verifies caller membership before calling this
// service, which keeps the mailbox service a leaf.
func ValidOrganizationID(id string) bool {
	kind, err := publicid.Parse(id)
	return err == nil && kind == publicid.KindOrg
}

func validPublicID(id, prefix string) bool {
	if !strings.HasPrefix(id, prefix) {
		return false
	}
	body := id[len(prefix):]
	if len(body) < 1 || len(body) > 64 {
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

// NormalizeDomain canonicalises a mailbox domain the same way the config
// package does: trim surrounding whitespace, lowercase and remove one trailing
// root dot.
func NormalizeDomain(domain string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
}

// ValidDomainShape checks the domain syntax accepted by configuration: no
// empty labels, lowercase letters/digits/hyphen labels of at most 63 chars that
// never start or end with a hyphen, and at most 253 characters overall.
func ValidDomainShape(domain string) bool {
	if domain == "" || len(domain) > maxDomainLength {
		return false
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			ch := label[i]
			if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' {
				return false
			}
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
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
