package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
)

func authorizePublicClient(t *testing.T, env *testEnv, clientID string) *httptest.ResponseRecorder {
	t.Helper()
	query := authorizeQuery(testChallenge(t))
	query.Set("client_id", clientID)
	return env.authorizePOST(t, query, url.Values{"consent": {"approve"}})
}

func TestAuthorizeProvisionsOwnedAgentPerClientWithQuota(t *testing.T) {
	env := newTestEnv(t)
	env.addHumanSession(t, "9300", "hum_DDDDDDDDDDDDDDDDDDDDDD", "owner@example.test")
	clients := []string{"mcp_client_one", "mcp_client_two", "mcp_client_three", "mcp_client_four"}
	for i, id := range clients {
		env.addPublicClient(t, id)
		env.store.clients[id].ClientName = []string{"Alpha Client", "Beta Client", "Gamma Client", "Delta Client"}[i]
	}
	for i, id := range clients[:3] {
		rec := authorizePublicClient(t, env, id)
		if rec.Code != http.StatusFound {
			t.Fatalf("client %s authorize = %d body=%s", id, rec.Code, rec.Body.String())
		}
		agents := env.agentsOwnedBy("9300")
		if len(agents) != i+1 {
			t.Fatalf("owned agents after client %s = %d, want %d", id, len(agents), i+1)
		}
	}
	agents := env.agentsOwnedBy("9300")
	seen := map[string]bool{}
	for _, agent := range agents {
		if seen[agent.PublicID] {
			t.Fatalf("indexed public id reused: %s", agent.PublicID)
		}
		seen[agent.PublicID] = true
		if agent.Email != "" || agent.EmailVerified {
			t.Fatalf("owner-provisioned agent email = %q verified=%v, want blank/unverified", agent.Email, agent.EmailVerified)
		}
		if !strings.HasPrefix(agent.PublicID, "agt_") {
			t.Fatalf("agent public id = %q", agent.PublicID)
		}
	}
	// Each client got its own per-owner binding and display name from the
	// client metadata; the legacy global oauth_clients.account_id stays empty.
	names := map[string]bool{}
	for _, id := range clients[:3] {
		client := env.store.clients[id]
		if client.AccountID != "" {
			t.Fatalf("DCR client %s wrote global oauth_clients.account_id=%q", id, client.AccountID)
		}
		agentID := env.store.boundAgentFor("9300", id)
		if agentID == "" {
			t.Fatalf("client %s was not bound per-owner", id)
		}
		agent := env.store.accounts[agentID]
		names[agent.DisplayName] = true
	}
	for _, want := range []string{"Alpha Client", "Beta Client", "Gamma Client"} {
		if !names[want] {
			t.Fatalf("agent display names = %v, missing %q", names, want)
		}
	}

	// Re-authorizing the same client is idempotent: same agent, no new identity.
	before := env.store.boundAgentFor("9300", clients[0])
	rec := authorizePublicClient(t, env, clients[0])
	if rec.Code != http.StatusFound {
		t.Fatalf("re-auth = %d", rec.Code)
	}
	if got := env.store.boundAgentFor("9300", clients[0]); got != before {
		t.Fatalf("re-auth rebound client %s -> %s, want %s", clients[0], got, before)
	}
	if got := len(env.agentsOwnedBy("9300")); got != 3 {
		t.Fatalf("owned agents after re-auth = %d, want 3", got)
	}

	// Fourth independent client exceeds the free quota with a stable error.
	query := authorizeQuery(testChallenge(t))
	query.Set("client_id", clients[3])
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "AGENT_QUOTA_EXCEEDED") {
		t.Fatalf("quota page = %d body=%s", page.Code, page.Body.String())
	}
	rec = authorizePublicClient(t, env, clients[3])
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse quota redirect: %v", err)
	}
	if got := location.Query().Get("error"); got != "access_denied" {
		t.Fatalf("quota redirect error = %q", got)
	}
	if got := location.Query().Get("error_description"); got != "AGENT_QUOTA_EXCEEDED" {
		t.Fatalf("quota redirect error_description = %q", got)
	}
	if got := len(env.agentsOwnedBy("9300")); got != 3 {
		t.Fatalf("quota rejection created an agent: count=%d", got)
	}
	if env.store.clients[clients[3]].AccountID != "" || env.store.boundAgentFor("9300", clients[3]) != "" {
		t.Fatalf("quota rejection bound client 4: global=%q per-owner=%q", env.store.clients[clients[3]].AccountID, env.store.boundAgentFor("9300", clients[3]))
	}
}

func TestAuthorizeDifferentHumansSameClientGetDistinctAgents(t *testing.T) {
	cases := []struct {
		name     string
		clientID string
		source   string
	}{
		{name: "dcr", clientID: "mcp_shared_client", source: store.ClientSourceDCR},
		{name: "cimd", clientID: "cimd_shared_client", source: store.ClientSourceCIMD},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t)
			env.addPublicClient(t, tc.clientID)
			env.store.clients[tc.clientID].Source = tc.source
			env.addHumanSession(t, "9400", "hum_EEEEEEEEEEEEEEEEEEEEEE", "first@example.test")
			firstRec := authorizePublicClient(t, env, tc.clientID)
			if firstRec.Code != http.StatusFound {
				t.Fatalf("first human authorize = %d", firstRec.Code)
			}
			firstAgentID := env.store.boundAgentFor("9400", tc.clientID)
			if firstAgentID == "" {
				t.Fatal("first human did not get a per-owner binding")
			}
			if owner := env.store.agentOwners[firstAgentID]; owner != "9400" {
				t.Fatalf("first agent owner = %q, want 9400", owner)
			}

			env.addHumanSession(t, "9401", "hum_FFFFFFFFFFFFFFFFFFFFFF", "second@example.test")
			secondRec := authorizePublicClient(t, env, tc.clientID)
			if secondRec.Code != http.StatusFound {
				t.Fatalf("second human authorize = %d body=%s", secondRec.Code, secondRec.Body.String())
			}
			secondAgentID := env.store.boundAgentFor("9401", tc.clientID)
			if secondAgentID == "" || secondAgentID == firstAgentID {
				t.Fatalf("second human binding = %q, first = %q; want distinct owned agents", secondAgentID, firstAgentID)
			}
			if owner := env.store.agentOwners[secondAgentID]; owner != "9401" {
				t.Fatalf("second agent owner = %q, want 9401", owner)
			}
			if owner := env.store.agentOwners[firstAgentID]; owner != "9400" {
				t.Fatalf("first agent owner changed to %q", owner)
			}
			if got := env.store.clients[tc.clientID].AccountID; got != "" {
				t.Fatalf("shared client wrote global oauth_clients.account_id=%q", got)
			}
			if got := len(env.agentsOwnedBy("9401")); got != 1 {
				t.Fatalf("second human owns %d agents, want 1", got)
			}

			// Both authorization codes exchange to tokens whose sub is their own Agent.
			for _, item := range []struct {
				rec      *httptest.ResponseRecorder
				agentID  string
				humanPub string
			}{
				{firstRec, firstAgentID, "hum_EEEEEEEEEEEEEEEEEEEEEE"},
				{secondRec, secondAgentID, "hum_FFFFFFFFFFFFFFFFFFFFFF"},
			} {
				loc, err := url.Parse(item.rec.Header().Get("Location"))
				if err != nil {
					t.Fatalf("parse authorize redirect: %v", err)
				}
				code := loc.Query().Get("code")
				tokenRec := env.exchangeCodeFor(t, tc.clientID, "", code, testVerifier)
				if tokenRec.Code != http.StatusOK {
					t.Fatalf("token exchange = %d body=%s", tokenRec.Code, tokenRec.Body.String())
				}
				claims, err := env.tokens.Validate(decodeJSONResponse(t, tokenRec)["access_token"].(string))
				if err != nil {
					t.Fatalf("validate token: %v", err)
				}
				if claims.UserID != env.store.accounts[item.agentID].PublicID || claims.ActSubject != item.humanPub {
					t.Fatalf("token claims = %+v, want sub=%q act=%q", claims, env.store.accounts[item.agentID].PublicID, item.humanPub)
				}
			}

			// Each human's authorize page resolves only their own Agent.
			pageQuery := authorizeQuery(testChallenge(t))
			pageQuery.Set("client_id", tc.clientID)
			secondPage := env.authorizeGET(t, pageQuery)
			if secondPage.Code != http.StatusOK || !strings.Contains(secondPage.Body.String(), env.store.accounts[secondAgentID].PublicID) || strings.Contains(secondPage.Body.String(), env.store.accounts[firstAgentID].PublicID) {
				t.Fatalf("second human authorize page = %d body=%s", secondPage.Code, secondPage.Body.String())
			}

			// Same human re-auth reuses their own Agent, not the other human's.
			env.addHumanSession(t, "9400", "hum_EEEEEEEEEEEEEEEEEEEEEE", "first@example.test")
			firstPage := env.authorizeGET(t, pageQuery)
			if firstPage.Code != http.StatusOK || !strings.Contains(firstPage.Body.String(), env.store.accounts[firstAgentID].PublicID) || strings.Contains(firstPage.Body.String(), env.store.accounts[secondAgentID].PublicID) {
				t.Fatalf("first human authorize page = %d body=%s", firstPage.Code, firstPage.Body.String())
			}
			if rec := authorizePublicClient(t, env, tc.clientID); rec.Code != http.StatusFound {
				t.Fatalf("first re-auth = %d", rec.Code)
			}
			if got := env.store.boundAgentFor("9400", tc.clientID); got != firstAgentID {
				t.Fatalf("first re-auth binding = %q, want %q", got, firstAgentID)
			}
			if got := len(env.agentsOwnedBy("9400")); got != 1 {
				t.Fatalf("first human owns %d agents after re-auth, want 1", got)
			}
		})
	}
}

func TestAuthorizeLegacyClientConsentBindsExistingAgent(t *testing.T) {
	env := newTestEnv(t)
	const clientID = "mcp_legacy_client"
	env.addPublicClient(t, clientID)
	env.addHumanSession(t, "9500", "hum_GGGGGGGGGGGGGGGGGGGGGG", "legacy@example.test")
	legacy := &store.Account{
		AccountID: "9600", PublicID: "agt_HHHHHHHHHHHHHHHHHHHHHH",
		Email: "legacy@example.test", DisplayName: "Legacy Agent",
		AccountTypeDB: 2, EmailVerified: true,
	}
	env.store.accounts[legacy.AccountID] = legacy
	env.store.agentOwners[legacy.AccountID] = "9500"
	env.store.consents[legacy.AccountID+"|"+clientID] = store.Consent{
		AccountID: legacy.AccountID, ActAccountID: "9500", ClientID: clientID, Scope: "mcp:message.read",
	}
	rec := authorizePublicClient(t, env, clientID)
	if rec.Code != http.StatusFound {
		t.Fatalf("legacy authorize = %d", rec.Code)
	}
	if got := env.store.boundAgentFor("9500", clientID); got != legacy.AccountID {
		t.Fatalf("legacy per-owner binding = %q, want %q", got, legacy.AccountID)
	}
	if got := env.store.clients[clientID].AccountID; got != "" {
		t.Fatalf("legacy client wrote global oauth_clients.account_id=%q", got)
	}
	agents := env.agentsOwnedBy("9500")
	if len(agents) != 1 || agents[0].AccountID != legacy.AccountID {
		t.Fatalf("legacy reuse owned agents = %+v, want only existing %q", agents, legacy.AccountID)
	}
}
