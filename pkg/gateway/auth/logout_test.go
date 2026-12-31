package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLogoutRevokesActiveSessionAndRejectsStaleToken(t *testing.T) {
	store := &fakeSessionStore{active: map[string]string{}}
	authenticator := New(testAuthConfig(), store)
	ctx := context.Background()

	raw, claims := issueToken(t, "usr_logout_1", "web")
	if err := store.SetActive(ctx, claims.UserID, claims.Device, claims.JTI, time.Hour); err != nil {
		t.Fatalf("set active: %v", err)
	}
	if err := authenticator.Logout(ctx, raw); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := authenticator.Authenticate(ctx, raw); err == nil {
		t.Fatal("logged-out token still authenticates")
	}

	// A fresh login creates a new active session; the old (stale) token must not
	// be able to sign it out again.
	newRaw, newClaims := issueToken(t, "usr_logout_1", "web")
	if err := store.SetActive(ctx, newClaims.UserID, newClaims.Device, newClaims.JTI, time.Hour); err != nil {
		t.Fatalf("set new active: %v", err)
	}
	if err := authenticator.Logout(ctx, raw); err != nil {
		t.Fatalf("stale Logout: %v", err)
	}
	if _, err := authenticator.Authenticate(ctx, newRaw); err != nil {
		t.Fatalf("stale token revoked the new session: %v", err)
	}
}

func TestSameOriginRequest(t *testing.T) {
	cases := []struct {
		name   string
		origin string
		site   string
		host   string
		want   bool
	}{
		{name: "no headers", host: "mail.agtim.io", want: true},
		{name: "same origin", host: "mail.agtim.io", origin: "https://mail.agtim.io", site: "same-origin", want: true},
		{name: "other origin", host: "mail.agtim.io", origin: "https://evil.example", site: "cross-site", want: false},
		{name: "null origin", host: "mail.agtim.io", origin: "null", want: false},
		{name: "cross-site fetch", host: "mail.agtim.io", origin: "https://mail.agtim.io", site: "cross-site", want: false},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPost, "https://"+tc.host+"/auth/logout", nil)
		req.Host = tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		if tc.site != "" {
			req.Header.Set("Sec-Fetch-Site", tc.site)
		}
		if got := SameOriginRequest(req); got != tc.want {
			t.Fatalf("%s: SameOriginRequest = %v, want %v", tc.name, got, tc.want)
		}
	}
}
