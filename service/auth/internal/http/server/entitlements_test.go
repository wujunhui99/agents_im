package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

const testInternalToken = "test-internal-token"

// --- fakeStore entitlement/suspension methods (migration 055) ---

func cloneAgentEntitlement(ent *store.AgentOwnerEntitlement) *store.AgentOwnerEntitlement {
	if ent == nil {
		return nil
	}
	copy := *ent
	return &copy
}

func (f *fakeStore) EffectiveAgentLimit(_ context.Context, ownerAccountID string, freeQuota int, now time.Time) (int, error) {
	f.mu.Lock()
	f.effectiveAgentLimitCalls++
	f.mu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	return store.EffectiveAgentQuota(freeQuota, f.entitlements[ownerAccountID], now), nil
}

func (f *fakeStore) resolveAccountLocked(ref string) string {
	if _, ok := f.accounts[ref]; ok {
		return ref
	}
	for id, account := range f.accounts {
		if account.PublicID == ref {
			return id
		}
	}
	return ""
}

func (f *fakeStore) IsAgentSuspended(_ context.Context, agentAccountID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	accountID := f.resolveAccountLocked(agentAccountID)
	if accountID == "" {
		return false, nil
	}
	if f.agentOwners[accountID] == "" {
		return false, nil
	}
	suspendedAt := f.agentSuspended[accountID]
	return suspendedAt != nil && !suspendedAt.IsZero(), nil
}

func (f *fakeStore) IsOwnedAgent(_ context.Context, agentAccountID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for agentID, ownerID := range f.agentOwners {
		if ownerID == "" {
			continue
		}
		if agentID == agentAccountID {
			return true, nil
		}
		if account, ok := f.accounts[agentID]; ok && account.PublicID == agentAccountID {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) ownedAgentsOrderedLocked(ownerAccountID string) []string {
	ids := make([]string, 0)
	for agentID, ownerID := range f.agentOwners {
		if ownerID != ownerAccountID {
			continue
		}
		if account, ok := f.accounts[agentID]; ok && account.AccountTypeDB == 2 {
			ids = append(ids, agentID)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		createdI, createdJ := f.agentCreated[ids[i]], f.agentCreated[ids[j]]
		if !createdI.Equal(createdJ) {
			return createdI.Before(createdJ)
		}
		return ids[i] < ids[j]
	})
	return ids
}

func (f *fakeStore) UpsertAgentOwnerEntitlementAndReconcile(_ context.Context, input store.AgentEntitlementInput, freeQuota int, now time.Time) (*store.AgentEntitlementResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ownerAccountID := ""
	for id, account := range f.accounts {
		if account.PublicID == input.OwnerPublicID && account.AccountTypeDB != 2 {
			ownerAccountID = id
			break
		}
	}
	if ownerAccountID == "" {
		return nil, store.ErrOwnerNotFound
	}
	for id, ent := range f.entitlements {
		if id != ownerAccountID && ent != nil && ent.IdempotencyKey == input.IdempotencyKey {
			return nil, store.ErrIdempotencyConflict
		}
	}
	existing := f.entitlements[ownerAccountID]
	var ent *store.AgentOwnerEntitlement
	if existing != nil && existing.IdempotencyKey == input.IdempotencyKey {
		ent = cloneAgentEntitlement(existing)
	} else {
		ent = &store.AgentOwnerEntitlement{
			OwnerAccountID: ownerAccountID,
			SubscriptionID: input.SubscriptionID,
			AgentSeats:     input.AgentSeats,
			Status:         input.Status,
			StartsAt:       input.StartsAt.UTC(),
			ExpiresAt:      input.ExpiresAt.UTC(),
			IdempotencyKey: input.IdempotencyKey,
			UpdatedAt:      now.UTC(),
		}
		f.entitlements[ownerAccountID] = cloneAgentEntitlement(ent)
	}
	limit := store.EffectiveAgentQuota(freeQuota, ent, now)
	suspendedAgents := make([]string, 0)
	for index, agentID := range f.ownedAgentsOrderedLocked(ownerAccountID) {
		if index < limit {
			delete(f.agentSuspended, agentID)
			continue
		}
		if _, already := f.agentSuspended[agentID]; !already {
			at := now.UTC()
			f.agentSuspended[agentID] = &at
		}
		suspendedAgents = append(suspendedAgents, f.accounts[agentID].PublicID)
	}
	return &store.AgentEntitlementResult{
		OwnerAccountID:      ownerAccountID,
		OwnerPublicID:       input.OwnerPublicID,
		Entitlement:         cloneAgentEntitlement(ent),
		EffectiveAgentLimit: limit,
		SuspendedAgents:     suspendedAgents,
	}, nil
}

func (f *fakeStore) FindAgentOwnerEntitlement(_ context.Context, ownerPublicID string, freeQuota int, now time.Time) (*store.AgentEntitlementResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ownerAccountID := ""
	for id, account := range f.accounts {
		if account.PublicID == ownerPublicID && account.AccountTypeDB != 2 {
			ownerAccountID = id
			break
		}
	}
	if ownerAccountID == "" {
		return nil, store.ErrOwnerNotFound
	}
	ent := cloneAgentEntitlement(f.entitlements[ownerAccountID])
	limit := store.EffectiveAgentQuota(freeQuota, ent, now)
	suspendedAgents := make([]string, 0)
	for _, agentID := range f.ownedAgentsOrderedLocked(ownerAccountID) {
		if at := f.agentSuspended[agentID]; at != nil && !at.IsZero() {
			suspendedAgents = append(suspendedAgents, f.accounts[agentID].PublicID)
		}
	}
	return &store.AgentEntitlementResult{
		OwnerAccountID:      ownerAccountID,
		OwnerPublicID:       ownerPublicID,
		Entitlement:         ent,
		EffectiveAgentLimit: limit,
		SuspendedAgents:     suspendedAgents,
	}, nil
}

// --- test helpers ---

func (e *testEnv) internalRequest(t *testing.T, method, target, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.server.Handler(nil).ServeHTTP(rec, req)
	return rec
}

func entitlementJSON(owner string, seats int, status, startsAt, expiresAt, key string) string {
	payload, _ := json.Marshal(map[string]any{
		"owner_account_id": owner,
		"subscription_id":  "sub_test_1",
		"agent_seats":      seats,
		"status":           status,
		"starts_at":        startsAt,
		"expires_at":       expiresAt,
		"idempotency_key":  key,
	})
	return string(payload)
}

func decodeEntitlementResponse(t *testing.T, rec *httptest.ResponseRecorder) agentEntitlementResponse {
	t.Helper()
	var response agentEntitlementResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode entitlement response %q: %v", rec.Body.String(), err)
	}
	return response
}

// seedOwnedAgents creates count owned agents for ownerAccountID with increasing
// created_at; ids are the internal ids a1..; returns their internal ids.
func (e *testEnv) seedOwnedAgents(ownerAccountID string, count int, base time.Time) []string {
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	ids := make([]string, 0, count)
	for i := 1; i <= count; i++ {
		id := "a" + string(rune('0'+i))
		if i >= 10 {
			id = "a" + string(rune('0'+i/10)) + string(rune('0'+i%10))
		}
		e.store.accounts[id] = &store.Account{
			AccountID: id, PublicID: "agt_" + strings.Repeat("A", 18) + id, AccountTypeDB: 2,
		}
		e.store.agentOwners[id] = ownerAccountID
		e.store.agentCreated[id] = base.Add(time.Duration(i) * time.Minute)
		ids = append(ids, id)
	}
	return ids
}

// --- endpoint tests ---

func TestInternalEntitlementEndpointRequiresBearerAndConfig(t *testing.T) {
	env := newTestEnv(t)
	body := entitlementJSON("hum_AAAAAAAAAAAAAAAAAAAAAA", 12, "active", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z", "key-auth")
	for _, token := range []string{"", "wrong-token"} {
		rec := env.internalRequest(t, http.MethodPost, "/internal/entitlements/agents", body, token)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("token %q status = %d body=%s, want 401", token, rec.Code, rec.Body.String())
		}
	}
	rec := env.internalRequest(t, http.MethodGet, "/internal/entitlements/agents?owner_account_id=hum_AAAAAAAAAAAAAAAAAAAAAA", "", "wrong")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET wrong token status = %d, want 401", rec.Code)
	}
	// Missing IDENTITY_INTERNAL_TOKEN fails visibly instead of accepting or faking.
	env.server.cfg.IdentityInternalToken = ""
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		target := "/internal/entitlements/agents?owner_account_id=hum_AAAAAAAAAAAAAAAAAAAAAA"
		if method == http.MethodPost {
			target = "/internal/entitlements/agents"
		}
		rec = env.internalRequest(t, method, target, body, testInternalToken)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s unconfigured status = %d body=%s, want 503", method, rec.Code, rec.Body.String())
		}
	}
}

func TestInternalEntitlementEndpointValidation(t *testing.T) {
	owner := "hum_AAAAAAAAAAAAAAAAAAAAAA"
	cases := []struct {
		name string
		body string
		want int
	}{
		{name: "unknown field", body: `{"owner_account_id":"` + owner + `","subscription_id":"s","agent_seats":12,"status":"active","starts_at":"2026-12-01T00:00:00Z","expires_at":"2027-01-01T00:00:00Z","idempotency_key":"k","extra":1}`, want: http.StatusBadRequest},
		{name: "missing owner", body: `{"subscription_id":"s","agent_seats":12,"status":"active","starts_at":"2026-12-01T00:00:00Z","expires_at":"2027-01-01T00:00:00Z","idempotency_key":"k"}`, want: http.StatusBadRequest},
		{name: "non-hum owner", body: entitlementJSON("agt_AAAAAAAAAAAAAAAAAAAAAA", 12, "active", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z", "k"), want: http.StatusBadRequest},
		{name: "unknown owner", body: entitlementJSON("hum_ZZZZZZZZZZZZZZZZZZZZZZ", 12, "active", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z", "k"), want: http.StatusNotFound},
		{name: "negative seats", body: entitlementJSON(owner, -1, "active", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z", "k"), want: http.StatusBadRequest},
		{name: "seats above max", body: entitlementJSON(owner, 10001, "active", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z", "k"), want: http.StatusBadRequest},
		{name: "missing seats", body: `{"owner_account_id":"` + owner + `","subscription_id":"s","status":"active","starts_at":"2026-12-01T00:00:00Z","expires_at":"2027-01-01T00:00:00Z","idempotency_key":"k"}`, want: http.StatusBadRequest},
		{name: "bad status", body: entitlementJSON(owner, 12, "paused", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z", "k"), want: http.StatusBadRequest},
		{name: "bad starts_at", body: entitlementJSON(owner, 12, "active", "yesterday", "2027-01-01T00:00:00Z", "k"), want: http.StatusBadRequest},
		{name: "expires before starts", body: entitlementJSON(owner, 12, "active", "2027-01-01T00:00:00Z", "2026-12-01T00:00:00Z", "k"), want: http.StatusBadRequest},
		{name: "missing idempotency", body: entitlementJSON(owner, 12, "active", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z", ""), want: http.StatusBadRequest},
		{name: "trailing object", body: entitlementJSON(owner, 12, "active", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z", "k") + `{}`, want: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t)
			rec := env.internalRequest(t, http.MethodPost, "/internal/entitlements/agents", tc.body, testInternalToken)
			if rec.Code != tc.want {
				t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), tc.want)
			}
			if len(env.store.entitlements) != 0 {
				t.Fatalf("rejected request persisted entitlement: %+v", env.store.entitlements)
			}
		})
	}
}

func TestInternalEntitlementEndpointReconcileOrderIdempotencyAndUpgrade(t *testing.T) {
	env := newTestEnv(t)
	fixedNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	env.server.now = func() time.Time { return fixedNow }
	env.addHumanSession(t, "9300", "hum_DDDDDDDDDDDDDDDDDDDDDD", "owner@example.test")
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ids := env.seedOwnedAgents("9300", 6, base)
	// Tie two created_at values; agent_account_id breaks the tie.
	env.store.agentCreated[ids[1]] = base.Add(time.Minute)
	env.store.agentCreated[ids[2]] = base.Add(time.Minute)
	starts := fixedNow.Add(-time.Hour).Format(time.RFC3339)
	expires := fixedNow.Add(24 * time.Hour).Format(time.RFC3339)

	// Free 3 + 1 paid seat = 4: index 4 and 5 are suspended, in ownership order.
	rec := env.internalRequest(t, http.MethodPost, "/internal/entitlements/agents",
		entitlementJSON("hum_DDDDDDDDDDDDDDDDDDDDDD", 1, "active", starts, expires, "key-1"), testInternalToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("first sync = %d body=%s", rec.Code, rec.Body.String())
	}
	response := decodeEntitlementResponse(t, rec)
	if response.EffectiveAgentLimit != 4 || response.Entitlement == nil || response.Entitlement.AgentSeats != 1 {
		t.Fatalf("first sync response = %+v", response)
	}
	if len(response.SuspendedAgents) != 2 || response.SuspendedAgents[0] != env.store.accounts[ids[4]].PublicID || response.SuspendedAgents[1] != env.store.accounts[ids[5]].PublicID {
		t.Fatalf("suspended agents = %v, want [%s %s]", response.SuspendedAgents, env.store.accounts[ids[4]].PublicID, env.store.accounts[ids[5]].PublicID)
	}
	if env.store.agentSuspended[ids[3]] != nil || env.store.agentSuspended[ids[4]] == nil {
		t.Fatalf("suspension boundaries wrong: %+v", env.store.agentSuspended)
	}
	firstSuspendedAt := *env.store.agentSuspended[ids[5]]

	// New subscription (new key) with 2 paid seats = 5: index 4 is unsuspended,
	// index 5 stays suspended with its original timestamp.
	laterNow := fixedNow.Add(time.Hour)
	env.server.now = func() time.Time { return laterNow }
	rec = env.internalRequest(t, http.MethodPost, "/internal/entitlements/agents",
		entitlementJSON("hum_DDDDDDDDDDDDDDDDDDDDDD", 2, "active", starts, expires, "key-2"), testInternalToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("upgrade sync = %d body=%s", rec.Code, rec.Body.String())
	}
	response = decodeEntitlementResponse(t, rec)
	if response.EffectiveAgentLimit != 5 || response.Entitlement == nil || response.Entitlement.AgentSeats != 2 || response.Entitlement.SubscriptionID != "sub_test_1" {
		t.Fatalf("upgrade response = %+v", response)
	}
	if len(response.SuspendedAgents) != 1 || response.SuspendedAgents[0] != env.store.accounts[ids[5]].PublicID {
		t.Fatalf("upgrade suspended = %v, want only %s", response.SuspendedAgents, env.store.accounts[ids[5]].PublicID)
	}
	if env.store.agentSuspended[ids[4]] != nil {
		t.Fatal("upgrade did not unsuspend the earliest over-quota agent")
	}
	if !env.store.agentSuspended[ids[5]].Equal(firstSuspendedAt) {
		t.Fatalf("existing suspended_at changed: %v -> %v", firstSuspendedAt, *env.store.agentSuspended[ids[5]])
	}

	// Same key replay with a different body returns the current persisted state.
	rec = env.internalRequest(t, http.MethodPost, "/internal/entitlements/agents",
		entitlementJSON("hum_DDDDDDDDDDDDDDDDDDDDDD", 9, "revoked", starts, expires, "key-2"), testInternalToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("replay = %d body=%s", rec.Code, rec.Body.String())
	}
	replay := decodeEntitlementResponse(t, rec)
	if replay.EffectiveAgentLimit != 5 || replay.Entitlement.AgentSeats != 2 || replay.Entitlement.Status != "active" || replay.Entitlement.IdempotencyKey != "key-2" {
		t.Fatalf("replay did not return current state: %+v", replay)
	}

	// Revoked status (new key) contributes zero paid seats: only the first 3 stay active.
	rec = env.internalRequest(t, http.MethodPost, "/internal/entitlements/agents",
		entitlementJSON("hum_DDDDDDDDDDDDDDDDDDDDDD", 2, "revoked", starts, expires, "key-3"), testInternalToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke = %d body=%s", rec.Code, rec.Body.String())
	}
	response = decodeEntitlementResponse(t, rec)
	if response.EffectiveAgentLimit != 3 || len(response.SuspendedAgents) != 3 {
		t.Fatalf("revoked response = %+v", response)
	}
	if response.SuspendedAgents[0] != env.store.accounts[ids[3]].PublicID || response.SuspendedAgents[2] != env.store.accounts[ids[5]].PublicID {
		t.Fatalf("revoked suspended order = %v", response.SuspendedAgents)
	}
	if !env.store.agentSuspended[ids[5]].Equal(firstSuspendedAt) {
		t.Fatalf("preserved suspended_at changed after revoke: %v -> %v", firstSuspendedAt, *env.store.agentSuspended[ids[5]])
	}

	// GET is read-only verification and returns the same current state.
	rec = env.internalRequest(t, http.MethodGet, "/internal/entitlements/agents?owner_account_id=hum_DDDDDDDDDDDDDDDDDDDDDD", "", testInternalToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d body=%s", rec.Code, rec.Body.String())
	}
	got := decodeEntitlementResponse(t, rec)
	if got.EffectiveAgentLimit != 3 || got.Entitlement == nil || got.Entitlement.Status != "revoked" || len(got.SuspendedAgents) != 3 {
		t.Fatalf("GET response = %+v", got)
	}

	// Expired window contributes zero paid seats even when status=active.
	rec = env.internalRequest(t, http.MethodPost, "/internal/entitlements/agents",
		entitlementJSON("hum_DDDDDDDDDDDDDDDDDDDDDD", 50, "active", fixedNow.Add(-48*time.Hour).Format(time.RFC3339), fixedNow.Add(-24*time.Hour).Format(time.RFC3339), "key-4"), testInternalToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("expired sync = %d body=%s", rec.Code, rec.Body.String())
	}
	expired := decodeEntitlementResponse(t, rec)
	if expired.EffectiveAgentLimit != 3 || len(expired.SuspendedAgents) != 3 {
		t.Fatalf("expired entitlement response = %+v", expired)
	}
	if expired.Entitlement == nil || expired.Entitlement.Status != "active" || expired.Entitlement.AgentSeats != 50 {
		t.Fatalf("expired entitlement snapshot = %+v", expired.Entitlement)
	}
}

func TestInternalEntitlementEndpointIdempotencyConflictAcrossOwners(t *testing.T) {
	env := newTestEnv(t)
	env.addHumanSession(t, "9300", "hum_DDDDDDDDDDDDDDDDDDDDDD", "owner@example.test")
	env.store.mu.Lock()
	env.store.accounts["9301"] = &store.Account{AccountID: "9301", PublicID: "hum_EEEEEEEEEEEEEEEEEEEEEE", AccountTypeDB: 1, Email: "other@example.test"}
	env.store.mu.Unlock()
	starts := "2026-12-01T00:00:00Z"
	expires := "2027-01-01T00:00:00Z"
	rec := env.internalRequest(t, http.MethodPost, "/internal/entitlements/agents",
		entitlementJSON("hum_DDDDDDDDDDDDDDDDDDDDDD", 12, "active", starts, expires, "shared-key"), testInternalToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("first owner sync = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.internalRequest(t, http.MethodPost, "/internal/entitlements/agents",
		entitlementJSON("hum_EEEEEEEEEEEEEEEEEEEEEE", 12, "active", starts, expires, "shared-key"), testInternalToken)
	if rec.Code != http.StatusConflict {
		t.Fatalf("reused key across owners = %d body=%s, want 409", rec.Code, rec.Body.String())
	}
	rec = env.internalRequest(t, http.MethodGet, "/internal/entitlements/agents?owner_account_id=hum_EEEEEEEEEEEEEEEEEEEEEE", "", testInternalToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET owner without entitlement = %d body=%s", rec.Code, rec.Body.String())
	}
	got := decodeEntitlementResponse(t, rec)
	if got.Entitlement != nil || got.EffectiveAgentLimit != 3 || len(got.SuspendedAgents) != 0 {
		t.Fatalf("owner without entitlement = %+v", got)
	}
}

func TestAuthorizeUsesEffectiveQuotaAndRejectsSuspendedAgent(t *testing.T) {
	env := newTestEnv(t)
	fixedNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	env.server.now = func() time.Time { return fixedNow }
	env.addHumanSession(t, "9300", "hum_DDDDDDDDDDDDDDDDDDDDDD", "owner@example.test")
	clients := []string{"mcp_client_one", "mcp_client_two", "mcp_client_three", "mcp_client_four", "mcp_client_five"}
	for _, id := range clients {
		env.addPublicClient(t, id)
	}
	// Free 3 + 1 paid seat allows a fourth owned Agent.
	env.store.entitlements["9300"] = &store.AgentOwnerEntitlement{
		OwnerAccountID: "9300", SubscriptionID: "sub_1", AgentSeats: 1, Status: "active",
		StartsAt: fixedNow.Add(-time.Hour), ExpiresAt: fixedNow.Add(24 * time.Hour), IdempotencyKey: "k1", UpdatedAt: fixedNow,
	}
	for i := 0; i < 4; i++ {
		rec := authorizePublicClient(t, env, clients[i], agentChoiceCreate)
		if rec.Code != http.StatusFound {
			t.Fatalf("client %s authorize = %d body=%s", clients[i], rec.Code, rec.Body.String())
		}
		env.store.agentCreated[env.store.boundAgentFor("9300", clients[i])] = fixedNow.Add(time.Duration(i) * time.Minute)
	}
	if got := len(env.agentsOwnedBy("9300")); got != 4 {
		t.Fatalf("owned agents with 1 paid seat = %d, want 4", got)
	}
	// Page displays the effective quota (4).
	query := authorizeQuery(testChallenge(t))
	query.Set("client_id", clients[4])
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "AGENT_QUOTA_EXCEEDED") || !strings.Contains(page.Body.String(), "4/4") {
		t.Fatalf("effective quota page = %d body=%s", page.Code, page.Body.String())
	}
	rec := authorizePublicClient(t, env, clients[4], agentChoiceCreate)
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "AGENT_QUOTA_EXCEEDED") {
		t.Fatalf("fifth agent should be blocked: %d location=%s", rec.Code, rec.Header().Get("Location"))
	}

	// Revoke the paid seats: reconciliation suspends the newest owned Agent.
	starts := fixedNow.Add(-time.Hour).Format(time.RFC3339)
	expires := fixedNow.Add(24 * time.Hour).Format(time.RFC3339)
	rec = env.internalRequest(t, http.MethodPost, "/internal/entitlements/agents",
		entitlementJSON("hum_DDDDDDDDDDDDDDDDDDDDDD", 0, "active", starts, expires, "k2"), testInternalToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("reconcile sync = %d body=%s", rec.Code, rec.Body.String())
	}
	latestAgentID := env.store.boundAgentFor("9300", clients[3])
	env.store.mu.Lock()
	suspendedAt := env.store.agentSuspended[latestAgentID]
	env.store.mu.Unlock()
	if suspendedAt == nil {
		t.Fatal("newest agent was not suspended after seats dropped to 0")
	}

	// GET authorize page shows a clear AGENT_SUSPENDED error.
	query = authorizeQuery(testChallenge(t))
	query.Set("client_id", clients[3])
	page = env.authorizeGET(t, query)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "AGENT_SUSPENDED") {
		t.Fatalf("suspended authorize page = %d body=%s", page.Code, page.Body.String())
	}
	// POST approve rejects with access_denied + error_description AGENT_SUSPENDED.
	beforeCodes := len(env.store.codes)
	newestAgentPublicID := env.store.accounts[latestAgentID].PublicID
	rec = authorizePublicClient(t, env, clients[3], newestAgentPublicID)
	if rec.Code != http.StatusFound {
		t.Fatalf("suspended authorize status = %d body=%s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	if got := location.Query().Get("error"); got != "access_denied" {
		t.Fatalf("error = %q, want access_denied", got)
	}
	if got := location.Query().Get("error_description"); got != "AGENT_SUSPENDED" {
		t.Fatalf("error_description = %q, want AGENT_SUSPENDED", got)
	}
	if len(env.store.codes) != beforeCodes {
		t.Fatal("suspended authorization issued an authorization code")
	}
}

func TestTokenEndpointRejectsSuspendedOwnedAgent(t *testing.T) {
	env := newTestEnv(t)
	env.store.mu.Lock()
	env.store.agentOwners[testAccountID] = env.humanAccountID
	at := time.Now().UTC()
	env.store.agentSuspended[testAccountID] = &at
	env.store.mu.Unlock()
	rec := env.tokenRequest(t, env.clientCredentialsForm(), true)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("suspended client_credentials = %d body=%s, want 403", rec.Code, rec.Body.String())
	}
	body := decodeJSONResponse(t, rec)
	if body["error"] != "access_denied" || body["error_description"] != "AGENT_SUSPENDED" {
		t.Fatalf("suspended token error = %+v", body)
	}
}
