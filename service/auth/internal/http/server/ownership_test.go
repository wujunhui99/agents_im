package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

// authorizePublicClient submits consent for a DCR/CIMD client with an explicit
// Agent choice (agentChoiceCreate or an owned Agent public id). An empty choice
// models a request that omits the selector entirely.
func authorizePublicClient(t *testing.T, env *testEnv, clientID, agentChoice string) *httptest.ResponseRecorder {
	t.Helper()
	query := authorizeQuery(testChallenge(t))
	query.Set("client_id", clientID)
	form := url.Values{"consent": {"approve"}}
	if agentChoice != "" {
		form.Set("agent_id", agentChoice)
	}
	return env.authorizePOST(t, query, form)
}

func TestAuthorizeRequiresExplicitChoiceAndCreatesWithinQuota(t *testing.T) {
	env := newTestEnv(t)
	env.addHumanSession(t, "9300", "hum_DDDDDDDDDDDDDDDDDDDDDD", "owner@example.test")
	clients := []string{"mcp_client_one", "mcp_client_two", "mcp_client_three", "mcp_client_four"}
	names := []string{"Alpha Client", "Beta Client", "Gamma Client", "Delta Client"}
	for i, id := range clients {
		env.addPublicClient(t, id)
		env.store.clients[id].ClientName = names[i]
	}

	// The page lists the explicit create option and quota, never an implicit
	// auto-create promise.
	query := authorizeQuery(testChallenge(t))
	query.Set("client_id", clients[0])
	page := env.authorizeGET(t, query)
	body := page.Body.String()
	if page.Code != http.StatusOK || !strings.Contains(body, "创建一个新 Agent") || !strings.Contains(body, "0/3") || !strings.Contains(body, `value="__new__"`) || strings.Contains(body, "自动创建") {
		t.Fatalf("explicit create page = %d body=%s", page.Code, body)
	}

	// Omitting the selector is a visible 400 and creates nothing.
	rec := authorizePublicClient(t, env, clients[0], "")
	if rec.Code != http.StatusBadRequest || len(env.agentsOwnedBy("9300")) != 0 || len(env.store.codes) != 0 {
		t.Fatalf("missing agent choice = %d agents=%d codes=%d body=%s", rec.Code, len(env.agentsOwnedBy("9300")), len(env.store.codes), rec.Body.String())
	}

	// Explicit create persists a new owned Agent and authorizes it.
	rec = authorizePublicClient(t, env, clients[0], agentChoiceCreate)
	code := authorizeCodeFromRedirect(t, rec)
	agents := env.agentsOwnedBy("9300")
	if len(agents) != 1 {
		t.Fatalf("owned agents after explicit create = %d, want 1", len(agents))
	}
	agent1 := agents[0]
	if agent1.Email != "" || agent1.EmailVerified {
		t.Fatalf("owner-provisioned agent email = %q verified=%v, want blank/unverified", agent1.Email, agent1.EmailVerified)
	}
	if !strings.HasPrefix(agent1.PublicID, "agt_") {
		t.Fatalf("agent public id = %q", agent1.PublicID)
	}
	if agent1.DisplayName != "Alpha Client" {
		t.Fatalf("agent display name = %q, want client name", agent1.DisplayName)
	}
	if got := env.store.boundAgentFor("9300", clients[0]); got != agent1.AccountID {
		t.Fatalf("client binding = %q, want %q", got, agent1.AccountID)
	}
	if got := env.store.clients[clients[0]].AccountID; got != "" {
		t.Fatalf("DCR client wrote global oauth_clients.account_id=%q", got)
	}
	stored := env.store.codes[hashOpaqueToken(code)]
	if stored == nil || stored.AccountID != agent1.AccountID || stored.ActAccountID != "9300" {
		t.Fatalf("stored code = %+v", stored)
	}

	// Two more explicit creates fill the free quota.
	for i := 1; i < 3; i++ {
		rec = authorizePublicClient(t, env, clients[i], agentChoiceCreate)
		authorizeCodeFromRedirect(t, rec)
		if got := len(env.agentsOwnedBy("9300")); got != i+1 {
			t.Fatalf("owned agents after create %d = %d, want %d", i+1, got, i+1)
		}
	}
	for _, id := range clients[:3] {
		if got := env.store.clients[id].AccountID; got != "" {
			t.Fatalf("DCR client %s wrote global oauth_clients.account_id=%q", id, got)
		}
	}

	// The fourth page shows the stable quota error and disables create.
	query = authorizeQuery(testChallenge(t))
	query.Set("client_id", clients[3])
	page = env.authorizeGET(t, query)
	body = page.Body.String()
	if page.Code != http.StatusOK || !strings.Contains(body, "AGENT_QUOTA_EXCEEDED") || !strings.Contains(body, "3/3") || !strings.Contains(body, `value="__new__" disabled`) {
		t.Fatalf("quota page = %d body=%s", page.Code, body)
	}
	rec = authorizePublicClient(t, env, clients[3], agentChoiceCreate)
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse quota redirect: %v", err)
	}
	if location.Query().Get("error") != "access_denied" || location.Query().Get("error_description") != "AGENT_QUOTA_EXCEEDED" {
		t.Fatalf("quota redirect = %s", location)
	}
	if got := len(env.agentsOwnedBy("9300")); got != 3 {
		t.Fatalf("quota rejection created an agent: count=%d", got)
	}
	if env.store.clients[clients[3]].AccountID != "" || env.store.boundAgentFor("9300", clients[3]) != "" {
		t.Fatalf("quota rejection bound client 4: global=%q per-owner=%q", env.store.clients[clients[3]].AccountID, env.store.boundAgentFor("9300", clients[3]))
	}

	// Selecting an existing owned Agent still works at quota and moves the
	// Agent's single active client binding to the new client.
	rec = authorizePublicClient(t, env, clients[3], agent1.PublicID)
	code = authorizeCodeFromRedirect(t, rec)
	if got := len(env.agentsOwnedBy("9300")); got != 3 {
		t.Fatalf("selecting existing Agent created a new one: count=%d", got)
	}
	if got := env.store.boundAgentFor("9300", clients[0]); got != "" {
		t.Fatalf("old client binding = %q, want cleared after transfer", got)
	}
	if got := env.store.boundAgentFor("9300", clients[3]); got != agent1.AccountID {
		t.Fatalf("new client binding = %q, want %q", got, agent1.AccountID)
	}
	if stored := env.store.codes[hashOpaqueToken(code)]; stored == nil || stored.AccountID != agent1.AccountID {
		t.Fatalf("selected existing Agent code = %+v", stored)
	}
}

func TestAuthorizeSelectsOnlyCurrentOwnersAgents(t *testing.T) {
	env := newTestEnv(t)
	const sharedClient = "mcp_shared_client"
	env.addPublicClient(t, sharedClient)
	env.addHumanSession(t, "9400", "hum_EEEEEEEEEEEEEEEEEEEEEE", "first@example.test")

	rec := authorizePublicClient(t, env, sharedClient, agentChoiceCreate)
	authorizeCodeFromRedirect(t, rec)
	firstAgent := env.agentsOwnedBy("9400")[0]

	env.addHumanSession(t, "9401", "hum_FFFFFFFFFFFFFFFFFFFFFF", "second@example.test")
	query := authorizeQuery(testChallenge(t))
	query.Set("client_id", sharedClient)
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK || strings.Contains(page.Body.String(), firstAgent.PublicID) {
		t.Fatalf("second human page leaked first human's Agent: %d body=%s", page.Code, page.Body.String())
	}

	// Posting another human's Agent public id fails closed and creates no rows.
	rec = authorizePublicClient(t, env, sharedClient, firstAgent.PublicID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("foreign Agent selection = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := len(env.agentsOwnedBy("9401")); got != 0 {
		t.Fatalf("foreign selection created %d agents", got)
	}
	if got := env.store.boundAgentFor("9401", sharedClient); got != "" {
		t.Fatalf("foreign selection bound client to %q", got)
	}
	if got := env.store.boundAgentFor("9400", sharedClient); got != firstAgent.AccountID {
		t.Fatalf("foreign selection changed owner's binding to %q", got)
	}

	// Each human selects/creates their own Agent under the same shared client.
	rec = authorizePublicClient(t, env, sharedClient, agentChoiceCreate)
	authorizeCodeFromRedirect(t, rec)
	secondAgent := env.agentsOwnedBy("9401")[0]
	if secondAgent.AccountID == firstAgent.AccountID {
		t.Fatalf("second human reused first human's Agent %q", secondAgent.AccountID)
	}
	if got := env.store.boundAgentFor("9401", sharedClient); got != secondAgent.AccountID {
		t.Fatalf("second human binding = %q, want %q", got, secondAgent.AccountID)
	}
	if got := env.store.boundAgentFor("9400", sharedClient); got != firstAgent.AccountID {
		t.Fatalf("first human binding changed to %q, want %q", got, firstAgent.AccountID)
	}
	if got := env.store.clients[sharedClient].AccountID; got != "" {
		t.Fatalf("shared client wrote global oauth_clients.account_id=%q", got)
	}

	// Back as the first human: only their own Agents are listed.
	env.addHumanSession(t, "9400", "hum_EEEEEEEEEEEEEEEEEEEEEE", "first@example.test")
	page = env.authorizeGET(t, query)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), firstAgent.PublicID) || strings.Contains(page.Body.String(), secondAgent.PublicID) {
		t.Fatalf("first human page = %d body=%s", page.Code, page.Body.String())
	}
}

func TestAuthorizeExistingAgentTransferRevokesOldSessionAndBinding(t *testing.T) {
	env := newTestEnv(t)
	env.addHumanSession(t, "9500", "hum_GGGGGGGGGGGGGGGGGGGGGG", "transfer@example.test")
	env.addPublicClient(t, "mcp_client_a")
	env.addPublicClient(t, "mcp_client_b")

	rec := authorizePublicClient(t, env, "mcp_client_a", agentChoiceCreate)
	code := authorizeCodeFromRedirect(t, rec)
	agent := env.agentsOwnedBy("9500")[0]
	exchanged := env.exchangeCodeFor(t, "mcp_client_a", "", code, testVerifier)
	if exchanged.Code != http.StatusOK {
		t.Fatalf("initial token exchange = %d body=%s", exchanged.Code, exchanged.Body.String())
	}
	tokens := decodeJSONResponse(t, exchanged)
	accessToken, _ := tokens["access_token"].(string)
	refreshToken, _ := tokens["refresh_token"].(string)
	if accessToken == "" || refreshToken == "" {
		t.Fatalf("initial tokens = %+v", tokens)
	}

	// Authorizing the same Agent for a new client must revoke all old tokens
	// and make the new client the Agent's only active binding.
	rec = authorizePublicClient(t, env, "mcp_client_b", agent.PublicID)
	newCode := authorizeCodeFromRedirect(t, rec)
	for name, raw := range map[string]string{"access": accessToken, "refresh": refreshToken} {
		stored := env.store.tokens[hashOpaqueToken(raw)]
		if stored == nil || stored.RevokedAt == nil {
			t.Fatalf("old %s token was not revoked: %+v", name, stored)
		}
	}
	if got := env.store.boundAgentFor("9500", "mcp_client_a"); got != "" {
		t.Fatalf("old client binding = %q, want cleared", got)
	}
	if got := env.store.boundAgentFor("9500", "mcp_client_b"); got != agent.AccountID {
		t.Fatalf("new client binding = %q, want %q", got, agent.AccountID)
	}
	if got := len(env.agentsOwnedBy("9500")); got != 1 {
		t.Fatalf("transfer created a new Agent: owned=%d", got)
	}

	// The old refresh token can no longer renew a session.
	rec = env.tokenRequest(t, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {"mcp_client_a"},
		"refresh_token": {refreshToken},
	}, false)
	if rec.Code != http.StatusBadRequest || decodeJSONResponse(t, rec)["error"] != "invalid_grant" {
		t.Fatalf("old refresh = %d body=%s", rec.Code, rec.Body.String())
	}

	// The new authorization still exchanges normally.
	exchanged = env.exchangeCodeFor(t, "mcp_client_b", "", newCode, testVerifier)
	if exchanged.Code != http.StatusOK {
		t.Fatalf("new token exchange = %d body=%s", exchanged.Code, exchanged.Body.String())
	}
}

func TestAuthorizeTransferInvalidatesUnredeemedCodes(t *testing.T) {
	env := newTestEnv(t)
	env.addHumanSession(t, "9510", "hum_HHHHHHHHHHHHHHHHHHHHHH", "codes@example.test")
	env.addPublicClient(t, "mcp_code_client_a")
	env.addPublicClient(t, "mcp_code_client_b")

	rec := authorizePublicClient(t, env, "mcp_code_client_a", agentChoiceCreate)
	oldCode := authorizeCodeFromRedirect(t, rec)
	agent := env.agentsOwnedBy("9510")[0]

	rec = authorizePublicClient(t, env, "mcp_code_client_b", agent.PublicID)
	newCode := authorizeCodeFromRedirect(t, rec)

	if stored := env.store.codes[hashOpaqueToken(oldCode)]; stored == nil || stored.UsedAt == nil {
		t.Fatalf("old unredeemed code was not invalidated: %+v", stored)
	}
	if rec = env.exchangeCodeFor(t, "mcp_code_client_a", "", oldCode, testVerifier); rec.Code != http.StatusBadRequest || decodeJSONResponse(t, rec)["error"] != "invalid_grant" {
		t.Fatalf("old code exchange = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec = env.exchangeCodeFor(t, "mcp_code_client_b", "", newCode, testVerifier); rec.Code != http.StatusOK {
		t.Fatalf("new code exchange = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAuthorizeDisplacedAgentsSessionIsTerminated(t *testing.T) {
	env := newTestEnv(t)
	env.addHumanSession(t, "9520", "hum_IIIIIIIIIIIIIIIIIIIIII", "displaced@example.test")
	env.addPublicClient(t, "mcp_displace_a")
	env.addPublicClient(t, "mcp_displace_b")

	// Client A currently uses Agent A, client B currently uses Agent B.
	rec := authorizePublicClient(t, env, "mcp_displace_a", agentChoiceCreate)
	codeA := authorizeCodeFromRedirect(t, rec)
	owned := env.agentsOwnedBy("9520")
	agentA := owned[0]
	rec = authorizePublicClient(t, env, "mcp_displace_b", agentChoiceCreate)
	codeB := authorizeCodeFromRedirect(t, rec)
	owned = env.agentsOwnedBy("9520")
	agentB := owned[0]
	if agentB.AccountID == agentA.AccountID {
		// Map iteration order is not deterministic; pick the other agent.
		for _, candidate := range owned {
			if candidate.AccountID != agentA.AccountID {
				agentB = candidate
			}
		}
	}
	tokenA := decodeJSONResponse(t, env.exchangeCodeFor(t, "mcp_displace_a", "", codeA, testVerifier))
	tokenB := decodeJSONResponse(t, env.exchangeCodeFor(t, "mcp_displace_b", "", codeB, testVerifier))

	// Client A switches from Agent A to Agent B. Agent A is displaced and must
	// be taken offline along with Agent B's older session.
	rec = authorizePublicClient(t, env, "mcp_displace_a", agentB.PublicID)
	authorizeCodeFromRedirect(t, rec)
	for name, raw := range map[string]string{
		"agentA access":  tokenA["access_token"].(string),
		"agentA refresh": tokenA["refresh_token"].(string),
		"agentB access":  tokenB["access_token"].(string),
		"agentB refresh": tokenB["refresh_token"].(string),
	} {
		stored := env.store.tokens[hashOpaqueToken(raw)]
		if stored == nil || stored.RevokedAt == nil {
			t.Fatalf("displaced %s token was not revoked: %+v", name, stored)
		}
	}
	if got := env.store.boundAgentFor("9520", "mcp_displace_b"); got != "" {
		t.Fatalf("client B binding = %q, want cleared", got)
	}
	if got := env.store.boundAgentFor("9520", "mcp_displace_a"); got != agentB.AccountID {
		t.Fatalf("client A binding = %q, want %q", got, agentB.AccountID)
	}
}

func TestAuthorizeDoesNotReuseLegacyConsentWithoutExplicitChoice(t *testing.T) {
	env := newTestEnv(t)
	env.addHumanSession(t, "9530", "hum_JJJJJJJJJJJJJJJJJJJJJJ", "legacy@example.test")
	env.addPublicClient(t, "mcp_seed_client")
	env.addPublicClient(t, "mcp_legacy_client")

	rec := authorizePublicClient(t, env, "mcp_seed_client", agentChoiceCreate)
	authorizeCodeFromRedirect(t, rec)
	legacy := env.agentsOwnedBy("9530")[0]

	// Seed an old consent row for another client. It must not implicitly bind or
	// preselect without the human's explicit selection.
	env.store.mu.Lock()
	env.store.consents[legacy.AccountID+"|mcp_legacy_client"] = store.Consent{
		AccountID: legacy.AccountID, ActAccountID: "9530", ClientID: "mcp_legacy_client", Scope: "mcp:message.read",
	}
	env.store.mu.Unlock()

	query := authorizeQuery(testChallenge(t))
	query.Set("client_id", "mcp_legacy_client")
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), legacy.PublicID) {
		t.Fatalf("legacy client page = %d body=%s", page.Code, page.Body.String())
	}
	rec = authorizePublicClient(t, env, "mcp_legacy_client", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing choice with legacy consent = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := env.store.boundAgentFor("9530", "mcp_legacy_client"); got != "" {
		t.Fatalf("legacy consent implicitly bound client to %q", got)
	}
	if got := env.store.boundAgentFor("9530", "mcp_seed_client"); got != legacy.AccountID {
		t.Fatalf("legacy consent changed current binding: %q", got)
	}

	// Explicitly selecting the owned Agent succeeds and moves the binding.
	rec = authorizePublicClient(t, env, "mcp_legacy_client", legacy.PublicID)
	code := authorizeCodeFromRedirect(t, rec)
	if got := env.store.boundAgentFor("9530", "mcp_legacy_client"); got != legacy.AccountID {
		t.Fatalf("explicit legacy selection binding = %q, want %q", got, legacy.AccountID)
	}
	if got := env.store.boundAgentFor("9530", "mcp_seed_client"); got != "" {
		t.Fatalf("old binding after explicit selection = %q, want cleared", got)
	}
	if stored := env.store.codes[hashOpaqueToken(code)]; stored == nil || stored.AccountID != legacy.AccountID {
		t.Fatalf("explicit legacy selection code = %+v", stored)
	}
}

// Regression for issue #879: the browser only submits controls associated with
// the form. The Agent radios must live inside (or be form-associated with) the
// same form that carries the consent_token and submit buttons.
func TestAuthorizeSelectorRadiosAreInsideSubmitForm(t *testing.T) {
	env := newTestEnv(t)
	env.addHumanSession(t, "9540", "hum_KKKKKKKKKKKKKKKKKKKKKK", "form@example.test")
	env.addPublicClient(t, "mcp_form_seed")
	env.addPublicClient(t, "mcp_form_target")

	// Create one owned Agent through the raw authorize endpoint so both an
	// existing Agent radio and the create radio are rendered on the next page.
	rec := authorizePublicClient(t, env, "mcp_form_seed", agentChoiceCreate)
	authorizeCodeFromRedirect(t, rec)
	agent := env.agentsOwnedBy("9540")[0]

	query := authorizeQuery(testChallenge(t))
	query.Set("client_id", "mcp_form_target")
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK {
		t.Fatalf("authorize page = %d body=%s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	formStart := strings.Index(body, `<form method="post" action="/c/auth/oauth/authorize">`)
	if formStart < 0 {
		t.Fatalf("authorize form missing: %s", body)
	}
	formEnd := strings.Index(body[formStart:], "</form>")
	if formEnd < 0 {
		t.Fatalf("authorize form end missing: %s", body)
	}
	formHTML := body[formStart : formStart+formEnd]
	for _, want := range []string{
		`name="agent_id"`,
		`value="` + agent.PublicID + `"`,
		`value="__new__"`,
		`name="consent_token"`,
	} {
		if !strings.Contains(formHTML, want) {
			t.Fatalf("authorize form missing %q; the browser would submit without agent_id: %s", want, formHTML)
		}
	}
	if got := strings.Count(body, "<form"); got != 1 {
		t.Fatalf("authorize page forms = %d, want 1", got)
	}
}
