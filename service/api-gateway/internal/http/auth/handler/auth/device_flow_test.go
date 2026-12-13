package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/config"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/pkg/useragent"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"

	"github.com/zeromicro/go-zero/rest/pathvar"
)

// TestDeviceSessionLifecycleAgainstRealRedisStore exercises the whole new-code
// path without PostgreSQL: real JWT manager, real Redis session store
// (miniredis), real edge authenticator (jti validation) and the real handlers.
// It reproduces the UAT scenario: two logins -> two sessions -> list/current ->
// single revoke -> old token rejected -> sign out everywhere -> all rejected.
func TestDeviceSessionLifecycleAgainstRealRedisStore(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	store := middleware.NewRedisSessionStoreWithClient(client)

	const secret = "device-lifecycle-secret"
	tokens := token.NewHMACTokenManager(secret, time.Hour)
	authenticator := gatewayauth.New(config.JWTAuthConfig{AccessSecret: secret, AccessExpire: 3600}, store)
	svcCtx := &svc.ServiceContext{Sessions: store}

	const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/120.0 Safari/537.36"
	login := func(userID string) (string, token.Claims) {
		raw, claims, err := tokens.Issue(userID, "", "macos", "203.0.113.9")
		if err != nil {
			t.Fatalf("issue token: %v", err)
		}
		if err := store.Create(context.Background(), middleware.Session{
			UserID: claims.UserID, JTI: claims.JTI, Device: claims.Device,
			DeviceName: useragent.Describe(userAgent), UserAgent: userAgent, IP: claims.LoginIP,
			CreatedAt: claims.IssuedAt, LastSeenAt: claims.IssuedAt, ExpiresAt: claims.ExpiresAt,
		}, time.Hour, 20); err != nil {
			t.Fatalf("create session: %v", err)
		}
		return raw, claims
	}

	tokenA, claimsA := login("u1")
	tokenB, claimsB := login("u1")
	if claimsA.JTI == claimsB.JTI {
		t.Fatal("two logins must produce two distinct jtis")
	}

	authenticatedRequest := func(raw, method, target string) *http.Request {
		claims, err := authenticator.Authenticate(context.Background(), raw)
		if err != nil {
			t.Fatalf("authenticate %s %s: %v", method, target, err)
		}
		request := httptest.NewRequest(method, target, nil)
		return request.WithContext(gatewayauth.WithClaims(request.Context(), claims))
	}

	// --- list: 2 sessions, exactly one current (A) ---
	recorder := httptest.NewRecorder()
	ListDevicesHandler(svcCtx)(recorder, authenticatedRequest(tokenA, http.MethodGet, "/auth/devices"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var listing struct {
		Data struct {
			Total   int `json:"total"`
			Devices []struct {
				ID         string `json:"id"`
				DeviceName string `json:"device_name"`
				Current    bool   `json:"current"`
			} `json:"devices"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &listing); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listing.Data.Total != 2 || len(listing.Data.Devices) != 2 {
		t.Fatalf("list = %+v, want 2 sessions", listing.Data)
	}
	current := 0
	for _, device := range listing.Data.Devices {
		if device.Current {
			current++
			if device.ID != claimsA.JTI {
				t.Fatalf("current = %q, want %q", device.ID, claimsA.JTI)
			}
		}
		if device.DeviceName != "macOS · Chrome" {
			t.Fatalf("device_name = %q", device.DeviceName)
		}
	}
	if current != 1 {
		t.Fatalf("current markers = %d, want 1", current)
	}

	// --- revoke B; A keeps working, B's token is rejected ---
	revokeRequest := authenticatedRequest(tokenA, http.MethodDelete, "/auth/devices/"+claimsB.JTI)
	revokeRequest = pathvar.WithVars(revokeRequest, map[string]string{"id": claimsB.JTI})
	recorder = httptest.NewRecorder()
	RevokeDeviceHandler(svcCtx)(recorder, revokeRequest)
	if recorder.Code != http.StatusOK {
		t.Fatalf("revoke status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if _, err := authenticator.Authenticate(context.Background(), tokenB); err == nil {
		t.Fatal("revoked session's token is still accepted by the edge authenticator")
	}
	if _, err := authenticator.Authenticate(context.Background(), tokenA); err != nil {
		t.Fatalf("surviving session was rejected: %v", err)
	}

	// --- foreign revoke is 404 and does not touch the owner ---
	tokenOther, claimsOther := login("u2")
	foreignRequest := authenticatedRequest(tokenOther, http.MethodDelete, "/auth/devices/"+claimsA.JTI)
	foreignRequest = pathvar.WithVars(foreignRequest, map[string]string{"id": claimsA.JTI})
	recorder = httptest.NewRecorder()
	RevokeDeviceHandler(svcCtx)(recorder, foreignRequest)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("foreign revoke status = %d, want 404", recorder.Code)
	}
	if _, err := authenticator.Authenticate(context.Background(), tokenA); err != nil {
		t.Fatalf("foreign revoke invalidated the owner's session: %v", err)
	}
	if _, err := authenticator.Authenticate(context.Background(), tokenOther); err != nil {
		t.Fatalf("owning user's session was touched: %v", err)
	}
	_ = claimsOther

	// --- sign out everywhere rejects every remaining token ---
	recorder = httptest.NewRecorder()
	LogoutAllHandler(svcCtx)(recorder, authenticatedRequest(tokenA, http.MethodPost, "/auth/logout-all"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("logout-all status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if _, err := authenticator.Authenticate(context.Background(), tokenA); err == nil {
		t.Fatal("current token survived sign out everywhere")
	}
	if _, err := authenticator.Authenticate(context.Background(), tokenOther); err != nil {
		t.Fatalf("another account's session was revoked by u1's sign out everywhere: %v", err)
	}
}
