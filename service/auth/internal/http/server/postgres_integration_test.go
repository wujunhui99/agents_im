//go:build integration

package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/config"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

// TestOAuthFlowAgainstPostgres exercises the real SQL: agent credential
// client_credentials, PKCE authorize + code exchange, refresh rotation and
// revocation. Requires a migrated local database (001..034):
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im_it \
//	  go test -tags integration ./service/auth/internal/http/server -run Postgres -count=1
func TestOAuthFlowAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for OAuth integration tests")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	uniq := time.Now().UnixNano()
	accountID := fmt.Sprintf("it-oauth-flow-%d", uniq)
	humanID := fmt.Sprintf("it-oauth-human-%d", uniq)
	humanPublicID := fmt.Sprintf("hum_%022d", uniq%1_000_000_000_000_000_000)
	clientID := fmt.Sprintf("agt_%022d", uniq%1_000_000_000_000_000_000)
	email := fmt.Sprintf("it-oauth-flow-%d@example.test", uniq)
	redirectURI := "https://client.example/callback"
	secret := "agts_integration_secret"
	password := "integration-password"

	secretHash, _ := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.MinCost)
	passwordHash, _ := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)

	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 2, $2, now(), $3)`, accountID, email, clientID); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	// 1 human + 1 agent share the email; the human authorizes via the session
	// cookie and the existing agent is reused.
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 1, $2, now(), $3)`, humanID, email, humanPublicID); err != nil {
		t.Fatalf("seed human account: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, humanID)
	})
	if _, err := db.ExecContext(ctx, `
insert into auth_credentials (account_id, password_hash, password_algo) values ($1, $2, 1)`,
		accountID, string(passwordHash)); err != nil {
		t.Fatalf("seed auth credential: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into agent_credentials (client_id, account_id, secret_hash, scopes)
values ($1, $2, $3, 'mcp:message.read mcp:message.write')`,
		clientID, accountID, string(secretHash)); err != nil {
		t.Fatalf("seed agent credential: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from auth_credentials where account_id = $1`, accountID)
		_, _ = db.ExecContext(context.Background(), `delete from agent_credentials where account_id = $1`, accountID)
	})
	// 034 backfills a client_credentials row; extend it for the interactive flow.
	if _, err := db.ExecContext(ctx, `
insert into oauth_clients (client_id, account_id, client_name, redirect_uris, grant_types, scopes)
values ($1, $2, 'Integration Agent', $3::jsonb, $4::jsonb, 'mcp:message.read mcp:message.write')
on conflict (client_id) do update
set redirect_uris = excluded.redirect_uris, grant_types = excluded.grant_types, scopes = excluded.scopes`,
		clientID, accountID, fmt.Sprintf(`["%s"]`, redirectURI),
		`["client_credentials","authorization_code","refresh_token"]`); err != nil {
		t.Fatalf("seed oauth client: %v", err)
	}

	st, err := store.NewPostgres(dsn)
	if err != nil {
		t.Fatalf("open oauth store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.Config{
		Name: "oauth", Host: "127.0.0.1", Port: 8089, DataSource: dsn,
		IssuerURL: "https://issuer.example", ResourceURL: "https://mcp.example",
		AccessTokenTTL: 3600, RefreshTokenTTL: 86400, AuthCodeTTL: 300,
		TokenAuth: appconfig.JWTAuthConfig{AccessSecret: "integration-secret", AccessExpire: 3600},
	}
	tokens := token.NewHMACTokenManager(cfg.TokenAuth.AccessSecret, time.Hour)
	humanToken, _, err := tokens.IssueForAccount(humanID, humanPublicID, email, "human", "integration", "127.0.0.1")
	if err != nil {
		t.Fatalf("issue human token: %v", err)
	}
	srv := New(cfg, st, tokens, log.New(io.Discard, "", 0))
	handler := srv.Handler(nil)

	tokenPost := func(form url.Values) (*httptest.ResponseRecorder, map[string]any) {
		req := httptest.NewRequest(http.MethodPost, "/c/auth/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		body := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec, body
	}

	// 1. client_credentials against the real agent_credentials join.
	rec, body := tokenPost(url.Values{
		"grant_type": {"client_credentials"}, "client_id": {clientID}, "client_secret": {secret},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("client_credentials = %d %s", rec.Code, rec.Body.String())
	}
	access := body["access_token"].(string)
	claims, err := tokens.Validate(access)
	if err != nil || claims.UserID != clientID || claims.Audience != "https://mcp.example" {
		t.Fatalf("access claims = %+v err=%v", claims, err)
	}
	if claims.ActSubject != "" {
		t.Fatalf("client_credentials token must not carry act: %+v", claims)
	}

	// 2. PKCE authorize + code exchange.
	verifier := strings.Repeat("integration-verifier-", 3)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	query := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirectURI},
		"scope": {"mcp:message.read"}, "state": {"it-state"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
	pageReq := httptest.NewRequest(http.MethodGet, "/c/auth/oauth/authorize?"+query.Encode(), nil)
	pageReq.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: humanToken})
	pageRec := httptest.NewRecorder()
	handler.ServeHTTP(pageRec, pageReq)
	if pageRec.Code != http.StatusOK {
		t.Fatalf("authorize page = %d %s", pageRec.Code, pageRec.Body.String())
	}
	match := consentTokenPattern.FindStringSubmatch(pageRec.Body.String())
	if len(match) != 2 {
		t.Fatalf("consent token missing: %s", pageRec.Body.String())
	}
	form := url.Values{}
	for key, values := range query {
		for _, value := range values {
			form.Add(key, value)
		}
	}
	form.Set("consent", "approve")
	form.Set("consent_token", match[1])
	req := httptest.NewRequest(http.MethodPost, "/c/auth/oauth/authorize", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: humanToken})
	authorizeRec := httptest.NewRecorder()
	handler.ServeHTTP(authorizeRec, req)
	if authorizeRec.Code != http.StatusFound {
		t.Fatalf("authorize = %d %s", authorizeRec.Code, authorizeRec.Body.String())
	}
	location, _ := url.Parse(authorizeRec.Header().Get("Location"))
	code := location.Query().Get("code")
	if code == "" || location.Query().Get("state") != "it-state" {
		t.Fatalf("authorize redirect = %s", location)
	}

	rec, body = tokenPost(url.Values{
		"grant_type": {"authorization_code"}, "client_id": {clientID}, "client_secret": {secret},
		"code": {code}, "redirect_uri": {redirectURI}, "code_verifier": {verifier},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("code exchange = %d %s", rec.Code, rec.Body.String())
	}
	refresh := body["refresh_token"].(string)
	exchanged, err := tokens.Validate(body["access_token"].(string))
	if err != nil || exchanged.UserID != clientID || exchanged.ActSubject != humanPublicID {
		t.Fatalf("code exchange claims = %+v err=%v", exchanged, err)
	}

	// 3. refresh rotation against the real token table.
	rec, rotated := tokenPost(url.Values{
		"grant_type": {"refresh_token"}, "client_id": {clientID}, "client_secret": {secret},
		"refresh_token": {refresh},
	})
	if rec.Code != http.StatusOK || rotated["refresh_token"] == refresh {
		t.Fatalf("refresh = %d %s", rec.Code, rec.Body.String())
	}
	rotatedClaims, err := tokens.Validate(rotated["access_token"].(string))
	if err != nil || rotatedClaims.ActSubject != humanPublicID {
		t.Fatalf("rotated claims = %+v err=%v", rotatedClaims, err)
	}
	rec, _ = tokenPost(url.Values{
		"grant_type": {"refresh_token"}, "client_id": {clientID}, "client_secret": {secret},
		"refresh_token": {refresh},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("old refresh replay = %d %s", rec.Code, rec.Body.String())
	}

	// 4. revoke the current access token; the row must be revoked.
	access = rotated["access_token"].(string)
	req = httptest.NewRequest(http.MethodPost, "/c/auth/oauth/revoke", strings.NewReader(url.Values{
		"client_id": {clientID}, "client_secret": {secret}, "token": {access},
	}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	revokeRec := httptest.NewRecorder()
	handler.ServeHTTP(revokeRec, req)
	if revokeRec.Code != http.StatusOK {
		t.Fatalf("revoke = %d %s", revokeRec.Code, revokeRec.Body.String())
	}
	var revoked bool
	if err := db.QueryRowContext(ctx, `
select revoked_at is not null from oauth_tokens where token_hash = $1`,
		hashOpaqueToken(access)).Scan(&revoked); err != nil {
		t.Fatalf("read token row: %v", err)
	}
	if !revoked {
		t.Fatal("revoked_at was not persisted")
	}
}

// TestAccountIdentityStoreAgainstPostgres exercises migration 036 through the
// real store: bind, read, touch and both unique constraints.
func TestAccountIdentityStoreAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for OAuth integration tests")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	uniq := time.Now().UnixNano()
	email := fmt.Sprintf("it-identity-store-%d@example.test", uniq)
	humanID := fmt.Sprintf("it-identity-store-human-%d", uniq)
	otherHumanID := fmt.Sprintf("it-identity-store-other-%d", uniq)
	publicPrefix := uniq % 1_000_000_000_000_000_000
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 1, $2, now(), $3), ($4, 1, $5, now(), $6)`,
		humanID, email, fmt.Sprintf("hum_%022d", publicPrefix),
		otherHumanID, fmt.Sprintf("other-%d@example.test", uniq), fmt.Sprintf("hum_%022d", publicPrefix+1)); err != nil {
		t.Fatalf("seed accounts: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id in ($1, $2)`, humanID, otherHumanID)
	})

	st, err := store.NewPostgres(dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	subject := fmt.Sprintf("google-sub-%d", uniq)
	now := time.Now().UTC().Truncate(time.Second)
	if err := st.BindIdentity(ctx, store.Identity{
		Provider: "google", Subject: subject, AccountID: humanID, Email: email,
		EmailVerified: true, Picture: "https://example.test/a.png", CreatedAt: now, LastLoginAt: &now,
	}); err != nil {
		t.Fatalf("BindIdentity: %v", err)
	}
	identity, err := st.FindIdentity(ctx, "google", subject)
	if err != nil {
		t.Fatalf("FindIdentity: %v", err)
	}
	if identity.AccountID != humanID || !identity.EmailVerified || identity.Picture == "" {
		t.Fatalf("identity = %+v", identity)
	}

	later := now.Add(time.Minute)
	if err := st.TouchIdentity(ctx, "google", subject, email, true, "https://example.test/b.png", later); err != nil {
		t.Fatalf("TouchIdentity: %v", err)
	}
	identity, err = st.FindIdentity(ctx, "google", subject)
	if err != nil || identity.Picture != "https://example.test/b.png" || identity.LastLoginAt == nil {
		t.Fatalf("touched identity = %+v, err=%v", identity, err)
	}

	// Same subject, another account -> unique(provider, subject).
	if err := st.BindIdentity(ctx, store.Identity{Provider: "google", Subject: subject, AccountID: otherHumanID}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate subject err = %v, want ErrConflict", err)
	}
	// Same account, another Google subject -> unique(account_id, provider).
	if err := st.BindIdentity(ctx, store.Identity{Provider: "google", Subject: subject + "-other", AccountID: humanID}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate account/provider err = %v, want ErrConflict", err)
	}
}
