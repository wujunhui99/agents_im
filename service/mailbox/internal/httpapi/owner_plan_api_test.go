package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

const ownerPlanBody = `{"owner_account_id":"hum_test_owner","subscription_id":"sub_1","mailbox_seats":12,"status":"active","starts_at":"2026-01-01T00:00:00Z","expires_at":"2026-02-01T00:00:00Z","idempotency_key":"key_1"}`

func ownerPlanPostRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/internal/owner-plan", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testGrantToken)
	return req
}

func TestOwnerPlanRouteAuth(t *testing.T) {
	app := &stubApp{}
	handler := newTestAPI(app, nil, nil).Handler()

	// POST /internal/owner-plan accepts only MAILBOX_GRANT_TOKEN.
	postCases := []struct {
		name  string
		auth  string
		agent string
	}{
		{name: "missing authorization"},
		{name: "wrong grant token", auth: "Bearer wrong-token"},
		{name: "internal token is not a grant token", auth: "Bearer " + testInternalToken, agent: testAgentID},
		{name: "wrong scheme", auth: "Basic " + testGrantToken},
	}
	for _, tc := range postCases {
		t.Run("post "+tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/internal/owner-plan", strings.NewReader(ownerPlanBody))
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			if tc.agent != "" {
				req.Header.Set("X-Mail-Owner-ID", tc.agent)
			}
			recorder := perform(handler, req)
			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", recorder.Code)
			}
			if envelope := decodeErrorEnvelope(t, recorder); envelope.Error.Code != string(service.CodeUnauthenticated) {
				t.Fatalf("code = %q", envelope.Error.Code)
			}
		})
	}
	agentOnly := httptest.NewRequest(http.MethodPost, "/internal/owner-plan", strings.NewReader(ownerPlanBody))
	agentOnly.Header.Set("X-Mail-Owner-ID", testAgentID)
	if recorder := perform(handler, agentOnly); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("X-Mail-Owner-ID-only owner plan status = %d, want 401", recorder.Code)
	}
	if app.upsertOwnerPlanCalls != 0 {
		t.Fatalf("unauthorized owner plan reached the application %d time(s)", app.upsertOwnerPlanCalls)
	}

	// Grant token alone (no X-Mail-Owner-ID) authorizes; a junk X-Mail-Owner-ID is ignored.
	if recorder := perform(handler, ownerPlanPostRequest(ownerPlanBody)); recorder.Code != http.StatusOK {
		t.Fatalf("grant-token owner plan = %d %s", recorder.Code, recorder.Body.String())
	}
	withJunkHeader := ownerPlanPostRequest(ownerPlanBody)
	withJunkHeader.Header.Set("X-Mail-Owner-ID", "not-an-agent")
	if recorder := perform(handler, withJunkHeader); recorder.Code != http.StatusOK {
		t.Fatalf("owner plan with junk X-Mail-Owner-ID = %d %s", recorder.Code, recorder.Body.String())
	}
	if app.upsertOwnerPlanCalls != 2 {
		t.Fatalf("owner plan calls = %d, want 2", app.upsertOwnerPlanCalls)
	}
	if app.lastOwnerPlanReq.OwnerAccountID != "hum_test_owner" ||
		app.lastOwnerPlanReq.SubscriptionID != "sub_1" ||
		app.lastOwnerPlanReq.MailboxSeats == nil || *app.lastOwnerPlanReq.MailboxSeats != 12 ||
		app.lastOwnerPlanReq.Status != "active" ||
		app.lastOwnerPlanReq.StartsAt != "2026-01-01T00:00:00Z" ||
		app.lastOwnerPlanReq.ExpiresAt != "2026-02-01T00:00:00Z" ||
		app.lastOwnerPlanReq.IdempotencyKey != "key_1" {
		t.Fatalf("decoded owner plan request = %#v", app.lastOwnerPlanReq)
	}
	// Unconfigured grant token fails closed.
	unconfigured := newTestAPI(app, nil, func(opts *Options) { opts.GrantToken = "" }).Handler()
	if recorder := perform(unconfigured, ownerPlanPostRequest(ownerPlanBody)); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("owner plan without configured grant token = %d, want 401", recorder.Code)
	}

	// GET /internal/owner-plan/quota accepts only MAILBOX_INTERNAL_TOKEN, and
	// does not require X-Mail-Owner-ID.
	noAgentAuth := func(target string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer "+testInternalToken)
		return req
	}
	if recorder := perform(handler, httptest.NewRequest(http.MethodGet, "/internal/owner-plan/quota?owner_account_id=hum_test_owner", nil)); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated owner quota = %d, want 401", recorder.Code)
	}
	grantOnQuota := httptest.NewRequest(http.MethodGet, "/internal/owner-plan/quota?owner_account_id=hum_test_owner", nil)
	grantOnQuota.Header.Set("Authorization", "Bearer "+testGrantToken)
	if recorder := perform(handler, grantOnQuota); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("grant token on owner quota = %d, want 401", recorder.Code)
	}
	if app.ownerPlanQuotaCalls != 0 {
		t.Fatalf("unauthorized owner quota reached the application %d time(s)", app.ownerPlanQuotaCalls)
	}
	if recorder := perform(handler, noAgentAuth("/internal/owner-plan/quota?owner_account_id=hum_test_owner")); recorder.Code != http.StatusOK {
		t.Fatalf("internal-token owner quota without X-Mail-Owner-ID = %d %s", recorder.Code, recorder.Body.String())
	}
	if app.ownerPlanQuotaCalls != 1 || app.lastOwnerQuotaID != "hum_test_owner" {
		t.Fatalf("owner quota calls=%d id=%q", app.ownerPlanQuotaCalls, app.lastOwnerQuotaID)
	}
	withJunk := noAgentAuth("/internal/owner-plan/quota?owner_account_id=hum_test_owner")
	withJunk.Header.Set("X-Mail-Owner-ID", "not-an-agent")
	if recorder := perform(handler, withJunk); recorder.Code != http.StatusOK {
		t.Fatalf("owner quota with junk X-Mail-Owner-ID = %d %s", recorder.Code, recorder.Body.String())
	}
	// Grant token must not authorize agent-scoped routes (unchanged).
	grantAsInternal := httptest.NewRequest(http.MethodGet, "/internal/mailbox", nil)
	grantAsInternal.Header.Set("Authorization", "Bearer "+testGrantToken)
	grantAsInternal.Header.Set("X-Mail-Owner-ID", testAgentID)
	if recorder := perform(handler, grantAsInternal); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("grant token on /internal/mailbox = %d, want 401", recorder.Code)
	}
}

func TestOwnerPlanRequestValidation(t *testing.T) {
	app := &stubApp{}
	handler := newTestAPI(app, nil, nil).Handler()

	invalidBodies := []string{
		`{"owner_account_id":"hum_test_owner","subscription_id":"sub_1","mailbox_seats":12,"status":"active","starts_at":"2026-01-01T00:00:00Z","expires_at":"2026-02-01T00:00:00Z","idempotency_key":"key_1","unknown_field":true}`,
		`{"unknown":1}`,
		`not-json`,
		ownerPlanBody + ` trailing`,
	}
	for _, body := range invalidBodies {
		recorder := perform(handler, ownerPlanPostRequest(body))
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("body %q status = %d, want 400 (%s)", body, recorder.Code, recorder.Body.String())
			continue
		}
		if envelope := decodeErrorEnvelope(t, recorder); envelope.Error.Code != "INVALID_ARGUMENT" {
			t.Errorf("body %q code = %q", body, envelope.Error.Code)
		}
	}
	if app.upsertOwnerPlanCalls != 0 {
		t.Fatalf("invalid owner-plan JSON reached the application %d time(s)", app.upsertOwnerPlanCalls)
	}

	// Service validation/conflict/not-found errors map to the shared envelope.
	cases := []struct {
		name   string
		err    error
		status int
		code   service.Code
		field  string
	}{
		{
			name:   "invalid argument",
			err:    &service.Error{Code: service.CodeInvalidArgument, Message: "mailbox_seats must be between 0 and 100000", Field: "mailbox_seats"},
			status: http.StatusBadRequest,
			code:   service.CodeInvalidArgument,
			field:  "mailbox_seats",
		},
		{
			name:   "unknown owner",
			err:    &service.Error{Code: service.CodeNotFound, Message: "owner account not found"},
			status: http.StatusNotFound,
			code:   service.CodeNotFound,
		},
		{
			name:   "idempotency conflict",
			err:    &service.Error{Code: service.CodeAlreadyExists, Message: "owner plan conflicts with an existing entitlement for this idempotency key", Field: "idempotency_key"},
			status: http.StatusConflict,
			code:   service.CodeAlreadyExists,
			field:  "idempotency_key",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubApp{upsertOwnerPlanFn: func(context.Context, service.OwnerPlanRequest) (service.OwnerPlanResult, error) {
				return service.OwnerPlanResult{}, tc.err
			}}
			h := newTestAPI(stub, nil, nil).Handler()
			recorder := perform(h, ownerPlanPostRequest(ownerPlanBody))
			if recorder.Code != tc.status {
				t.Fatalf("status = %d, want %d (%s)", recorder.Code, tc.status, recorder.Body.String())
			}
			envelope := decodeErrorEnvelope(t, recorder)
			if envelope.Error.Code != string(tc.code) || envelope.Error.Field != tc.field {
				t.Fatalf("envelope = %#v, want code=%q field=%q", envelope.Error, tc.code, tc.field)
			}
		})
	}
}

func TestOwnerPlanResponseShapes(t *testing.T) {
	starts := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	expires := time.Date(2026, 2, 1, 0, 0, 0, 123456789, time.UTC)
	updated := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	app := &stubApp{
		upsertOwnerPlanFn: func(_ context.Context, req service.OwnerPlanRequest) (service.OwnerPlanResult, error) {
			return service.OwnerPlanResult{Entitlement: service.OwnerPlanEntitlementView{
				OwnerAccountID: req.OwnerAccountID,
				SubscriptionID: req.SubscriptionID,
				MailboxSeats:   *req.MailboxSeats,
				Status:         req.Status,
				StartsAt:       starts,
				ExpiresAt:      expires,
				IdempotencyKey: req.IdempotencyKey,
				UpdatedAt:      updated,
			}}, nil
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()
	recorder := perform(handler, ownerPlanPostRequest(ownerPlanBody))
	if recorder.Code != http.StatusOK {
		t.Fatalf("owner plan status = %d %s", recorder.Code, recorder.Body.String())
	}
	var postBody map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &postBody); err != nil {
		t.Fatalf("decode owner plan response: %v", err)
	}
	if len(postBody) != 1 || postBody["entitlement"] == nil {
		t.Fatalf("owner plan response = %#v, want top-level entitlement only", postBody)
	}
	entitlement := postBody["entitlement"].(map[string]any)
	wantEntitlementKeys := map[string]bool{
		"owner_account_id": true, "subscription_id": true, "mailbox_seats": true, "status": true,
		"starts_at": true, "expires_at": true, "idempotency_key": true, "updated_at": true,
	}
	if len(entitlement) != len(wantEntitlementKeys) {
		t.Fatalf("entitlement keys = %#v", entitlement)
	}
	for key := range wantEntitlementKeys {
		if _, ok := entitlement[key]; !ok {
			t.Fatalf("entitlement missing key %q: %#v", key, entitlement)
		}
	}
	if entitlement["owner_account_id"] != "hum_test_owner" || entitlement["subscription_id"] != "sub_1" ||
		entitlement["mailbox_seats"] != float64(12) || entitlement["status"] != "active" ||
		entitlement["starts_at"] != "2026-01-01T00:00:00Z" ||
		entitlement["expires_at"] != "2026-02-01T00:00:00.123456789Z" ||
		entitlement["idempotency_key"] != "key_1" ||
		entitlement["updated_at"] != "2026-01-02T03:04:05Z" {
		t.Fatalf("entitlement body = %#v", entitlement)
	}

	// Owner-plan quota response has exactly the PRD shape.
	quotaApp := &stubApp{
		ownerPlanQuotaFn: func(_ context.Context, rawOwnerAccountID string) (service.OwnerPlanQuota, error) {
			return service.OwnerPlanQuota{
				OwnerAccountID:    rawOwnerAccountID,
				PlanSeats:         12,
				PlanStatus:        service.OwnerPlanStatusActive,
				PlanExpiresAt:     expires,
				BaseQuantity:      3,
				PurchasedQuantity: 14,
				UsedQuantity:      20,
				ServiceCapacity:   17,
				AvailableQuantity: 0,
				OverQuota:         3,
			}, nil
		},
	}
	quotaHandler := newTestAPI(quotaApp, nil, nil).Handler()
	quotaReq := httptest.NewRequest(http.MethodGet, "/internal/owner-plan/quota?owner_account_id=hum_test_owner", nil)
	quotaReq.Header.Set("Authorization", "Bearer "+testInternalToken)
	quotaRecorder := perform(quotaHandler, quotaReq)
	if quotaRecorder.Code != http.StatusOK {
		t.Fatalf("owner quota status = %d %s", quotaRecorder.Code, quotaRecorder.Body.String())
	}
	var ownerQuota map[string]any
	if err := json.Unmarshal(quotaRecorder.Body.Bytes(), &ownerQuota); err != nil {
		t.Fatalf("decode owner quota response: %v", err)
	}
	if len(ownerQuota) != 3 {
		t.Fatalf("owner quota top-level keys = %#v", ownerQuota)
	}
	if ownerQuota["owner_account_id"] != "hum_test_owner" {
		t.Fatalf("owner quota owner_account_id = %#v", ownerQuota["owner_account_id"])
	}
	plan := ownerQuota["plan"].(map[string]any)
	if len(plan) != 3 || plan["seats"] != float64(12) || plan["status"] != "active" ||
		plan["expires_at"] != "2026-02-01T00:00:00.123456789Z" {
		t.Fatalf("owner quota plan = %#v", plan)
	}
	quota := ownerQuota["quota"].(map[string]any)
	wantQuotaKeys := map[string]float64{
		"base_quantity": 3, "purchased_quantity": 14, "used_quantity": 20,
		"service_capacity": 17, "available_quantity": 0, "over_quota": 3,
	}
	if len(quota) != len(wantQuotaKeys) {
		t.Fatalf("owner quota fields = %#v", quota)
	}
	for key, want := range wantQuotaKeys {
		if quota[key] != want {
			t.Fatalf("owner quota %s = %#v, want %v", key, quota[key], want)
		}
	}

	// No plan still returns the same shape with empty expires_at.
	noPlanApp := &stubApp{
		ownerPlanQuotaFn: func(_ context.Context, rawOwnerAccountID string) (service.OwnerPlanQuota, error) {
			return service.OwnerPlanQuota{OwnerAccountID: rawOwnerAccountID, PlanStatus: "none"}, nil
		},
	}
	noPlanHandler := newTestAPI(noPlanApp, nil, nil).Handler()
	noPlanRecorder := perform(noPlanHandler, quotaReq.Clone(context.Background()))
	if noPlanRecorder.Code != http.StatusOK {
		t.Fatalf("no-plan owner quota status = %d %s", noPlanRecorder.Code, noPlanRecorder.Body.String())
	}
	noPlanBody := map[string]any{}
	if err := json.Unmarshal(noPlanRecorder.Body.Bytes(), &noPlanBody); err != nil {
		t.Fatalf("decode no-plan owner quota: %v", err)
	}
	noPlan := noPlanBody["plan"].(map[string]any)
	if len(noPlan) != 3 || noPlan["seats"] != float64(0) || noPlan["status"] != "none" || noPlan["expires_at"] != "" {
		t.Fatalf("no-plan plan shape = %#v", noPlan)
	}

	// Agent-scoped quota JSON adds owner_plan_quantity/owner_plan_allocated
	// while keeping all existing fields.
	agentQuotaApp := &stubApp{
		getQuotaFn: func(context.Context, string) (service.Quota, error) {
			return service.Quota{
				BaseQuantity: 1, PurchasedQuantity: 3, UsedQuantity: 4, AvailableQuantity: 0,
				ClaimCapacity: 4, ServiceCapacity: 4, OverQuota: 0,
				OwnerPlanQuantity: 12, OwnerPlanAllocated: 1,
			}, nil
		},
	}
	agentQuotaHandler := newTestAPI(agentQuotaApp, nil, nil).Handler()
	agentRecorder := perform(agentQuotaHandler, authedRequest(http.MethodGet, "/internal/quota", nil))
	if agentRecorder.Code != http.StatusOK {
		t.Fatalf("agent quota status = %d %s", agentRecorder.Code, agentRecorder.Body.String())
	}
	var agentBody map[string]any
	if err := json.Unmarshal(agentRecorder.Body.Bytes(), &agentBody); err != nil {
		t.Fatalf("decode agent quota: %v", err)
	}
	agentQuota := agentBody["quota"].(map[string]any)
	if agentQuota["owner_plan_quantity"] != float64(12) || agentQuota["owner_plan_allocated"] != float64(1) {
		t.Fatalf("agent quota owner plan fields = %#v", agentQuota)
	}
	for _, key := range []string{"base_quantity", "purchased_quantity", "used_quantity", "available_quantity", "claim_capacity", "service_capacity", "over_quota", "grants"} {
		if _, ok := agentQuota[key]; !ok {
			t.Fatalf("agent quota missing existing field %q: %#v", key, agentQuota)
		}
	}
}
