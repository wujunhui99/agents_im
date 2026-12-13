package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"

	"github.com/zeromicro/go-zero/rest/pathvar"
)

type fakeHandlerSessions struct {
	active map[string]middleware.Session
}

func newFakeHandlerSessions() *fakeHandlerSessions {
	return &fakeHandlerSessions{active: map[string]middleware.Session{}}
}

func (s *fakeHandlerSessions) Create(_ context.Context, session middleware.Session, _ time.Duration, _ int) error {
	s.active[session.UserID+"\x00"+session.JTI] = session
	return nil
}

func (s *fakeHandlerSessions) Validate(_ context.Context, userID, _, jti string) error {
	if _, ok := s.active[userID+"\x00"+jti]; !ok {
		return apperror.Unauthenticated("token session is not active")
	}
	return nil
}

func (s *fakeHandlerSessions) List(_ context.Context, userID string) ([]middleware.Session, error) {
	sessions := make([]middleware.Session, 0)
	for _, session := range s.active {
		if session.UserID == userID {
			sessions = append(sessions, session)
		}
	}
	return sessions, nil
}

func (s *fakeHandlerSessions) Revoke(_ context.Context, userID, jti string) error {
	key := userID + "\x00" + jti
	if _, ok := s.active[key]; !ok {
		return middleware.ErrSessionNotFound
	}
	delete(s.active, key)
	return nil
}

func (s *fakeHandlerSessions) RevokeAll(_ context.Context, userID, keepJTI string) (int, error) {
	revoked := 0
	for key, session := range s.active {
		if session.UserID != userID || session.JTI == keepJTI {
			continue
		}
		delete(s.active, key)
		revoked++
	}
	return revoked, nil
}

func authRequest(method, target, userID, jti string) *http.Request {
	request := httptest.NewRequest(method, target, nil)
	ctx := context.WithValue(request.Context(), ctxuser.UserIDClaim, userID)
	ctx = context.WithValue(ctx, gatewayauth.SessionIDClaim, jti)
	return request.WithContext(ctx)
}

type deviceEnvelope struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Total   int `json:"total"`
		Devices []struct {
			ID         string `json:"id"`
			Device     string `json:"device"`
			DeviceName string `json:"device_name"`
			IP         string `json:"ip"`
			UserAgent  string `json:"user_agent"`
			Current    bool   `json:"current"`
			CreatedAt  string `json:"created_at"`
		} `json:"devices"`
	} `json:"data"`
}

func TestListDevicesHandlerReturnsEnvelopeWithCurrentSession(t *testing.T) {
	store := newFakeHandlerSessions()
	now := time.Now().UTC()
	store.active["u1\x00jti-current"] = middleware.Session{
		UserID: "u1", JTI: "jti-current", DeviceName: "macOS · Chrome", IP: "203.0.113.9",
		CreatedAt: now, LastSeenAt: now,
	}
	store.active["u1\x00jti-other"] = middleware.Session{
		UserID: "u1", JTI: "jti-other", DeviceName: "iPhone · Safari",
		CreatedAt: now.Add(-2 * time.Hour), LastSeenAt: now.Add(-2 * time.Hour),
	}
	svcCtx := &svc.ServiceContext{Sessions: store}

	request := authRequest(http.MethodGet, "/auth/devices", "u1", "jti-current")
	request.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh) Chrome/120")
	recorder := httptest.NewRecorder()
	ListDevicesHandler(svcCtx)(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var envelope deviceEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if envelope.Code != "OK" || envelope.Data.Total != 2 {
		t.Fatalf("envelope = %+v", envelope)
	}
	current := 0
	for _, device := range envelope.Data.Devices {
		if device.Current {
			current++
			if device.ID != "jti-current" {
				t.Fatalf("current id = %q", device.ID)
			}
		}
	}
	if current != 1 {
		t.Fatalf("current entries = %d", current)
	}
	if strings.Contains(recorder.Body.String(), "token") {
		t.Fatalf("device payload must not expose tokens: %s", recorder.Body.String())
	}
}

func TestRevokeDeviceHandlerMapsUnknownSessionTo404(t *testing.T) {
	store := newFakeHandlerSessions()
	store.active["u1\x00jti-1"] = middleware.Session{UserID: "u1", JTI: "jti-1", CreatedAt: time.Now().UTC()}
	svcCtx := &svc.ServiceContext{Sessions: store}

	request := authRequest(http.MethodDelete, "/auth/devices/jti-1", "u1", "jti-2")
	request = pathvar.WithVars(request, map[string]string{"id": "jti-1"})
	recorder := httptest.NewRecorder()
	RevokeDeviceHandler(svcCtx)(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if _, ok := store.active["u1\x00jti-1"]; ok {
		t.Fatal("session was not revoked")
	}

	request = authRequest(http.MethodDelete, "/auth/devices/missing", "u1", "jti-2")
	request = pathvar.WithVars(request, map[string]string{"id": "missing"})
	recorder = httptest.NewRecorder()
	RevokeDeviceHandler(svcCtx)(recorder, request)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "NOT_FOUND") {
		t.Fatalf("body = %s", recorder.Body.String())
	}
}

func TestLogoutAllHandlerDefaultsToEveryDevice(t *testing.T) {
	store := newFakeHandlerSessions()
	now := time.Now().UTC()
	store.active["u1\x00jti-current"] = middleware.Session{UserID: "u1", JTI: "jti-current", CreatedAt: now}
	store.active["u1\x00jti-other"] = middleware.Session{UserID: "u1", JTI: "jti-other", CreatedAt: now}
	svcCtx := &svc.ServiceContext{Sessions: store}

	request := authRequest(http.MethodPost, "/auth/logout-all", "u1", "jti-current")
	recorder := httptest.NewRecorder()
	LogoutAllHandler(svcCtx)(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if len(store.active) != 0 {
		t.Fatalf("sessions left = %d, want 0", len(store.active))
	}
}

func TestDeviceHandlersRejectAnonymousRequests(t *testing.T) {
	svcCtx := &svc.ServiceContext{Sessions: newFakeHandlerSessions()}
	for name, handler := range map[string]http.HandlerFunc{
		"list":   ListDevicesHandler(svcCtx),
		"logout": LogoutAllHandler(svcCtx),
	} {
		recorder := httptest.NewRecorder()
		handler(recorder, httptest.NewRequest(http.MethodGet, "/auth/devices", nil))
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("%s anonymous status = %d, want 401", name, recorder.Code)
		}
	}
}
