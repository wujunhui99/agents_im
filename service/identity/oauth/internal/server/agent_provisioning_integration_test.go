//go:build integration

package server

import (
	"context"
	"database/sql"
	"encoding/json"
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
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/config"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
)

// TestClientCredentialsSurvivesAgentProvisioningAndRotation is the token-endpoint
// half of the regression: a freshly provisioned Agent credential (registration)
// may not have an oauth_clients row, and rotation replaces its secret. Both must
// end in a persisted access token instead of a foreign-key 500 on
// oauth_tokens.client_id.
func TestClientCredentialsSurvivesAgentProvisioningAndRotation(t *testing.T) {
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
	accountID := fmt.Sprintf("it-oauth-prov-%d", uniq)
	clientID := fmt.Sprintf("agt_%022d", uniq%1_000_000_000_000_000_000)
	email := fmt.Sprintf("it-oauth-prov-%d@example.test", uniq)
	firstSecret := "agts_provisioned_first"
	secondSecret := "agts_provisioned_second"
	scopes := "mcp:message.read mcp:message.write"

	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 2, $2, now(), $3)`, accountID, email, clientID); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into profiles (account_id, display_name, name) values ($1, 'Provisioned Agent', 'Provisioned Agent')`,
		accountID); err != nil {
		t.Fatalf("seed profile: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from profiles where account_id = $1`, accountID)
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
	})

	firstHash, _ := bcrypt.GenerateFromPassword([]byte(firstSecret), bcrypt.MinCost)
	if _, err := db.ExecContext(ctx, `
insert into agent_credentials (client_id, account_id, secret_hash, scopes)
values ($1, $2, $3, $4)`, clientID, accountID, string(firstHash), scopes); err != nil {
		t.Fatalf("seed agent credential: %v", err)
	}
	// Deliberately no oauth_clients row: this is the state left by the bug.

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
	handler := New(cfg, st, tokens, log.New(io.Discard, "", 0)).Handler(nil)

	postToken := func(secret string) (int, map[string]any) {
		t.Helper()
		form := url.Values{
			"grant_type":    {"client_credentials"},
			"client_id":     {clientID},
			"client_secret": {secret},
		}
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		body := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}

	// 1. First client_credentials right after provisioning: no rotation yet.
	code, body := postToken(firstSecret)
	if code != http.StatusOK {
		t.Fatalf("client_credentials before rotation = %d %v", code, body)
	}
	assertProvisionedAgentClient(t, db, clientID, accountID, scopes)

	// 2. Rotation replaces the secret on the same credential/client. The old
	// secret must fail and the new one must still be able to persist a token.
	secondHash, _ := bcrypt.GenerateFromPassword([]byte(secondSecret), bcrypt.MinCost)
	if _, err := db.ExecContext(ctx, `
update agent_credentials set secret_hash = $2, updated_at = now() where account_id = $1`,
		accountID, string(secondHash)); err != nil {
		t.Fatalf("rotate secret: %v", err)
	}
	code, body = postToken(firstSecret)
	if code != http.StatusUnauthorized || body["error"] != "invalid_client" {
		t.Fatalf("old secret after rotation = %d %v, want 401 invalid_client", code, body)
	}
	code, body = postToken(secondSecret)
	if code != http.StatusOK {
		t.Fatalf("client_credentials after rotation = %d %v", code, body)
	}
	if body["access_token"] == nil || body["token_type"] != "Bearer" {
		t.Fatalf("unexpected token response: %v", body)
	}
	assertProvisionedAgentClient(t, db, clientID, accountID, scopes)

	var clientRows int
	if err := db.QueryRowContext(ctx,
		`select count(*) from oauth_clients where client_id = $1`, clientID).Scan(&clientRows); err != nil {
		t.Fatalf("count oauth_clients: %v", err)
	}
	if clientRows != 1 {
		t.Fatalf("oauth_clients rows = %d, want exactly 1", clientRows)
	}
	var tokenRows int
	if err := db.QueryRowContext(ctx,
		`select count(*) from oauth_tokens where client_id = $1`, clientID).Scan(&tokenRows); err != nil {
		t.Fatalf("count oauth_tokens: %v", err)
	}
	if tokenRows != 2 {
		t.Fatalf("oauth_tokens rows = %d, want 2 issued tokens", tokenRows)
	}
}

func assertProvisionedAgentClient(t *testing.T, db *sql.DB, clientID, accountID, scopes string) {
	t.Helper()
	var source, authMethod, boundAccount, boundScopes string
	if err := db.QueryRowContext(context.Background(), `
select source, token_endpoint_auth_method, account_id, scopes
from oauth_clients where client_id = $1`, clientID).
		Scan(&source, &authMethod, &boundAccount, &boundScopes); err != nil {
		t.Fatalf("oauth_clients row for %s is missing: %v", clientID, err)
	}
	if source != "agent" || authMethod != "client_secret_post" {
		t.Fatalf("client source/auth = %q/%q, want agent/client_secret_post", source, authMethod)
	}
	if boundAccount != accountID || boundScopes != scopes {
		t.Fatalf("client account/scopes = %q/%q, want %q/%q", boundAccount, boundScopes, accountID, scopes)
	}
}
