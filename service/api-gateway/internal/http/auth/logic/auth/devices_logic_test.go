package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
)

// fakeDeviceSessions is an in-memory SessionStore for the device-list tests.
type fakeDeviceSessions struct {
	active map[string]middleware.Session
}

func newFakeDeviceSessions() *fakeDeviceSessions {
	return &fakeDeviceSessions{active: map[string]middleware.Session{}}
}

func (s *fakeDeviceSessions) Create(_ context.Context, session middleware.Session, _ time.Duration, _ int) error {
	s.active[session.UserID+"\x00"+session.JTI] = session
	return nil
}

func (s *fakeDeviceSessions) Validate(_ context.Context, userID, _, jti string) error {
	if _, ok := s.active[userID+"\x00"+jti]; !ok {
		return apperror.Unauthenticated("token session is not active")
	}
	return nil
}

func (s *fakeDeviceSessions) List(_ context.Context, userID string) ([]middleware.Session, error) {
	sessions := make([]middleware.Session, 0)
	for _, session := range s.active {
		if session.UserID == userID {
			sessions = append(sessions, session)
		}
	}
	return sessions, nil
}

func (s *fakeDeviceSessions) Revoke(_ context.Context, userID, jti string) error {
	key := userID + "\x00" + jti
	if _, ok := s.active[key]; !ok {
		return middleware.ErrSessionNotFound
	}
	delete(s.active, key)
	return nil
}

func (s *fakeDeviceSessions) RevokeAll(_ context.Context, userID, keepJTI string) (int, error) {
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

func sessionContext(userID, jti, device string) context.Context {
	ctx := context.WithValue(context.Background(), ctxuser.UserIDClaim, userID)
	ctx = context.WithValue(ctx, gatewayauth.SessionIDClaim, jti)
	ctx = context.WithValue(ctx, gatewayauth.DeviceClaim, device)
	return ctx
}

func seedSession(store *fakeDeviceSessions, userID, jti, deviceName string, createdAt time.Time) {
	store.active[userID+"\x00"+jti] = middleware.Session{
		UserID:     userID,
		JTI:        jti,
		DeviceName: deviceName,
		IP:         "203.0.113.9",
		CreatedAt:  createdAt,
		LastSeenAt: createdAt,
	}
}

func TestListDevicesMarksTheCurrentSession(t *testing.T) {
	store := newFakeDeviceSessions()
	now := time.Now().UTC()
	seedSession(store, "u1", "jti-current", "macOS · Chrome", now)
	seedSession(store, "u1", "jti-other", "iPhone · Safari", now.Add(-time.Hour))
	seedSession(store, "u2", "jti-foreign", "Windows · Edge", now)
	svcCtx := &svc.ServiceContext{Sessions: store}

	resp, err := NewListDevicesLogic(sessionContext("u1", "jti-current", "macos"), svcCtx).ListDevices()
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	if resp.Data.Total != 2 || len(resp.Data.Devices) != 2 {
		t.Fatalf("total = %d, devices = %d; want 2", resp.Data.Total, len(resp.Data.Devices))
	}
	current := 0
	for _, device := range resp.Data.Devices {
		if device.Current {
			current++
			if device.ID != "jti-current" || device.DeviceName != "macOS · Chrome" {
				t.Fatalf("current device = %+v", device)
			}
		}
		if device.ID == "jti-foreign" {
			t.Fatal("another account's session leaked into the list")
		}
	}
	if current != 1 {
		t.Fatalf("current sessions = %d, want 1", current)
	}
}

// A token issued before per-session records existed has no stored metadata; the
// list must still show the device the request is coming from.
func TestListDevicesSynthesizesCurrentForLegacyToken(t *testing.T) {
	store := newFakeDeviceSessions()
	ctx := sessionContext("u1", "legacy-jti", "macos")
	ctx = WithClientIP(ctx, "198.51.100.7")
	ctx = WithClientUserAgent(ctx, "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/120.0 Safari/537.36")

	resp, err := NewListDevicesLogic(ctx, &svc.ServiceContext{Sessions: store}).ListDevices()
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	if resp.Data.Total != 1 || len(resp.Data.Devices) != 1 {
		t.Fatalf("total = %d, devices = %+v; want the synthesized current session", resp.Data.Total, resp.Data.Devices)
	}
	device := resp.Data.Devices[0]
	if !device.Current || device.ID != "legacy-jti" || device.DeviceName != "macOS · Chrome" {
		t.Fatalf("synthesized device = %+v", device)
	}
	if device.IP != "198.51.100.7" {
		t.Fatalf("ip = %q", device.IP)
	}
}

func TestRevokeDeviceCannotTouchAnotherAccount(t *testing.T) {
	store := newFakeDeviceSessions()
	seedSession(store, "owner", "jti-owner", "macOS · Chrome", time.Now().UTC())
	svcCtx := &svc.ServiceContext{Sessions: store}

	_, err := NewRevokeDeviceLogic(sessionContext("attacker", "jti-attacker", "macos"), svcCtx).
		RevokeDevice("jti-owner")
	if err == nil {
		t.Fatal("foreign session revocation succeeded")
	}
	if code := apperror.From(err).Code; code != apperror.CodeNotFound {
		t.Fatalf("error code = %q, want NOT_FOUND", code)
	}
	if _, ok := store.active["owner\x00jti-owner"]; !ok {
		t.Fatal("owner session was revoked by another account")
	}
}

func TestLogoutAllKeepsCurrentOnlyWhenAsked(t *testing.T) {
	store := newFakeDeviceSessions()
	now := time.Now().UTC()
	seedSession(store, "u1", "jti-current", "macOS · Chrome", now)
	seedSession(store, "u1", "jti-other", "iPhone · Safari", now.Add(-time.Hour))
	svcCtx := &svc.ServiceContext{Sessions: store}
	ctx := sessionContext("u1", "jti-current", "macos")

	resp, err := NewLogoutAllLogic(ctx, svcCtx).LogoutAll(&types.LogoutAllReq{KeepCurrent: true})
	if err != nil {
		t.Fatalf("LogoutAll: %v", err)
	}
	if resp.Data.RevokedCount != 1 || !resp.Data.KeptCurrent {
		t.Fatalf("logout-all data = %+v", resp.Data)
	}
	if _, ok := store.active["u1\x00jti-current"]; !ok {
		t.Fatal("keep_current revoked the current session")
	}

	resp, err = NewLogoutAllLogic(ctx, svcCtx).LogoutAll(nil)
	if err != nil {
		t.Fatalf("LogoutAll(all): %v", err)
	}
	if resp.Data.RevokedCount != 1 || resp.Data.KeptCurrent {
		t.Fatalf("logout-all data = %+v", resp.Data)
	}
	if len(store.active) != 0 {
		t.Fatalf("sessions left = %d, want 0", len(store.active))
	}
}

func TestDeviceLogicRequiresAuthenticationAndStore(t *testing.T) {
	if _, err := NewListDevicesLogic(context.Background(), &svc.ServiceContext{Sessions: newFakeDeviceSessions()}).ListDevices(); err == nil {
		t.Fatal("anonymous listing succeeded")
	}
	if _, err := NewListDevicesLogic(sessionContext("u1", "jti", "web"), &svc.ServiceContext{}).ListDevices(); err == nil {
		t.Fatal("listing without a session store succeeded")
	}
	if _, err := NewRevokeDeviceLogic(sessionContext("u1", "jti", "web"), &svc.ServiceContext{Sessions: newFakeDeviceSessions()}).RevokeDevice(" "); err == nil {
		t.Fatal("empty session id was accepted")
	}
}

func TestSessionErrorMapsMissingSessionToNotFound(t *testing.T) {
	if err := sessionError(middleware.ErrSessionNotFound); apperror.From(err).Code != apperror.CodeNotFound {
		t.Fatalf("mapped error = %v, want NOT_FOUND", err)
	}
	if err := sessionError(errors.New("boom")); apperror.From(err).Code != apperror.CodeInternal {
		t.Fatalf("mapped error = %v, want INTERNAL", err)
	}
}
