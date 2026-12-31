// Package accountpolicy holds identity policies shared by every human account
// creation path: email registration (identity auth rpc), first-time social
// login account creation (identity oauth), and the central user-rpc CreateUser
// boundary. Keeping the policy here lets the passwordless refactor (#729) and
// SSO/OAuth work (#730) reuse one source of truth instead of duplicating it.
package accountpolicy

import (
	"net/mail"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

// blockedHumanRegistrationDomains are the product's own mail domains. Creating
// a NEW human account on one of them is rejected; existing accounts on these
// domains can still log in. Exact match only: subdomains are not blocked.
// NOTE: the legacy agtim.xyz mailbox domain is intentionally not listed here
// (issue #728 names exactly these four); adding it is a product decision.
var blockedHumanRegistrationDomains = map[string]struct{}{
	"agtsi.xyz":     {},
	"agenticim.xyz": {},
	"agtim.io":      {},
	"agtrsi.xyz":    {},
}

// blockedHumanRegistrationEmailMessage is the single user-facing rejection
// message returned by every account-creation entrypoint.
const blockedHumanRegistrationEmailMessage = "email domain is not allowed"

// emailDomain extracts the lower-cased domain of email. It accepts raw input
// (whitespace, mixed case, "Name <addr@domain>" form) and is tolerant of
// malformed addresses, returning "" when no domain can be extracted. A
// trailing dot (FQDN form) is stripped so it cannot bypass the exact match.
func emailDomain(email string) string {
	trimmed := strings.TrimSpace(email)
	if address, err := mail.ParseAddress(trimmed); err == nil {
		trimmed = address.Address
	}
	normalized := strings.ToLower(strings.TrimSpace(trimmed))
	at := strings.LastIndexByte(normalized, '@')
	if at < 0 || at == len(normalized)-1 {
		return ""
	}
	return strings.TrimRight(normalized[at+1:], ".")
}

// IsBlockedHumanRegistrationEmail reports whether email belongs to one of the
// product's own mail domains and therefore cannot back a NEW human account.
// It must only be consulted on the account-creation path, never on login.
func IsBlockedHumanRegistrationEmail(email string) bool {
	_, blocked := blockedHumanRegistrationDomains[emailDomain(email)]
	return blocked
}

// ValidateHumanRegistrationEmail returns an InvalidArgument apperror when a new
// human account would use one of the product's own mail domains. It returns nil
// for every other address; callers must enforce it before creating a human
// account, regardless of client-side validation.
func ValidateHumanRegistrationEmail(email string) error {
	if IsBlockedHumanRegistrationEmail(email) {
		return apperror.InvalidArgument(blockedHumanRegistrationEmailMessage)
	}
	return nil
}
