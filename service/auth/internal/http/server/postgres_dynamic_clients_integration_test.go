//go:build integration

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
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

// TestDynamicClientFlowsAgainstPostgres is the Codex-style end-to-end test
// against the real schema: RFC 7591 registration of a public client with a
// loopback redirect, PKCE authorize + code exchange with no client secret, and
// a CIMD client whose metadata is served by a local TLS document server.
//
// Requires a database migrated through 035:
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im_it \
//	  go test -tags integration ./service/auth/internal/http/server -run Dynamic -count=1
func TestDynamicClientFlowsAgainstPostgres(t *testing.T) {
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
	accountID := fmt.Sprintf("it-oauth-dcr-%d", uniq)
	humanID := fmt.Sprintf("it-oauth-dcr-human-%d", uniq)
	humanPublicID := fmt.Sprintf("hum_%022d", uniq%1_000_000_000_000_000_000)
	email := fmt.Sprintf("it-oauth-dcr-%d@example.test", uniq)
	password := "integration-password"
	redirectURI := "http://127.0.0.1:1455/callback"

	passwordHash, _ := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 2, $2, now(), $3)`, accountID, email, fmt.Sprintf("agt_%022d", uniq%1_000_000_000_000_000_000)); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into auth_credentials (account_id, password_hash, password_algo) values ($1, $2, 1)`,
		accountID, string(passwordHash)); err != nil {
		t.Fatalf("seed auth credential: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
insert into accounts (account_id, account_type, email_normalized, email_verified_at, public_id)
values ($1, 1, $2, now(), $3)`, humanID, email, humanPublicID); err != nil {
		t.Fatalf("seed human account: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from auth_credentials where account_id = $1`, accountID)
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, humanID)
	})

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

	postForm := func(path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	register := func(payload any) map[string]any {
		t.Helper()
		body, _ := json.Marshal(payload)
		request := httptest.NewRequest(http.MethodPost, "/c/auth/oauth/register", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusCreated {
			t.Fatalf("register = %d body=%s", recorder.Code, recorder.Body.String())
		}
		var response map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode registration: %v", err)
		}
		return response
	}
	// The verifier must use the RFC 7636 unreserved character set, so it cannot
	// embed a CIMD URL directly.
	verifierFor := func(clientID string) string {
		sum := sha256.Sum256([]byte(clientID))
		return base64.RawURLEncoding.EncodeToString(sum[:])
	}
	authorize := func(clientID string) string {
		t.Helper()
		verifier := verifierFor(clientID)
		sum := sha256.Sum256([]byte(verifier))
		challenge := base64.RawURLEncoding.EncodeToString(sum[:])
		query := url.Values{
			"response_type":         {"code"},
			"client_id":             {clientID},
			"redirect_uri":          {redirectURI},
			"scope":                 {"mcp:message.read"},
			"state":                 {"it-dcr-state"},
			"code_challenge":        {challenge},
			"code_challenge_method": {"S256"},
		}
		page := httptest.NewRequest(http.MethodGet, "/c/auth/oauth/authorize?"+query.Encode(), nil)
		page.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: humanToken})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, page)
		if rec.Code != http.StatusOK {
			t.Fatalf("authorize page = %d body=%s", rec.Code, rec.Body.String())
		}
		match := consentTokenPattern.FindStringSubmatch(rec.Body.String())
		if len(match) != 2 {
			t.Fatalf("consent token missing: %s", rec.Body.String())
		}
		form := url.Values{}
		for key, values := range query {
			for _, value := range values {
				form.Add(key, value)
			}
		}
		form.Set("consent", "approve")
		form.Set("agent_id", agentChoiceCreate)
		form.Set("consent_token", match[1])
		req := httptest.NewRequest(http.MethodPost, "/c/auth/oauth/authorize", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: humanToken})
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound {
			t.Fatalf("authorize = %d body=%s", rec.Code, rec.Body.String())
		}
		location, _ := url.Parse(rec.Header().Get("Location"))
		if location.Query().Get("state") != "it-dcr-state" {
			t.Fatalf("authorize redirect = %s", location)
		}
		return location.Query().Get("code")
	}

	// 1. DCR: Codex registers a public loopback client.
	registration := register(map[string]any{
		"redirect_uris":              []string{redirectURI},
		"client_name":                "Codex CLI",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
	dcrClientID := registration["client_id"].(string)
	if _, ok := registration["client_secret"]; ok {
		t.Fatalf("public DCR client received a secret: %v", registration)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from oauth_clients where client_id = $1`, dcrClientID)
	})
	var dcrSource string
	var dcrAccount sql.NullString
	if err := db.QueryRowContext(ctx, `
select source, account_id from oauth_clients where client_id = $1`, dcrClientID).Scan(&dcrSource, &dcrAccount); err != nil {
		t.Fatalf("read DCR client: %v", err)
	}
	if dcrSource != store.ClientSourceDCR || dcrAccount.Valid {
		t.Fatalf("DCR row = source=%q account=%v", dcrSource, dcrAccount)
	}

	code := authorize(dcrClientID)
	verifier := verifierFor(dcrClientID)
	recorder := postForm("/c/auth/oauth/token", url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {dcrClientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("DCR token exchange = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var tokenBody map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &tokenBody)
	claims, err := tokens.Validate(tokenBody["access_token"].(string))
	if err != nil || claims.ClientID != dcrClientID || claims.Audience != "https://mcp.example" {
		t.Fatalf("access claims = %+v err=%v", claims, err)
	}
	recorder = postForm("/c/auth/oauth/token", url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {dcrClientID},
		"refresh_token": {tokenBody["refresh_token"].(string)},
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("DCR refresh = %d body=%s", recorder.Code, recorder.Body.String())
	}

	// 2. CIMD: metadata document served locally; client_id is its URL.
	var metadataServer *httptest.Server
	metadataServer = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id":                  metadataServer.URL + "/client.json",
			"client_name":                "CIMD Integration Client",
			"redirect_uris":              []string{redirectURI},
			"grant_types":                []string{"authorization_code", "refresh_token"},
			"response_types":             []string{"code"},
			"token_endpoint_auth_method": "none",
			"scope":                      "mcp:message.read",
		})
	}))
	t.Cleanup(metadataServer.Close)
	srv.cimd.client = metadataServer.Client()
	srv.cimd.isPublicIP = func(net.IP) bool { return true }
	cimdClientID := metadataServer.URL + "/client.json"
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from oauth_clients where client_id = $1`, cimdClientID)
	})

	code = authorize(cimdClientID)
	recorder = postForm("/c/auth/oauth/token", url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {cimdClientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifierFor(cimdClientID)},
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("CIMD token exchange = %d body=%s", recorder.Code, recorder.Body.String())
	}
	_ = json.Unmarshal(recorder.Body.Bytes(), &tokenBody)
	claims, err = tokens.Validate(tokenBody["access_token"].(string))
	if err != nil || claims.ClientID != cimdClientID {
		t.Fatalf("CIMD access claims = %+v err=%v", claims, err)
	}
	var cimdSource string
	if err := db.QueryRowContext(ctx, `
select source from oauth_clients where client_id = $1`, cimdClientID).Scan(&cimdSource); err != nil {
		t.Fatalf("read CIMD client: %v", err)
	}
	if cimdSource != store.ClientSourceCIMD {
		t.Fatalf("CIMD row source = %q", cimdSource)
	}
}
