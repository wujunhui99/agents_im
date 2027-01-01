package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/service/credit/internal/credit"
)

const testJWTSecret = "credit-test-secret"

type fakeCreditService struct {
	grantInput       credit.GrantInput
	grantResult      credit.GrantResult
	grantErr         error
	revokeInput      credit.RevokeInput
	revokeResult     credit.RevokeResult
	revokeErr        error
	spendInput       credit.SpendInput
	spendResult      credit.SpendResult
	spendErr         error
	forceExpireInput credit.ForceExpireInput
	forceExpireErr   error
	balanceInput     credit.BalanceInput
	balanceErr       error
	ledgerInput      credit.LedgerInput
	ledgerErr        error
	reconcileInput   credit.ReconcileInput
	reconcileErr     error
	pingErr          error
}

func (f *fakeCreditService) Grant(_ context.Context, in credit.GrantInput) (credit.GrantResult, error) {
	f.grantInput = in
	return f.grantResult, f.grantErr
}

func (f *fakeCreditService) Revoke(_ context.Context, in credit.RevokeInput) (credit.RevokeResult, error) {
	f.revokeInput = in
	return f.revokeResult, f.revokeErr
}

func (f *fakeCreditService) Spend(_ context.Context, in credit.SpendInput) (credit.SpendResult, error) {
	f.spendInput = in
	return f.spendResult, f.spendErr
}

func (f *fakeCreditService) ForceExpire(_ context.Context, in credit.ForceExpireInput) (credit.ForceExpireResult, error) {
	f.forceExpireInput = in
	return credit.ForceExpireResult{}, f.forceExpireErr
}

func (f *fakeCreditService) Balance(_ context.Context, in credit.BalanceInput) (credit.BalanceResult, error) {
	f.balanceInput = in
	return credit.BalanceResult{}, f.balanceErr
}

func (f *fakeCreditService) Ledger(_ context.Context, in credit.LedgerInput) (credit.LedgerPage, error) {
	f.ledgerInput = in
	return credit.LedgerPage{}, f.ledgerErr
}

func (f *fakeCreditService) Reconcile(_ context.Context, in credit.ReconcileInput) (credit.ReconcileResult, error) {
	f.reconcileInput = in
	return credit.ReconcileResult{}, f.reconcileErr
}

func (f *fakeCreditService) Ping(context.Context) error { return f.pingErr }

func newTestHandler(t *testing.T) (*Handler, *fakeCreditService) {
	t.Helper()
	service := &fakeCreditService{}
	auth := NewAuthenticator(AuthConfig{
		JWTSecret:       testJWTSecret,
		JWTAccessExpire: 86400,
		AdminToken:      "admin-secret",
		InternalToken:   "internal-secret",
	})
	return NewHandler(service, auth), service
}

func humanToken(t *testing.T, publicID string) string {
	t.Helper()
	manager := token.NewHMACTokenManager(testJWTSecret, time.Hour)
	raw, _, err := manager.IssueForAccount("1001", publicID, "human@example.test", "human", "test", "127.0.0.1")
	if err != nil {
		t.Fatalf("issue human token: %v", err)
	}
	return raw
}

func agentToken(t *testing.T, publicID string) string {
	t.Helper()
	manager := token.NewHMACTokenManager(testJWTSecret, time.Hour)
	raw, _, err := manager.IssueForAccount("2002", publicID, "agent@example.test", "agent", "test", "127.0.0.1")
	if err != nil {
		t.Fatalf("issue agent token: %v", err)
	}
	return raw
}

type envelope struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func perform(t *testing.T, handler http.HandlerFunc, method, target, body string, headers map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	handler(recorder, request)

	var decoded envelope
	if recorder.Body.Len() > 0 {
		if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("decode response %q: %v", recorder.Body.String(), err)
		}
	}
	return recorder, decoded
}

func bearer(raw string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + raw}
}

func TestBusinessJWTAllowsOwnOwner(t *testing.T) {
	handler, service := newTestHandler(t)
	humanID := "hum_AAAAAAAAAAAAAAAAAAAAAA"

	recorder, decoded := perform(t, handler.Balance(), http.MethodGet,
		"/c/credit/balance?owner_type=user&owner_id="+humanID+"&currency=USD", "",
		bearer(humanToken(t, humanID)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if decoded.Code != "OK" {
		t.Fatalf("code = %q", decoded.Code)
	}
	if service.balanceInput.OwnerType != "user" || service.balanceInput.OwnerID != humanID {
		t.Fatalf("balance input = %+v", service.balanceInput)
	}
}

func TestBusinessJWTRejectsOtherOwnerAndOrg(t *testing.T) {
	handler, _ := newTestHandler(t)
	humanID := "hum_AAAAAAAAAAAAAAAAAAAAAA"
	tokenHeaders := bearer(humanToken(t, humanID))

	recorder, _ := perform(t, handler.Balance(), http.MethodGet,
		"/c/credit/balance?owner_type=user&owner_id=hum_BBBBBBBBBBBBBBBBBBBBBB", "", tokenHeaders)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("other owner status = %d, want 403", recorder.Code)
	}

	recorder, _ = perform(t, handler.Balance(), http.MethodGet,
		"/c/credit/balance?owner_type=org&owner_id=org_BBBBBBBBBBBBBBBBBBBBBB", "", tokenHeaders)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("org status = %d, want 403", recorder.Code)
	}
}

func TestAgentTokenSpendsOwnCreditAndCannotSpoofOperator(t *testing.T) {
	handler, service := newTestHandler(t)
	agentID := "agt_AAAAAAAAAAAAAAAAAAAAAA"
	headers := bearer(agentToken(t, agentID))
	headers["X-Operator-Id"] = "someone-else"

	body := `{"owner_type":"agent","owner_id":"` + agentID + `","amount":"1","currency":"USD","biz_type":"mcp_call","biz_id":"call-1","reason":"tool"}`
	recorder, _ := perform(t, handler.Spend(), http.MethodPost, "/c/credit/spend", body, headers)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if service.spendInput.OwnerType != "agent" || service.spendInput.OwnerID != agentID {
		t.Fatalf("spend input = %+v", service.spendInput)
	}
	if service.spendInput.OperatorID != agentID {
		t.Fatalf("operator = %q, want the JWT public id (header must not spoof)", service.spendInput.OperatorID)
	}
}

func TestMissingTokenIsUnauthorized(t *testing.T) {
	handler, _ := newTestHandler(t)
	recorder, _ := perform(t, handler.Balance(), http.MethodGet,
		"/c/credit/balance?owner_type=user&owner_id=hum_AAAAAAAAAAAAAAAAAAAAAA", "", nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
}

func TestInternalTokenAllowsOrgOwner(t *testing.T) {
	handler, service := newTestHandler(t)
	orgID := "org_AAAAAAAAAAAAAAAAAAAAAA"
	headers := map[string]string{"X-Internal-Token": "internal-secret", "X-Operator-Id": "svc-billing"}

	recorder, _ := perform(t, handler.Balance(), http.MethodGet,
		"/c/credit/balance?owner_type=org&owner_id="+orgID, "", headers)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if service.balanceInput.OwnerID != orgID {
		t.Fatalf("balance input = %+v", service.balanceInput)
	}
}

func TestAdminEndpointsRequireAdminToken(t *testing.T) {
	handler, service := newTestHandler(t)
	body := `{"owner_type":"user","owner_id":"hum_AAAAAAAAAAAAAAAAAAAAAA","amount":"100","grant_kind":"permanent","expires_in_days":28,"currency":"USD","reason":"welcome","idempotency_key":"grant-1"}`

	recorder, _ := perform(t, handler.AdminGrant(), http.MethodPost, "/admin/credit/grant", body, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", recorder.Code)
	}

	recorder, _ = perform(t, handler.AdminGrant(), http.MethodPost, "/admin/credit/grant", body,
		map[string]string{"X-Admin-Token": "wrong"})
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", recorder.Code)
	}

	recorder, _ = perform(t, handler.AdminGrant(), http.MethodPost, "/admin/credit/grant", body,
		map[string]string{"X-Admin-Token": "admin-secret", "X-Operator-Id": "admin-1"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("admin status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if service.grantInput.Amount != "100" || service.grantInput.OperatorID != "admin-1" {
		t.Fatalf("grant input = %+v", service.grantInput)
	}
	if service.grantInput.GrantKind != "permanent" {
		t.Fatalf("grant kind = %q, want permanent", service.grantInput.GrantKind)
	}
}

func TestAdminGrantRejectsJSONNumberAmount(t *testing.T) {
	handler, _ := newTestHandler(t)
	body := `{"owner_type":"user","owner_id":"hum_AAAAAAAAAAAAAAAAAAAAAA","amount":100,"currency":"USD","idempotency_key":"grant-1"}`
	recorder, decoded := perform(t, handler.AdminGrant(), http.MethodPost, "/admin/credit/grant", body,
		map[string]string{"X-Admin-Token": "admin-secret"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
	if decoded.Code != "INVALID_ARGUMENT" {
		t.Fatalf("code = %q", decoded.Code)
	}
}

func TestInsufficientCreditMapsToConflict(t *testing.T) {
	handler, service := newTestHandler(t)
	service.spendErr = &credit.InsufficientCreditError{Available: "1.0000", Required: "2.0000"}
	agentID := "agt_AAAAAAAAAAAAAAAAAAAAAA"
	body := `{"owner_type":"agent","owner_id":"` + agentID + `","amount":"2","biz_type":"mcp_call","biz_id":"call-1"}`

	recorder, decoded := perform(t, handler.Spend(), http.MethodPost, "/c/credit/spend", body, bearer(agentToken(t, agentID)))
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", recorder.Code)
	}
	if decoded.Code != "INSUFFICIENT_CREDIT" {
		t.Fatalf("code = %q, want INSUFFICIENT_CREDIT", decoded.Code)
	}
}

func TestLedgerParsesCursorAndLimit(t *testing.T) {
	handler, service := newTestHandler(t)
	humanID := "hum_AAAAAAAAAAAAAAAAAAAAAA"
	cursor := credit.EncodeLedgerCursor(credit.LedgerCursor{
		CreatedAt: time.Date(2026, time.December, 5, 1, 2, 3, 0, time.UTC),
		TxID:      "ctx_AAAAAAAAAAAAAAAAAAAAAA",
	})
	target := "/c/credit/ledger?owner_type=user&owner_id=" + humanID + "&limit=2&cursor=" + cursor

	recorder, _ := perform(t, handler.Ledger(), http.MethodGet, target, "", bearer(humanToken(t, humanID)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if service.ledgerInput.Limit != 2 || service.ledgerInput.Cursor == nil || service.ledgerInput.Cursor.TxID != "ctx_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("ledger input = %+v", service.ledgerInput)
	}

	recorder, _ = perform(t, handler.Ledger(), http.MethodGet,
		"/c/credit/ledger?owner_type=user&owner_id="+humanID+"&cursor=not-a-cursor", "", bearer(humanToken(t, humanID)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid cursor status = %d, want 400", recorder.Code)
	}
}

func TestHealthz(t *testing.T) {
	handler, service := newTestHandler(t)
	recorder, _ := perform(t, handler.Healthz(), http.MethodGet, "/healthz", "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}

	service.pingErr = errors.New("db down")
	recorder, _ = perform(t, handler.Healthz(), http.MethodGet, "/healthz", "", nil)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", recorder.Code)
	}
}

func TestAdminForceExpireForwardsRequest(t *testing.T) {
	handler, service := newTestHandler(t)
	body := `{"owner_type":"user","owner_id":"hum_AAAAAAAAAAAAAAAAAAAAAA","currency":"USD","grant_id":"grt_AAAAAAAAAAAAAAAAAAAAAA","reason":"abuse","idempotency_key":"expire-1"}`
	recorder, _ := perform(t, handler.AdminForceExpire(), http.MethodPost, "/admin/credit/expire", body,
		map[string]string{"X-Admin-Token": "admin-secret", "X-Operator-Id": "admin-2"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if service.forceExpireInput.OwnerID != "hum_AAAAAAAAAAAAAAAAAAAAAA" ||
		service.forceExpireInput.GrantID != "grt_AAAAAAAAAAAAAAAAAAAAAA" ||
		service.forceExpireInput.IdempotencyKey != "expire-1" ||
		service.forceExpireInput.OperatorID != "admin-2" {
		t.Fatalf("force expire input = %+v", service.forceExpireInput)
	}

	recorder, _ = perform(t, handler.AdminForceExpire(), http.MethodPost, "/admin/credit/expire", body, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("missing admin token status = %d, want 401", recorder.Code)
	}
}

func TestAdminReconcileForwardsRequest(t *testing.T) {
	handler, service := newTestHandler(t)
	body := `{"owner_type":"agent","owner_id":"agt_AAAAAAAAAAAAAAAAAAAAAA","currency":"USD"}`
	recorder, _ := perform(t, handler.AdminReconcile(), http.MethodPost, "/admin/credit/reconcile", body,
		map[string]string{"X-Admin-Token": "admin-secret"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if service.reconcileInput.OwnerType != "agent" || service.reconcileInput.OwnerID != "agt_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("reconcile input = %+v", service.reconcileInput)
	}
}

func TestCreditRoutesUsePublicCPrefix(t *testing.T) {
	handler, _ := newTestHandler(t)
	registered := make(map[string]bool)
	for _, route := range creditRoutes(handler) {
		registered[route.Method+" "+route.Path] = true
	}
	for _, want := range []string{
		"GET /healthz",
		"POST /admin/credit/grant",
		"POST /admin/credit/revoke",
		"POST /admin/credit/expire",
		"POST /admin/credit/reconcile",
		"POST /c/credit/spend",
		"GET /c/credit/balance",
		"GET /c/credit/ledger",
	} {
		if !registered[want] {
			t.Errorf("missing credit route %s", want)
		}
	}
	for _, legacy := range []string{
		"POST /credit/spend",
		"GET /credit/balance",
		"GET /credit/ledger",
	} {
		if registered[legacy] {
			t.Errorf("legacy unprefixed credit route still registered: %s", legacy)
		}
	}
}
