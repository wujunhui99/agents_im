package accountpolicy

import (
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

func TestIsBlockedHumanRegistrationEmail(t *testing.T) {
	cases := []struct {
		name    string
		email   string
		blocked bool
	}{
		// Every explicitly listed product mail domain is blocked.
		{"agtsi", "alice@agtsi.xyz", true},
		{"agenticim", "alice@agenticim.xyz", true},
		{"agtim.io", "alice@agtim.io", true},
		{"agtrsi", "alice@agtrsi.xyz", true},
		// Mixed case and surrounding whitespace still match.
		{"mixed case agtsi", "Alice@AgTsI.XyZ", true},
		{"mixed case agenticim", "ALICE@AgenticIM.xyz", true},
		{"mixed case agtim.io", "  Alice@AGTIM.IO  ", true},
		{"mixed case agtrsi", "Alice@AgTrSi.XyZ", true},
		// Display-name form and FQDN trailing dot cannot bypass the match.
		{"display name form", "Alice <alice@agtim.io>", true},
		{"trailing dot", "alice@agtim.io.", true},
		// Allowed public domains.
		{"example.test", "alice@example.test", false},
		{"gmail", "alice@gmail.com", false},
		// Exact match only: lookalikes and subdomains are not our domain.
		{"suffix lookalike", "alice@evilagtim.io", false},
		{"subdomain", "alice@mail.agtim.io", false},
		{"prefix lookalike", "alice@agtim.io.evil.example", false},
		// Legacy mailbox domain is NOT in the explicit four-domain list.
		{"legacy agtim.xyz", "alice@agtim.xyz", false},
		// Malformed / empty input never panics and is not blocked.
		{"empty", "", false},
		{"no at", "alice", false},
		{"empty domain", "alice@", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsBlockedHumanRegistrationEmail(tc.email); got != tc.blocked {
				t.Fatalf("IsBlockedHumanRegistrationEmail(%q) = %v, want %v", tc.email, got, tc.blocked)
			}
			err := ValidateHumanRegistrationEmail(tc.email)
			if tc.blocked {
				if err == nil {
					t.Fatalf("ValidateHumanRegistrationEmail(%q) = nil, want error", tc.email)
				}
				appErr := apperror.From(err)
				if appErr == nil || appErr.Code != apperror.CodeInvalidArgument {
					t.Fatalf("ValidateHumanRegistrationEmail(%q) code = %v, want InvalidArgument", tc.email, err)
				}
			} else if err != nil {
				t.Fatalf("ValidateHumanRegistrationEmail(%q) = %v, want nil", tc.email, err)
			}
		})
	}
}
