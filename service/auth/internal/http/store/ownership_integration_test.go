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

func (f *ownershipFixture) codeHash(tag string) string {
	return fmt.Sprintf("it-own-code-%d-%s", f.uniq, tag)
}

func (f *ownershipFixture) grant(human Account, clientID string, quota int, selection AgentSelection, provision AgentProvision, tag string) (*Account, error) {
	f.t.Helper()
	now := time.Now().UTC()
	return f.st.EnsureAgentAndSaveGrant(f.ctx, human, clientID, quota, now, selection, provision, AuthorizationCode{
		CodeHash:      f.codeHash(tag),
		ClientID:      clientID,
		RedirectURI:   "https://client.example/cb",
		CodeChallenge: "challenge",
		Scope:         "mcp:message.read",
		ExpiresAt:     now.Add(5 * time.Minute),
	}, Consent{ClientID: clientID, Scope: "mcp:message.read"})
}

func (f *ownershipFixture) grantNew(human Account, clientID string, quota int, provision AgentProvision, tag string) (*Account, error) {
	return f.grant(human, clientID, quota, AgentSelection{CreateNew: true}, provision, tag)
}

func (f *ownershipFixture) grantExisting(human Account, clientID string, quota int, agentPublicID, tag string) (*Account, error) {
	return f.grant(human, clientID, quota, AgentSelection{AgentPublicID: agentPublicID}, AgentProvision{}, tag)
}

func (f *ownershipFixture) seedOwnedAgentAccount(human Account, suffix string) Account {
	f.t.Helper()
	provision := f.newProvision(suffix)
	if _, err := f.db.ExecContext(f.ctx, `
insert into accounts (account_id, public_id, account_type, email_normalized)
values ($1, $2, 2, '')`, provision.AccountID, provision.PublicID); err != nil {
		f.t.Fatalf("seed owned agent account: %v", err)
	}
	if _, err := f.db.ExecContext(f.ctx, `
insert into profiles (account_id, display_name, name) values ($1, $2, $2)`,
		provision.AccountID, provision.DisplayName); err != nil {
		f.t.Fatalf("seed owned agent profile: %v", err)
	}
	if _, err := f.db.ExecContext(f.ctx, `
insert into agent_profiles (account_id) values ($1)`, provision.AccountID); err != nil {
		f.t.Fatalf("seed owned agent agent_profiles: %v", err)
	}
	if _, err := f.db.ExecContext(f.ctx, `
insert into agent_owners (agent_account_id, owner_account_id) values ($1, $2)`,
		provision.AccountID, human.AccountID); err != nil {
		f.t.Fatalf("seed owned agent owner: %v", err)
	}
	return Account{AccountID: provision.AccountID, PublicID: provision.PublicID, DisplayName: provision.DisplayName, AccountTypeDB: 2}
}

func (f *ownershipFixture) seedToken(agent Account, human Account, clientID, hash, tokenType string) {
	f.t.Helper()
	if err := f.st.SaveToken(f.ctx, Token{
		TokenHash: hash, TokenType: tokenType, AccountID: agent.AccountID,
		ActAccountID: human.AccountID, ClientID: clientID,
		Scope: "mcp:message.read", Audience: "https://client.example",
		ExpiresAt: time.Now().UTC().Add(time.Hour),
	}); err != nil {
		f.t.Fatalf("seed %s token: %v", tokenType, err)
	}
}

func (f *ownershipFixture) tokenRevoked(hash string) bool {
	f.t.Helper()
	var revoked sql.NullTime
	if err := f.db.QueryRowContext(f.ctx, `select revoked_at from oauth_tokens where token_hash = $1`, hash).Scan(&revoked); err != nil {
		f.t.Fatalf("read token %s: %v", hash, err)
	}
	return revoked.Valid
}

func (f *ownershipFixture) codeUsed(hash string) bool {
	f.t.Helper()
	var used sql.NullTime
	if err := f.db.QueryRowContext(f.ctx, `select used_at from oauth_authorization_codes where code_hash = $1`, hash).Scan(&used); err != nil {
		f.t.Fatalf("read code %s: %v", hash, err)
	}
	return used.Valid
}

func TestEnsureAgentAndSaveGrantExplicitSelectionWithinQuota(t *testing.T) {
	f := newOwnershipFixture(t)
	human := f.newHuman("owner")
	client1 := f.newDCRClient("one")
	client2 := f.newDCRClient("two")
	client3 := f.newDCRClient("three")
	client4 := f.newDCRClient("four")

	// No implicit create or reuse: an empty selection fails without rows.
	if _, err := f.grant(human, client1, 3, AgentSelection{}, f.newProvision("unused"), "missing"); !errors.Is(err, ErrAgentSelectionRequired) {
		t.Fatalf("missing selection err = %v, want ErrAgentSelectionRequired", err)
	}
	if count, err := f.st.CountOwnedAgents(f.ctx, human.AccountID); err != nil || count != 0 {
		t.Fatalf("owned count after missing selection = %d err=%v, want 0", count, err)
	}
	if got := f.binding(human.AccountID, client1); got != "" {
		t.Fatalf("missing selection bound client to %q", got)
	}

	agent1, err := f.grantNew(human, client1, 3, f.newProvision("one"), "1")
	if err != nil {
		t.Fatalf("create agent1: %v", err)
	}
	if agent1.Email != "" || agent1.EmailVerified || agent1.AccountTypeDB != 2 {
		t.Fatalf("provisioned agent = %+v, want blank unverified agent", agent1)
	}
	if got := f.binding(human.AccountID, client1); got != agent1.AccountID {
		t.Fatalf("client1 binding = %q, want %q", got, agent1.AccountID)
	}
	if got := f.globalClientAccount(client1); got != "" {
		t.Fatalf("DCR client wrote global oauth_clients.account_id=%q", got)
	}
	owned, err := f.st.ListOwnedAgents(f.ctx, human.AccountID)
	if err != nil || len(owned) != 1 || owned[0].AccountID != agent1.AccountID || owned[0].Suspended {
		t.Fatalf("ListOwnedAgents = %+v err=%v, want only agent1", owned, err)
	}

	// Explicitly selecting the owned Agent reuses it and moves the single active
	// client binding without consuming quota.
	reused, err := f.grantExisting(human, client2, 3, agent1.PublicID, "2")
	if err != nil {
		t.Fatalf("select agent1: %v", err)
	}
	if reused.AccountID != agent1.AccountID {
		t.Fatalf("selected agent = %q, want %q", reused.AccountID, agent1.AccountID)
	}
	if count, err := f.st.CountOwnedAgents(f.ctx, human.AccountID); err != nil || count != 1 {
		t.Fatalf("owned count after select = %d err=%v, want 1", count, err)
	}
	if got := f.binding(human.AccountID, client1); got != "" {
		t.Fatalf("old binding after transfer = %q, want cleared", got)
	}
	if got := f.binding(human.AccountID, client2); got != agent1.AccountID {
		t.Fatalf("new binding = %q, want %q", got, agent1.AccountID)
	}

	// Two more explicit creates fill the free quota.
	agent2, err := f.grantNew(human, client2, 3, f.newProvision("two"), "3")
	if err != nil {
		t.Fatalf("create agent2: %v", err)
	}
	agent3, err := f.grantNew(human, client3, 3, f.newProvision("three"), "4")
	if err != nil {
		t.Fatalf("create agent3: %v", err)
	}
	if agent2.AccountID == agent1.AccountID || agent3.AccountID == agent1.AccountID || agent3.AccountID == agent2.AccountID {
		t.Fatal("distinct explicit creates did not create distinct Agents")
	}
	if _, err := f.grantNew(human, client4, 3, f.newProvision("four"), "5"); !errors.Is(err, ErrAgentQuotaExceeded) {
		t.Fatalf("fourth create err = %v, want ErrAgentQuotaExceeded", err)
	}
	if count, _ := f.st.CountOwnedAgents(f.ctx, human.AccountID); count != 3 {
		t.Fatalf("owned count at quota = %d, want 3", count)
	}
	if got := f.binding(human.AccountID, client4); got != "" {
		t.Fatalf("quota-rejected client has binding %q", got)
	}

	// Selecting an existing Agent still works at quota and creates no Agent.
	selected, err := f.grantExisting(human, client4, 3, agent2.PublicID, "6")
	if err != nil {
		t.Fatalf("select agent2 at quota: %v", err)
	}
	if selected.AccountID != agent2.AccountID {
		t.Fatalf("selected at quota = %q, want %q", selected.AccountID, agent2.AccountID)
	}
	if count, _ := f.st.CountOwnedAgents(f.ctx, human.AccountID); count != 3 {
		t.Fatalf("select at quota created an Agent: count=%d", count)
	}
	if got := f.binding(human.AccountID, client2); got != "" {
		t.Fatalf("client2 binding after transfer = %q, want cleared", got)
	}
	if got := f.binding(human.AccountID, client4); got != agent2.AccountID {
		t.Fatalf("client4 binding = %q, want %q", got, agent2.AccountID)
	}

	// Another human cannot select this owner's Agent and gets an isolated Agent.
	human2 := f.newHuman("second")
	if _, err := f.grantExisting(human2, client4, 3, agent1.PublicID, "foreign"); !errors.Is(err, ErrAgentNotOwned) {
		t.Fatalf("cross-owner selection err = %v, want ErrAgentNotOwned", err)
	}
	if count, _ := f.st.CountOwnedAgents(f.ctx, human2.AccountID); count != 0 {
		t.Fatalf("cross-owner selection created %d agents", count)
	}
	if got := f.binding(human2.AccountID, client4); got != "" {
		t.Fatalf("cross-owner selection bound client to %q", got)
	}
	ownAgent, err := f.grantNew(human2, client4, 3, f.newProvision("second-one"), "7")
	if err != nil {
		t.Fatalf("second human create: %v", err)
	}
	if ownAgent.AccountID == agent2.AccountID {
		t.Fatalf("second human reused first human's Agent %q", ownAgent.AccountID)
	}
	if got := f.binding(human2.AccountID, client4); got != ownAgent.AccountID {
		t.Fatalf("second human binding = %q, want %q", got, ownAgent.AccountID)
	}
	if got := f.binding(human.AccountID, client4); got != agent2.AccountID {
		t.Fatalf("first human binding changed to %q, want %q", got, agent2.AccountID)
	}
	if got := f.globalClientAccount(client4); got != "" {
		t.Fatalf("shared client wrote global oauth_clients.account_id=%q", got)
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
			_, errs[index] = f.grantNew(human, clients[index], 3, provisions[index], fmt.Sprintf("concurrent-%d", index))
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
		t.Fatalf("concurrent creates success=%d quota=%d, want 3/3", success, quota)
	}
	if count, err := f.st.CountOwnedAgents(f.ctx, human.AccountID); err != nil || count != 3 {
		t.Fatalf("owned count = %d err=%v, want 3", count, err)
	}
}

func TestEnsureAgentAndSaveGrantRevokesOldOAuthSessionAndBinding(t *testing.T) {
	f := newOwnershipFixture(t)
	human := f.newHuman("transfer")
	client1 := f.newDCRClient("old")
	client2 := f.newDCRClient("new")

	agent, err := f.grantNew(human, client1, 3, f.newProvision("agent"), "initial")
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	accessHash := fmt.Sprintf("it-access-%d", f.uniq)
	refreshHash := fmt.Sprintf("it-refresh-%d", f.uniq)
	f.seedToken(*agent, human, client1, accessHash, TokenTypeAccess)
	f.seedToken(*agent, human, client1, refreshHash, TokenTypeRefresh)
	initialCode := f.codeHash("initial")
	if f.codeUsed(initialCode) {
		t.Fatal("initial code must start unused")
	}

	if _, err := f.grantExisting(human, client2, 3, agent.PublicID, "transfer"); err != nil {
		t.Fatalf("transfer to client2: %v", err)
	}
	if !f.tokenRevoked(accessHash) || !f.tokenRevoked(refreshHash) {
		t.Fatal("old access/refresh tokens were not revoked by the transfer")
	}
	if !f.codeUsed(initialCode) {
		t.Fatal("old unredeemed authorization code was not invalidated by the transfer")
	}
	if got := f.binding(human.AccountID, client1); got != "" {
		t.Fatalf("old client binding = %q, want cleared", got)
	}
	if got := f.binding(human.AccountID, client2); got != agent.AccountID {
		t.Fatalf("new client binding = %q, want %q", got, agent.AccountID)
	}
	var unused int
	if err := f.db.QueryRowContext(f.ctx, `
select count(*) from oauth_authorization_codes where account_id = $1 and used_at is null`, agent.AccountID).Scan(&unused); err != nil {
		t.Fatalf("count unused codes: %v", err)
	}
	if unused != 1 {
		t.Fatalf("unused codes after transfer = %d, want only the new code", unused)
	}
	if err := f.st.RotateTokens(f.ctx, refreshHash, time.Now().UTC(), nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old refresh rotation err = %v, want ErrNotFound", err)
	}
	if err := f.st.ConsumeCodeAndSaveTokens(f.ctx, initialCode, time.Now().UTC(), nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old code exchange err = %v, want ErrNotFound", err)
	}
}

func TestEnsureAgentAndSaveGrantReassigningClientTerminatesDisplacedAgent(t *testing.T) {
	f := newOwnershipFixture(t)
	human := f.newHuman("displaced")
	clientA := f.newDCRClient("a")
	clientB := f.newDCRClient("b")

	agentA, err := f.grantNew(human, clientA, 3, f.newProvision("a"), "a-initial")
	if err != nil {
		t.Fatalf("create agentA: %v", err)
	}
	agentB, err := f.grantNew(human, clientB, 3, f.newProvision("b"), "b-initial")
	if err != nil {
		t.Fatalf("create agentB: %v", err)
	}
	tokenA := fmt.Sprintf("it-access-a-%d", f.uniq)
	tokenB := fmt.Sprintf("it-access-b-%d", f.uniq)
	f.seedToken(*agentA, human, clientA, tokenA, TokenTypeAccess)
	f.seedToken(*agentB, human, clientB, tokenB, TokenTypeAccess)

	// Client A switches to Agent B: Agent A is displaced and both old sessions
	// (A on client A, B on client B) must be terminated.
	if _, err := f.grantExisting(human, clientA, 3, agentB.PublicID, "switch"); err != nil {
		t.Fatalf("switch client A to agentB: %v", err)
	}
	if !f.tokenRevoked(tokenA) || !f.tokenRevoked(tokenB) {
		t.Fatal("displaced/old Agent sessions were not both revoked")
	}
	if !f.codeUsed(f.codeHash("a-initial")) || !f.codeUsed(f.codeHash("b-initial")) {
		t.Fatal("old Agent authorization codes were not both invalidated")
	}
	if got := f.binding(human.AccountID, clientB); got != "" {
		t.Fatalf("clientB binding = %q, want cleared", got)
	}
	if got := f.binding(human.AccountID, clientA); got != agentB.AccountID {
		t.Fatalf("clientA binding = %q, want %q", got, agentB.AccountID)
	}
	var bindings int
	if err := f.db.QueryRowContext(f.ctx, `
select count(*) from agent_client_bindings where agent_account_id = any($1::text[])`,
		[]string{agentA.AccountID, agentB.AccountID}).Scan(&bindings); err != nil {
		t.Fatalf("count affected bindings: %v", err)
	}
	if bindings != 1 {
		t.Fatalf("affected agent bindings = %d, want only the new binding", bindings)
	}
}

func TestEnsureAgentAndSaveGrantSameClientIsolatedPerHumanForDCRAndCIMD(t *testing.T) {
	for _, source := range []string{ClientSourceDCR, ClientSourceCIMD} {
		t.Run(source, func(t *testing.T) {
			f := newOwnershipFixture(t)
			humanA := f.newHuman("iso-a")
			humanB := f.newHuman("iso-b")
			client := f.newClientWithSource("shared-"+source, source)

			agentA, err := f.grantNew(humanA, client, 3, f.newProvision("iso-a"), "iso-a")
			if err != nil {
				t.Fatalf("humanA create: %v", err)
			}
			agentB, err := f.grantNew(humanB, client, 3, f.newProvision("iso-b"), "iso-b")
			if err != nil {
				t.Fatalf("humanB create: %v", err)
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

			// Same human re-authorizes by explicitly selecting their own Agent.
			againA, err := f.grantExisting(humanA, client, 3, agentA.PublicID, "iso-a-2")
			if err != nil || againA.AccountID != agentA.AccountID {
				t.Fatalf("humanA re-auth = %+v err=%v, want %q", againA, err, agentA.AccountID)
			}
			againB, err := f.grantExisting(humanB, client, 3, agentB.PublicID, "iso-b-2")
			if err != nil || againB.AccountID != agentB.AccountID {
				t.Fatalf("humanB re-auth = %+v err=%v, want %q", againB, err, agentB.AccountID)
			}
			if countA, _ := f.st.CountOwnedAgents(f.ctx, humanA.AccountID); countA != 1 {
				t.Fatalf("humanA owned count = %d, want 1", countA)
			}
			if countB, _ := f.st.CountOwnedAgents(f.ctx, humanB.AccountID); countB != 1 {
				t.Fatalf("humanB owned count = %d, want 1", countB)
			}
			if got := f.binding(humanA.AccountID, client); got != agentA.AccountID {
				t.Fatalf("humanA binding after re-auth = %q, want %q", got, agentA.AccountID)
			}
			if got := f.binding(humanB.AccountID, client); got != agentB.AccountID {
				t.Fatalf("humanB binding after re-auth = %q, want %q", got, agentB.AccountID)
			}
		})
	}
}

func TestEnsureAgentAndSaveGrantGrandfathersOverQuotaSelection(t *testing.T) {
	f := newOwnershipFixture(t)
	human := f.newHuman("grandfathered")
	seeded := make([]Account, 0, 4)
	for i := 0; i < 4; i++ {
		seeded = append(seeded, f.seedOwnedAgentAccount(human, fmt.Sprintf("existing%d", i)))
	}
	client := f.newDCRClient("over")
	if _, err := f.grantNew(human, client, 3, f.newProvision("new"), "over"); !errors.Is(err, ErrAgentQuotaExceeded) {
		t.Fatalf("new create over quota err = %v, want ErrAgentQuotaExceeded", err)
	}
	if count, _ := f.st.CountOwnedAgents(f.ctx, human.AccountID); count != 4 {
		t.Fatalf("grandfathered owned count = %d, want 4", count)
	}
	// Existing over-quota owners can still explicitly select an owned Agent.
	selected, err := f.grantExisting(human, client, 3, seeded[2].PublicID, "select-existing")
	if err != nil {
		t.Fatalf("select owned agent over quota: %v", err)
	}
	if selected.AccountID != seeded[2].AccountID {
		t.Fatalf("selected = %q, want %q", selected.AccountID, seeded[2].AccountID)
	}
	if got := f.binding(human.AccountID, client); got != seeded[2].AccountID {
		t.Fatalf("binding = %q, want %q", got, seeded[2].AccountID)
	}
}

func TestEnsureAgentAndSaveGrantConcurrentSameAgentSelectionSerializes(t *testing.T) {
	f := newOwnershipFixture(t)
	human := f.newHuman("same-agent")
	client1 := f.newDCRClient("same-1")
	client2 := f.newDCRClient("same-2")
	agent, err := f.grantNew(human, client1, 3, f.newProvision("agent"), "seed")
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, client := range []string{client1, client2} {
		wg.Add(1)
		go func(index int, clientID string) {
			defer wg.Done()
			_, errs[index] = f.grantExisting(human, clientID, 3, agent.PublicID, fmt.Sprintf("select-%d", index))
		}(i, client)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent selection %d err: %v", i, err)
		}
	}
	var bindings, unusedCodes int
	if err := f.db.QueryRowContext(f.ctx, `
select count(*) from agent_client_bindings where agent_account_id = $1`, agent.AccountID).Scan(&bindings); err != nil {
		t.Fatalf("count agent bindings: %v", err)
	}
	if bindings != 1 {
		t.Fatalf("agent bindings after concurrent selections = %d, want 1", bindings)
	}
	if err := f.db.QueryRowContext(f.ctx, `
select count(*) from oauth_authorization_codes where account_id = $1 and used_at is null`, agent.AccountID).Scan(&unusedCodes); err != nil {
		t.Fatalf("count unused codes: %v", err)
	}
	if unusedCodes != 1 {
		t.Fatalf("unused codes after concurrent selections = %d, want only the last grant", unusedCodes)
	}
}

func TestAgentClientBindingsUniqueIndexRejectsSecondClient(t *testing.T) {
	f := newOwnershipFixture(t)
	human := f.newHuman("unique")
	client1 := f.newDCRClient("unique-1")
	client2 := f.newDCRClient("unique-2")
	agent, err := f.grantNew(human, client1, 3, f.newProvision("unique"), "unique")
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if _, err := f.db.ExecContext(f.ctx, `
insert into agent_client_bindings (owner_account_id, client_id, agent_account_id) values ($1, $2, $3)`,
		human.AccountID, client2, agent.AccountID); err == nil {
		t.Fatal("unique index allowed a second active client binding for one Agent")
	}
}
