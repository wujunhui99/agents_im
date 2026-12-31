package server

import (
	"context"
	"errors"
	"testing"

	"github.com/wujunhui99/agents_im/service/auth/internal/http/github/githubtest"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

var blockedSocialDomains = []string{
	"alice@agtsi.xyz",
	"Alice@AgenticIM.xyz",
	"alice@agtim.io",
	"ALICE@AGTRSI.XYZ",
}

func TestGoogleRejectsBlockedDomainForNewHumanAccount(t *testing.T) {
	for _, email := range blockedSocialDomains {
		t.Run(email, func(t *testing.T) {
			env := newGoogleEnv(t)
			env.fake.Claims.Email = email
			start := env.start(t)
			env.fake.Claims.Nonce = start.nonce
			env.fake.CodeChallenge = start.challenge

			rec := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
			if rec.Code != 400 {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			if _, message := decodeErrorEnvelope(t, rec); message != "email_domain_blocked" {
				t.Fatalf("message = %q, want email_domain_blocked", message)
			}
			if len(env.users.createCalls) != 0 {
				t.Fatalf("blocked domain must not call CreateUser: %+v", env.users.createCalls)
			}
			if _, err := env.store.FindIdentity(context.Background(), "google", env.fake.Claims.Subject); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("blocked domain must not bind an identity, err=%v", err)
			}
		})
	}
}

func TestGitHubRejectsBlockedDomainForNewHumanAccount(t *testing.T) {
	for _, email := range blockedSocialDomains {
		t.Run(email, func(t *testing.T) {
			env := newGitHubEnv(t)
			env.fake.Emails = []githubtest.Email{{Email: email, Primary: true, Verified: true}}
			start := env.start(t)

			rec := env.exchange(t, env.fake.Code, start.state, "", start.cookie, "")
			if rec.Code != 400 {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			if _, message := decodeErrorEnvelope(t, rec); message != "email_domain_blocked" {
				t.Fatalf("message = %q, want email_domain_blocked", message)
			}
			if len(env.users.createCalls) != 0 {
				t.Fatalf("blocked domain must not call CreateUser: %+v", env.users.createCalls)
			}
			if _, err := env.store.FindIdentity(context.Background(), "github", env.fake.FormatUserID()); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("blocked domain must not bind an identity, err=%v", err)
			}
		})
	}
}

// Existing accounts created before the policy must keep logging in through
// social providers, even when their email domain is one of the blocked ones.
func TestGoogleExistingBlockedDomainAccountStillLogsIn(t *testing.T) {
	env := newGoogleEnv(t)
	env.fake.Claims.Email = "alice@agtim.io"
	seed := env.users.addHuman("alice@agtim.io", "user", true)
	env.store.accounts[seed.GetUserId()] = &store.Account{
		AccountID: seed.GetUserId(), PublicID: seed.GetPublicUserId(), Email: "alice@agtim.io",
		DisplayName: "Seeded User", AccountTypeDB: 1, EmailVerified: true,
	}

	_, _, data := env.signIn(t)
	if len(env.users.createCalls) != 0 {
		t.Fatalf("CreateUser calls = %d, want 0 for an existing human", len(env.users.createCalls))
	}
	identity, err := env.store.FindIdentity(context.Background(), "google", env.fake.Claims.Subject)
	if err != nil || identity.AccountID != seed.GetUserId() {
		t.Fatalf("identity = %+v, err=%v", identity, err)
	}
	if data.UserID != seed.GetPublicUserId() || data.Token == "" {
		t.Fatalf("login payload = %+v", data)
	}
}

func TestGitHubExistingBlockedDomainAccountStillLogsIn(t *testing.T) {
	env := newGitHubEnv(t)
	env.fake.Emails = []githubtest.Email{{Email: "octocat@agtsi.xyz", Primary: true, Verified: true}}
	seed := env.users.addHuman("octocat@agtsi.xyz", "user", true)
	env.store.accounts[seed.GetUserId()] = &store.Account{
		AccountID: seed.GetUserId(), PublicID: seed.GetPublicUserId(), Email: "octocat@agtsi.xyz",
		DisplayName: "Seeded User", AccountTypeDB: 1, EmailVerified: true,
	}

	_, _, data := env.signIn(t)
	if len(env.users.createCalls) != 0 {
		t.Fatalf("CreateUser calls = %d, want 0 for an existing human", len(env.users.createCalls))
	}
	identity, err := env.store.FindIdentity(context.Background(), "github", env.fake.FormatUserID())
	if err != nil || identity.AccountID != seed.GetUserId() {
		t.Fatalf("identity = %+v, err=%v", identity, err)
	}
	if data.UserID != seed.GetPublicUserId() || data.Token == "" {
		t.Fatalf("login payload = %+v", data)
	}
}
