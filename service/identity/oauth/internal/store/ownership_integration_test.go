//go:build integration

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/idgen"
	"github.com/wujunhui99/agents_im/pkg/publicid"
)

type ownershipFixture struct {
	t        *testing.T
	ctx      context.Context
	db       *sql.DB
	st       *Postgres
	uniq     int64
	humanIDs []string
	clients  []string
	agents   []string
}

func newOwnershipFixture(t *testing.T) *ownershipFixture {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for OAuth integration tests")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	ctx := context.Background()
	// Serialize with the migration integration test in ./tests (same advisory
	// key) so its idempotent DDL re-run cannot deadlock against these inserts.
	lockConn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("open advisory lock conn: %v", err)
	}
	if _, err := lockConn.ExecContext(ctx, `select pg_advisory_lock(737001)`); err != nil {
		t.Fatalf("acquire ownership test lock: %v", err)
	}
	st, err := NewPostgres(dsn)
	if err != nil {
		t.Fatalf("open oauth store: %v", err)
	}
	f := &ownershipFixture{t: t, ctx: ctx, db: db, st: st, uniq: time.Now().UnixNano()}
	t.Cleanup(func() {
		ctx := context.Background()
		if len(f.clients) > 0 {
			_, _ = db.ExecContext(ctx, `delete from agent_client_bindings where client_id = any($1::text[])`, f.clients)
			_, _ = db.ExecContext(ctx, `delete from oauth_tokens where client_id = any($1::text[])`, f.clients)
			_, _ = db.ExecContext(ctx, `delete from oauth_authorization_codes where client_id = any($1::text[])`, f.clients)
			_, _ = db.ExecContext(ctx, `delete from oauth_consents where client_id = any($1::text[])`, f.clients)
			_, _ = db.ExecContext(ctx, `delete from oauth_clients where client_id = any($1::text[])`, f.clients)
		}
		if len(f.agents) > 0 {
			_, _ = db.ExecContext(ctx, `delete from agent_client_bindings where agent_account_id = any($1::text[])`, f.agents)
		}
		if len(f.agents) > 0 {
			_, _ = db.ExecContext(ctx, `delete from agent_owners where agent_account_id = any($1::text[])`, f.agents)
			_, _ = db.ExecContext(ctx, `delete from agent_profiles where account_id = any($1::text[])`, f.agents)
			_, _ = db.ExecContext(ctx, `delete from profiles where account_id = any($1::text[])`, f.agents)
		}
		if len(f.humanIDs) > 0 {
			_, _ = db.ExecContext(ctx, `delete from agent_owners where owner_account_id = any($1::text[])`, f.humanIDs)
			_, _ = db.ExecContext(ctx, `delete from profiles where account_id = any($1::text[])`, f.humanIDs)
		}
		allAccounts := append(append([]string{}, f.humanIDs...), f.agents...)
		if len(allAccounts) > 0 {
			_, _ = db.ExecContext(ctx, `delete from accounts where account_id = any($1::text[])`, allAccounts)
		}
		_, _ = lockConn.ExecContext(ctx, `select pg_advisory_unlock(737001)`)
		_ = lockConn.Close()
		_ = st.Close()
		_ = db.Close()
	})
	return f
}

func (f *ownershipFixture) newHuman(suffix string) Account {
	f.t.Helper()
	accountID := fmt.Sprintf("it-own-%d-%s", f.uniq, suffix)
	publicID, err := publicid.New(publicid.KindHum)
	if err != nil {
		f.t.Fatalf("mint human public id: %v", err)
	}
	email := fmt.Sprintf("it-own-%d-%s@example.test", f.uniq, suffix)
	if _, err := f.db.ExecContext(f.ctx, `
insert into accounts (account_id, public_id, account_type, email_normalized, email_verified_at)
values ($1, $2, 1, $3, now())`, accountID, publicID, email); err != nil {
		f.t.Fatalf("seed human: %v", err)
	}
	f.humanIDs = append(f.humanIDs, accountID)
	return Account{AccountID: accountID, PublicID: publicID, Email: email, DisplayName: suffix, AccountTypeDB: 1, EmailVerified: true}
}

func (f *ownershipFixture) newClientWithSource(suffix, source string) string {
	f.t.Helper()
	clientID := fmt.Sprintf("mcp_own_%d_%s", f.uniq, suffix)
	if source == ClientSourceCIMD {
		clientID = fmt.Sprintf("https://cimd.example/%d/%s.json", f.uniq, suffix)
	}
	if err := f.st.CreateClient(f.ctx, Client{
		ClientID:                clientID,
		ClientName:              "IT Client " + suffix,
		RedirectURIs:            []string{"https://client.example/cb"},
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		Scopes:                  "mcp:message.read mcp:message.write",
		TokenEndpointAuthMethod: AuthMethodNone,
		Source:                  source,
	}); err != nil {
		f.t.Fatalf("seed %s client %s: %v", source, suffix, err)
	}
	f.clients = append(f.clients, clientID)
	return clientID
}

func (f *ownershipFixture) newDCRClient(suffix string) string {
	return f.newClientWithSource(suffix, ClientSourceDCR)
}

func (f *ownershipFixture) binding(ownerAccountID, clientID string) string {
	f.t.Helper()
	var agentID sql.NullString
	if err := f.db.QueryRowContext(f.ctx, `
select agent_account_id from agent_client_bindings where owner_account_id = $1 and client_id = $2`,
		ownerAccountID, clientID).Scan(&agentID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		f.t.Fatalf("read binding: %v", err)
	}
	return agentID.String
}

func (f *ownershipFixture) globalClientAccount(clientID string) string {
	f.t.Helper()
	var account sql.NullString
	if err := f.db.QueryRowContext(f.ctx, `select account_id from oauth_clients where client_id = $1`, clientID).Scan(&account); err != nil {
		f.t.Fatalf("read client account: %v", err)
	}
	return account.String
}

func (f *ownershipFixture) newProvision(suffix string) AgentProvision {
	f.t.Helper()
	accountID, err := idgen.NewAccountString(idgen.FacetAgent)
	if err != nil {
		f.t.Fatalf("mint agent account id: %v", err)
	}
	publicID, err := publicid.New(publicid.KindAgt)
	if err != nil {
		f.t.Fatalf("mint agent public id: %v", err)
	}
	f.agents = append(f.agents, accountID)
	return AgentProvision{AccountID: accountID, PublicID: publicID, DisplayName: "IT Agent " + suffix}
}

func (f *ownershipFixture) grant(human Account, clientID string, quota int, provision AgentProvision, tag string) (*Account, error) {
	f.t.Helper()
	now := time.Now().UTC()
	codeHash := fmt.Sprintf("it-own-code-%d-%s", f.uniq, tag)
	return f.st.EnsureAgentAndSaveGrant(f.ctx, human, clientID, quota, now, provision, AuthorizationCode{
		CodeHash:      codeHash,
		ClientID:      clientID,
		RedirectURI:   "https://client.example/cb",
		CodeChallenge: "challenge",
		Scope:         "mcp:message.read",
		ExpiresAt:     now.Add(5 * time.Minute),
	}, Consent{ClientID: clientID, Scope: "mcp:message.read"})
}

func TestEnsureAgentAndSaveGrantOwnsAgentPerClientWithinQuota(t *testing.T) {
	f := newOwnershipFixture(t)
	human := f.newHuman("owner")
	client1 := f.newDCRClient("one")
	client2 := f.newDCRClient("two")
	client3 := f.newDCRClient("three")
	client4 := f.newDCRClient("four")

	agent1, err := f.grant(human, client1, 3, f.newProvision("one"), "1")
	if err != nil {
		t.Fatalf("grant client1: %v", err)
	}
	if agent1.Email != "" || agent1.EmailVerified || agent1.AccountTypeDB != 2 {
		t.Fatalf("provisioned agent = %+v, want blank unverified agent", agent1)
	}
	if got := f.binding(human.AccountID, client1); got != agent1.AccountID {
		t.Fatalf("client1 per-owner binding = %q, want %q", got, agent1.AccountID)
	}
	if got := f.globalClientAccount(client1); got != "" {
		t.Fatalf("DCR client wrote global oauth_clients.account_id=%q", got)
	}
	var owner string
	if err := f.db.QueryRowContext(f.ctx, `select owner_account_id from agent_owners where agent_account_id = $1`, agent1.AccountID).Scan(&owner); err != nil || owner != human.AccountID {
		t.Fatalf("agent owner = %q err=%v, want %q", owner, err, human.AccountID)
	}
	// Re-authorizing the same client is idempotent and creates no new Agent.
	again, err := f.grant(human, client1, 3, f.newProvision("unused"), "1b")
	if err != nil {
		t.Fatalf("re-grant client1: %v", err)
	}
	if again.AccountID != agent1.AccountID {
		t.Fatalf("re-auth agent = %q, want %q", again.AccountID, agent1.AccountID)
	}
	agent2, err := f.grant(human, client2, 3, f.newProvision("two"), "2")
	if err != nil {
		t.Fatalf("grant client2: %v", err)
	}
	agent3, err := f.grant(human, client3, 3, f.newProvision("three"), "3")
	if err != nil {
		t.Fatalf("grant client3: %v", err)
	}
	if agent2.AccountID == agent1.AccountID || agent3.AccountID == agent1.AccountID || agent3.AccountID == agent2.AccountID {
		t.Fatal("distinct MCP clients did not receive distinct Agents")
	}
	for clientID, want := range map[string]string{client2: agent2.AccountID, client3: agent3.AccountID} {
		if got := f.binding(human.AccountID, clientID); got != want {
			t.Fatalf("binding for %s = %q, want %q", clientID, got, want)
		}
		if got := f.globalClientAccount(clientID); got != "" {
			t.Fatalf("DCR client %s wrote global oauth_clients.account_id=%q", clientID, got)
		}
	}
	// Fourth client exceeds the free quota with the stable error.
	if _, err := f.grant(human, client4, 3, f.newProvision("four"), "4"); !errors.Is(err, ErrAgentQuotaExceeded) {
		t.Fatalf("grant client4 err = %v, want ErrAgentQuotaExceeded", err)
	}
	count, err := f.st.CountOwnedAgents(f.ctx, human.AccountID)
	if err != nil || count != 3 {
		t.Fatalf("owned count = %d err=%v, want 3", count, err)
	}
	if got := f.binding(human.AccountID, client4); got != "" {
		t.Fatalf("quota-rejected client has per-owner binding %q", got)
	}
	if got := f.globalClientAccount(client4); got != "" {
		t.Fatalf("quota-rejected client bound globally to %q", got)
	}

	// A second human authorizing the same client_id must get their OWN Agent
	// (never the first human's), with isolated ownership and quota.
	human2 := f.newHuman("second")
	ownAgent, err := f.grant(human2, client1, 3, f.newProvision("second-one"), "5")
	if err != nil {
		t.Fatalf("second human grant same client: %v", err)
	}
	if ownAgent.AccountID == agent1.AccountID {
		t.Fatalf("second human reused first human's Agent %q", ownAgent.AccountID)
	}
	if got := f.binding(human2.AccountID, client1); got != ownAgent.AccountID {
		t.Fatalf("second human binding = %q, want %q", got, ownAgent.AccountID)
	}
	if got := f.binding(human.AccountID, client1); got != agent1.AccountID {
		t.Fatalf("first human binding changed to %q, want %q", got, agent1.AccountID)
	}
	if err := f.db.QueryRowContext(f.ctx, `select owner_account_id from agent_owners where agent_account_id = $1`, agent1.AccountID).Scan(&owner); err != nil || owner != human.AccountID {
		t.Fatalf("first owner after second human = %q err=%v, want %q", owner, err, human.AccountID)
	}
	if err := f.db.QueryRowContext(f.ctx, `select owner_account_id from agent_owners where agent_account_id = $1`, ownAgent.AccountID).Scan(&owner); err != nil || owner != human2.AccountID {
		t.Fatalf("second owner = %q err=%v, want %q", owner, err, human2.AccountID)
	}
	if got := f.globalClientAccount(client1); got != "" {
		t.Fatalf("shared client wrote global oauth_clients.account_id=%q", got)
	}
	if count2, _ := f.st.CountOwnedAgents(f.ctx, human2.AccountID); count2 != 1 {
		t.Fatalf("second human owns %d agents, want 1", count2)
	}
	// Quota is isolated per human: human2 can still create up to 3 even though
	// human1 is at quota, and human2's 4th identity is rejected.
	for i, clientID := range []string{client2, client3} {
		if _, err := f.grant(human2, clientID, 3, f.newProvision(fmt.Sprintf("second-more-%d", i)), fmt.Sprintf("second-more-%d", i)); err != nil {
			t.Fatalf("second human grant %s: %v", clientID, err)
		}
	}
	if _, err := f.grant(human2, client4, 3, f.newProvision("second-four"), "second-four"); !errors.Is(err, ErrAgentQuotaExceeded) {
		t.Fatalf("second human fourth grant err = %v, want ErrAgentQuotaExceeded", err)
	}
	if count2, _ := f.st.CountOwnedAgents(f.ctx, human2.AccountID); count2 != 3 {
		t.Fatalf("second human owns %d agents, want 3", count2)
	}
	if count1, _ := f.st.CountOwnedAgents(f.ctx, human.AccountID); count1 != 3 {
		t.Fatalf("first human owns %d agents, want 3", count1)
	}
}

func TestEnsureAgentAndSaveGrantReusesLegacyClientConsent(t *testing.T) {
	f := newOwnershipFixture(t)
	human := f.newHuman("legacy-owner")
	client := f.newDCRClient("legacy")
	legacyAccountID := fmt.Sprintf("it-own-%d-legacy-agent", f.uniq)
	legacyPublicID, err := publicid.New(publicid.KindAgt)
	if err != nil {
		t.Fatalf("mint legacy public id: %v", err)
	}
	legacyEmail := fmt.Sprintf("legacy-%d@example.test", f.uniq)
	if _, err := f.db.ExecContext(f.ctx, `
insert into accounts (account_id, public_id, account_type, email_normalized, email_verified_at)
values ($1, $2, 2, $3, now())`, legacyAccountID, legacyPublicID, legacyEmail); err != nil {
		t.Fatalf("seed legacy agent: %v", err)
	}
	f.agents = append(f.agents, legacyAccountID)
	if _, err := f.db.ExecContext(f.ctx, `
insert into agent_owners (agent_account_id, owner_account_id) values ($1, $2)`, legacyAccountID, human.AccountID); err != nil {
		t.Fatalf("seed legacy ownership: %v", err)
	}
	if _, err := f.db.ExecContext(f.ctx, `
insert into oauth_consents (account_id, client_id, scope, act_account_id)
values ($1, $2, 'mcp:message.read', $3)`, legacyAccountID, client, human.AccountID); err != nil {
		t.Fatalf("seed legacy consent: %v", err)
	}
	agent, err := f.grant(human, client, 3, f.newProvision("unused"), "legacy")
	if err != nil {
		t.Fatalf("legacy grant: %v", err)
	}
	if agent.AccountID != legacyAccountID {
		t.Fatalf("legacy grant agent = %q, want %q", agent.AccountID, legacyAccountID)
	}
	if got := f.binding(human.AccountID, client); got != legacyAccountID {
		t.Fatalf("legacy per-owner binding = %q, want %q", got, legacyAccountID)
	}
	if got := f.globalClientAccount(client); got != "" {
		t.Fatalf("legacy DCR client wrote global oauth_clients.account_id=%q", got)
	}
	if count, _ := f.st.CountOwnedAgents(f.ctx, human.AccountID); count != 1 {
		t.Fatalf("legacy reuse owned count = %d, want 1 (no new agent)", count)
	}
	found, err := f.st.FindAgentForClient(f.ctx, human.AccountID, client)
	if err != nil || found.AccountID != legacyAccountID {
		t.Fatalf("resolve persisted per-owner binding = %+v err=%v, want %q", found, err, legacyAccountID)
	}
}

func TestEnsureAgentAndSaveGrantQuotaIsAtomicUnderConcurrency(t *testing.T) {
	f := newOwnershipFixture(t)
	human := f.newHuman("concurrent")
	const workers = 6
	clients := make([]string, workers)
	provisions := make([]AgentProvision, workers)
	for i := 0; i < workers; i++ {
		clients[i] = f.newDCRClient(fmt.Sprintf("c%d", i))
		provisions[i] = f.newProvision(fmt.Sprintf("c%d", i))
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, errs[index] = f.grant(human, clients[index], 3, provisions[index], fmt.Sprintf("concurrent-%d", index))
		}(i)
	}
	wg.Wait()
	success, quota := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrAgentQuotaExceeded):
			quota++
		default:
			t.Fatalf("concurrent grant unexpected error: %v", err)
		}
	}
	if success != 3 || quota != 3 {
		t.Fatalf("concurrent grants success=%d quota=%d, want 3/3", success, quota)
	}
	if count, err := f.st.CountOwnedAgents(f.ctx, human.AccountID); err != nil || count != 3 {
		t.Fatalf("owned count = %d err=%v, want 3", count, err)
	}
}

func TestEnsureAgentAndSaveGrantGrandfathersExistingOverQuotaOwners(t *testing.T) {
	f := newOwnershipFixture(t)
	human := f.newHuman("grandfathered")
	for i := 0; i < 4; i++ {
		provision := f.newProvision(fmt.Sprintf("existing%d", i))
		publicID, err := publicid.New(publicid.KindAgt)
		if err != nil {
			t.Fatalf("mint public id: %v", err)
		}
		if _, err := f.db.ExecContext(f.ctx, `
insert into accounts (account_id, public_id, account_type, email_normalized)
values ($1, $2, 2, '')`, provision.AccountID, publicID); err != nil {
			t.Fatalf("seed existing agent: %v", err)
		}
		if _, err := f.db.ExecContext(f.ctx, `
insert into profiles (account_id, display_name, name) values ($1, 'Existing', 'Existing')`, provision.AccountID); err != nil {
			t.Fatalf("seed existing profile: %v", err)
		}
		if _, err := f.db.ExecContext(f.ctx, `
insert into agent_profiles (account_id) values ($1)`, provision.AccountID); err != nil {
			t.Fatalf("seed existing agent profile: %v", err)
		}
		if _, err := f.db.ExecContext(f.ctx, `
insert into agent_owners (agent_account_id, owner_account_id) values ($1, $2)`, provision.AccountID, human.AccountID); err != nil {
			t.Fatalf("seed existing ownership: %v", err)
		}
	}
	client := f.newDCRClient("over")
	if _, err := f.grant(human, client, 3, f.newProvision("new"), "over"); !errors.Is(err, ErrAgentQuotaExceeded) {
		t.Fatalf("new grant err = %v, want ErrAgentQuotaExceeded", err)
	}
	if count, _ := f.st.CountOwnedAgents(f.ctx, human.AccountID); count != 4 {
		t.Fatalf("grandfathered owned count = %d, want 4", count)
	}
	// Existing over-quota owners can still re-authorize an already bound client.
	var existingAgent string
	if err := f.db.QueryRowContext(f.ctx, `select agent_account_id from agent_owners where owner_account_id = $1 limit 1`, human.AccountID).Scan(&existingAgent); err != nil {
		t.Fatalf("pick existing agent: %v", err)
	}
	boundClient := f.newDCRClient("bound-existing")
	if _, err := f.db.ExecContext(f.ctx, `
insert into agent_client_bindings (owner_account_id, client_id, agent_account_id) values ($1, $2, $3)`,
		human.AccountID, boundClient, existingAgent); err != nil {
		t.Fatalf("bind existing client per owner: %v", err)
	}
	reused, err := f.grant(human, boundClient, 3, f.newProvision("unused"), "bound")
	if err != nil {
		t.Fatalf("re-auth over quota failed: %v", err)
	}
	if reused.AccountID != existingAgent {
		t.Fatalf("re-auth over quota reused %q, want %q", reused.AccountID, existingAgent)
	}
	if got := f.globalClientAccount(boundClient); got != "" {
		t.Fatalf("DCR client wrote global oauth_clients.account_id=%q", got)
	}
}

func TestEnsureAgentAndSaveGrantSameClientIsolatedPerHumanForDCRAndCIMD(t *testing.T) {
	for _, source := range []string{ClientSourceDCR, ClientSourceCIMD} {
		t.Run(source, func(t *testing.T) {
			f := newOwnershipFixture(t)
			humanA := f.newHuman("iso-a")
			humanB := f.newHuman("iso-b")
			client := f.newClientWithSource("shared-"+source, source)

			agentA, err := f.grant(humanA, client, 3, f.newProvision("iso-a"), "iso-a")
			if err != nil {
				t.Fatalf("humanA grant: %v", err)
			}
			agentB, err := f.grant(humanB, client, 3, f.newProvision("iso-b"), "iso-b")
			if err != nil {
				t.Fatalf("humanB grant: %v", err)
			}
			if agentA.AccountID == agentB.AccountID {
				t.Fatalf("same %s client reused Agent %q across humans", source, agentA.AccountID)
			}
			if got := f.binding(humanA.AccountID, client); got != agentA.AccountID {
				t.Fatalf("humanA binding = %q, want %q", got, agentA.AccountID)
			}
			if got := f.binding(humanB.AccountID, client); got != agentB.AccountID {
				t.Fatalf("humanB binding = %q, want %q", got, agentB.AccountID)
			}
			if got := f.globalClientAccount(client); got != "" {
				t.Fatalf("%s client wrote global oauth_clients.account_id=%q", source, got)
			}
			for _, item := range []struct {
				human Account
				agent Account
			}{
				{humanA, *agentA},
				{humanB, *agentB},
			} {
				found, err := f.st.FindAgentForClient(f.ctx, item.human.AccountID, client)
				if err != nil || found.AccountID != item.agent.AccountID {
					t.Fatalf("FindAgentForClient(%s) = %+v err=%v, want %q", item.human.AccountID, found, err, item.agent.AccountID)
				}
			}

			// Same human re-auth reuses their own Agent; the other binding stays put.
			againA, err := f.grant(humanA, client, 3, f.newProvision("iso-a-unused"), "iso-a-2")
			if err != nil || againA.AccountID != agentA.AccountID {
				t.Fatalf("humanA re-auth = %+v err=%v, want %q", againA, err, agentA.AccountID)
			}
			againB, err := f.grant(humanB, client, 3, f.newProvision("iso-b-unused"), "iso-b-2")
			if err != nil || againB.AccountID != agentB.AccountID {
				t.Fatalf("humanB re-auth = %+v err=%v, want %q", againB, err, agentB.AccountID)
			}
			if countA, _ := f.st.CountOwnedAgents(f.ctx, humanA.AccountID); countA != 1 {
				t.Fatalf("humanA owned count = %d, want 1", countA)
			}
			if countB, _ := f.st.CountOwnedAgents(f.ctx, humanB.AccountID); countB != 1 {
				t.Fatalf("humanB owned count = %d, want 1", countB)
			}
		})
	}
}

func TestEnsureAgentAndSaveGrantSameHumanSameClientConcurrentIsIdempotent(t *testing.T) {
	f := newOwnershipFixture(t)
	human := f.newHuman("same-client-concurrent")
	client := f.newDCRClient("same-client")
	const workers = 5
	provisions := make([]AgentProvision, workers)
	for i := 0; i < workers; i++ {
		provisions[i] = f.newProvision(fmt.Sprintf("same-client-%d", i))
	}
	var wg sync.WaitGroup
	agents := make([]*Account, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			agents[index], errs[index] = f.grant(human, client, 3, provisions[index], fmt.Sprintf("same-client-%d", index))
		}(i)
	}
	wg.Wait()
	var winner string
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d err: %v", i, errs[i])
		}
		if winner == "" {
			winner = agents[i].AccountID
		}
		if agents[i].AccountID != winner {
			t.Fatalf("worker %d agent = %q, want %q", i, agents[i].AccountID, winner)
		}
	}
	if count, err := f.st.CountOwnedAgents(f.ctx, human.AccountID); err != nil || count != 1 {
		t.Fatalf("owned count = %d err=%v, want 1", count, err)
	}
	if got := f.binding(human.AccountID, client); got != winner {
		t.Fatalf("binding = %q, want %q", got, winner)
	}
	if got := f.globalClientAccount(client); got != "" {
		t.Fatalf("DCR client wrote global oauth_clients.account_id=%q", got)
	}
}
