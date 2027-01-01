package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/config"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

// fakeStore is the in-memory Store used by the OAuth handler tests.
type fakeStore struct {
	mu          sync.Mutex
	clients     map[string]*store.Client
	credentials map[string]*store.Credential
	accounts    map[string]*store.Account
	codes       map[string]*store.AuthorizationCode
	tokens      map[string]*store.Token
	consents    map[string]store.Consent
	identities  map[string]*store.Identity
	avatars     map[string]string
	agentOwners map[string]string            // agent account id -> owner account id
	bindings    map[string]map[string]string // owner account id -> client id -> agent account id
	// Paid Agent seat entitlements and suspension state (migration 055).
	entitlements   map[string]*store.AgentOwnerEntitlement // owner internal id -> row
	agentCreated   map[string]time.Time                    // agent internal id -> agent_owners.created_at
	agentSuspended map[string]*time.Time                   // agent internal id -> suspended_at
	// Agent-provisioning call counters used to prove the mail-only human
	// authorize flow never touches Agent lookup/quota/provisioning.
	findAgentForClientCalls  int
	listOwnedAgentsCalls     int
	countOwnedAgentsCalls    int
	effectiveAgentLimitCalls int
	ensureAgentGrantCalls    int
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		clients:        map[string]*store.Client{},
		credentials:    map[string]*store.Credential{},
		accounts:       map[string]*store.Account{},
		codes:          map[string]*store.AuthorizationCode{},
		tokens:         map[string]*store.Token{},
		consents:       map[string]store.Consent{},
		identities:     map[string]*store.Identity{},
		avatars:        map[string]string{},
		agentOwners:    map[string]string{},
		bindings:       map[string]map[string]string{},
		entitlements:   map[string]*store.AgentOwnerEntitlement{},
		agentCreated:   map[string]time.Time{},
		agentSuspended: map[string]*time.Time{},
	}
}

func (f *fakeStore) Ping(context.Context) error { return nil }

func (f *fakeStore) FindClient(_ context.Context, clientID string) (*store.Client, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	client, ok := f.clients[clientID]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *client
	return &copied, nil
}

func (f *fakeStore) CreateClient(_ context.Context, client store.Client) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.clients[client.ClientID]; exists {
		return fmt.Errorf("client %q already exists", client.ClientID)
	}
	if client.Source != store.ClientSourceAgent {
		client.AccountID = ""
	}
	copied := cloneClient(client)
	f.clients[client.ClientID] = &copied
	return nil
}

func (f *fakeStore) UpsertClientMetadata(_ context.Context, client store.Client) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if existing, ok := f.clients[client.ClientID]; ok {
		if existing.Source != store.ClientSourceCIMD {
			return fmt.Errorf("client %q already exists with source %q", client.ClientID, existing.Source)
		}
	}
	// Mirror the SQL upsert: CIMD metadata refreshes and the global account_id
	// stays NULL; per-owner bindings live separately in agent_client_bindings.
	client.AccountID = ""
	copied := cloneClient(client)
	f.clients[client.ClientID] = &copied
	return nil
}

func (f *fakeStore) EnsureAgentClient(_ context.Context, credential store.Credential) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.clients[credential.ClientID]; exists {
		return nil
	}
	client := store.Client{
		ClientID:                credential.ClientID,
		AccountID:               credential.AccountID,
		GrantTypes:              []string{"client_credentials"},
		Scopes:                  credential.Scopes,
		TokenEndpointAuthMethod: store.AuthMethodClientSecretPost,
		Source:                  store.ClientSourceAgent,
	}
	if account, ok := f.accounts[credential.AccountID]; ok {
		client.ClientName = account.DisplayName
	}
	f.clients[credential.ClientID] = &client
	return nil
}

func (f *fakeStore) FindCredential(_ context.Context, clientID string) (*store.Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	credential, ok := f.credentials[clientID]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *credential
	return &copied, nil
}

func (f *fakeStore) FindAccount(_ context.Context, accountID string) (*store.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	account, ok := f.accounts[accountID]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *account
	return &copied, nil
}

func (f *fakeStore) FindHumanAccountByPublicID(_ context.Context, publicID string) (*store.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, account := range f.accounts {
		if account.PublicID == publicID && account.AccountTypeDB != 2 {
			copied := *account
			return &copied, nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *fakeStore) FindAgentByEmail(_ context.Context, email string) (*store.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.findAgentByEmailLocked(email)
}

func (f *fakeStore) findAgentByEmailLocked(email string) (*store.Account, error) {
	normalized := strings.ToLower(strings.TrimSpace(email))
	for _, account := range f.accounts {
		if account.AccountTypeDB == 2 && strings.EqualFold(account.Email, normalized) {
			copied := *account
			return &copied, nil
		}
	}
	return nil, store.ErrNotFound
}

// boundAgentFor returns the per-owner DCR/CIMD binding for (owner, client).
func (f *fakeStore) boundAgentFor(ownerAccountID, clientID string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if byClient, ok := f.bindings[ownerAccountID]; ok {
		return byClient[clientID]
	}
	return ""
}

func (f *fakeStore) FindAgentForClient(_ context.Context, ownerAccountID, clientID string) (*store.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.findAgentForClientCalls++
	if byClient, ok := f.bindings[ownerAccountID]; ok {
		if agentID := byClient[clientID]; agentID != "" {
			if account, ok := f.accounts[agentID]; ok && account.AccountTypeDB == 2 && f.agentOwners[agentID] == ownerAccountID {
				copied := *account
				return &copied, nil
			}
		}
	}
	var earliest *store.Consent
	for key, consent := range f.consents {
		if consent.ClientID != clientID {
			continue
		}
		if account, ok := f.accounts[consent.AccountID]; !ok || account.AccountTypeDB != 2 {
			continue
		}
		if f.agentOwners[consent.AccountID] != ownerAccountID {
			continue
		}
		if earliest == nil || consent.AccountID < earliest.AccountID {
			copy := f.consents[key]
			earliest = &copy
		}
	}
	if earliest == nil {
		return nil, store.ErrNotFound
	}
	account := f.accounts[earliest.AccountID]
	copied := *account
	return &copied, nil
}

func (f *fakeStore) ListOwnedAgents(_ context.Context, ownerAccountID string) ([]store.OwnedAgent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listOwnedAgentsCalls++
	var out []store.OwnedAgent
	for agentID, ownerID := range f.agentOwners {
		if ownerID != ownerAccountID {
			continue
		}
		account, ok := f.accounts[agentID]
		if !ok || account.AccountTypeDB != 2 {
			continue
		}
		out = append(out, store.OwnedAgent{Account: *account, Suspended: f.agentSuspended[agentID] != nil})
	}
	sort.Slice(out, func(i, j int) bool {
		ti, tj := f.agentCreated[out[i].AccountID], f.agentCreated[out[j].AccountID]
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return out[i].AccountID < out[j].AccountID
	})
	return out, nil
}

func (f *fakeStore) CountOwnedAgents(_ context.Context, ownerAccountID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.countOwnedAgentsCalls++
	count := 0
	for agentID, ownerID := range f.agentOwners {
		if ownerID == ownerAccountID {
			if account, ok := f.accounts[agentID]; ok && account.AccountTypeDB == 2 {
				count++
			}
		}
	}
	return count, nil
}

func (f *fakeStore) agentsOwnedBy(ownerAccountID string) []store.Account {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.Account
	for agentID, ownerID := range f.agentOwners {
		if ownerID != ownerAccountID {
			continue
		}
		if account, ok := f.accounts[agentID]; ok && account.AccountTypeDB == 2 {
			out = append(out, *account)
		}
	}
	return out
}

func (f *fakeStore) EnsureAgentAndSaveGrant(_ context.Context, human store.Account, clientID string, freeQuota int, now time.Time, selection store.AgentSelection, provision store.AgentProvision, code store.AuthorizationCode, consent store.Consent) (*store.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureAgentGrantCalls++
	client := f.clients[clientID]
	var agent *store.Account
	if client != nil && client.Source == store.ClientSourceAgent {
		// Legacy pre-provisioned clients keep the global oauth_clients.account_id
		// binding (falling back to the same-email paired Agent).
		if client.AccountID != "" {
			if account, ok := f.accounts[client.AccountID]; ok && account.AccountTypeDB == 2 {
				copied := *account
				agent = &copied
			}
		}
		if agent == nil {
			found, err := f.findAgentByEmailLocked(human.Email)
			if err != nil {
				return nil, fmt.Errorf("agent not found: %w", err)
			}
			agent = found
			client.AccountID = found.AccountID
		}
	} else {
		// DCR/CIMD require an explicit selection by the current owner; never
		// reuse an old binding or legacy consent implicitly.
		switch {
		case selection.CreateNew:
			if selection.AgentPublicID != "" {
				return nil, fmt.Errorf("agent selection is ambiguous")
			}
			if provision.AccountID == "" || provision.PublicID == "" {
				return nil, fmt.Errorf("agent provision ids are required")
			}
			limit := store.EffectiveAgentQuota(freeQuota, f.entitlements[human.AccountID], now)
			owned := 0
			for agentID, ownerID := range f.agentOwners {
				if ownerID == human.AccountID {
					if account, ok := f.accounts[agentID]; ok && account.AccountTypeDB == 2 {
						owned++
					}
				}
			}
			if owned >= limit {
				return nil, store.ErrAgentQuotaExceeded
			}
			created := store.Account{
				AccountID:     provision.AccountID,
				PublicID:      provision.PublicID,
				DisplayName:   provision.DisplayName,
				AccountTypeDB: 2,
			}
			f.accounts[created.AccountID] = &created
			f.agentOwners[created.AccountID] = human.AccountID
			f.agentCreated[created.AccountID] = now
			agent = &created
		case selection.AgentPublicID != "":
			for accountID, account := range f.accounts {
				if account.AccountTypeDB == 2 && account.PublicID == selection.AgentPublicID && f.agentOwners[accountID] == human.AccountID {
					copied := *account
					agent = &copied
					break
				}
			}
			if agent == nil {
				return nil, store.ErrAgentNotOwned
			}
		default:
			return nil, store.ErrAgentSelectionRequired
		}
	}
	if f.agentOwners[agent.AccountID] != "" && f.agentSuspended[agent.AccountID] != nil {
		return nil, store.ErrAgentSuspended
	}
	bindingOwner := human.AccountID
	if client != nil && client.Source == store.ClientSourceAgent {
		bindingOwner = f.agentOwners[agent.AccountID]
	}
	displaced := ""
	if bindingOwner != "" {
		if byClient, ok := f.bindings[bindingOwner]; ok {
			displaced = byClient[clientID]
		}
	}
	if displaced != "" && displaced != agent.AccountID {
		f.clearAgentOAuthSessionLocked(displaced, now)
	}
	f.clearAgentOAuthSessionLocked(agent.AccountID, now)
	if bindingOwner != "" {
		if f.bindings[bindingOwner] == nil {
			f.bindings[bindingOwner] = map[string]string{}
		}
		f.bindings[bindingOwner][clientID] = agent.AccountID
	}
	copied := *agent
	code.AccountID = copied.AccountID
	code.ActAccountID = human.AccountID
	f.codes[code.CodeHash] = &code
	consent.AccountID = copied.AccountID
	consent.ActAccountID = human.AccountID
	f.consents[consent.AccountID+"|"+consent.ClientID] = consent
	return &copied, nil
}

// clearAgentOAuthSessionLocked revokes every fake token/code for one Agent and
// removes its previous client bindings and consents, mirroring the Postgres
// grant transaction's single-active-session transfer.
func (f *fakeStore) clearAgentOAuthSessionLocked(agentAccountID string, now time.Time) {
	for _, token := range f.tokens {
		if token.AccountID == agentAccountID && token.RevokedAt == nil {
			at := now
			token.RevokedAt = &at
		}
	}
	for _, code := range f.codes {
		if code.AccountID == agentAccountID && code.UsedAt == nil {
			at := now
			code.UsedAt = &at
		}
	}
	for _, byClient := range f.bindings {
		for clientID, agentID := range byClient {
			if agentID == agentAccountID {
				delete(byClient, clientID)
			}
		}
	}
	for key, consent := range f.consents {
		if consent.AccountID == agentAccountID {
			delete(f.consents, key)
		}
	}
}

// SaveHumanAuthorizationGrant mirrors the Postgres transaction for mail-only
// human grants: it only records the code and the human-keyed consent and never
// provisions or mutates any Agent row.
func (f *fakeStore) SaveHumanAuthorizationGrant(_ context.Context, human store.Account, code store.AuthorizationCode, consent store.Consent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	account, ok := f.accounts[human.AccountID]
	if !ok || account.AccountTypeDB == 2 {
		return store.ErrNotFound
	}
	code.AccountID = human.AccountID
	code.ActAccountID = ""
	f.codes[code.CodeHash] = &code
	consent.AccountID = human.AccountID
	consent.ActAccountID = ""
	f.consents[consent.AccountID+"|"+consent.ClientID] = consent
	return nil
}

func (f *fakeStore) SetAvatarURLIfEmpty(_ context.Context, accountID, avatarURL string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.avatars[accountID] == "" {
		f.avatars[accountID] = avatarURL
	}
	return nil
}

func (f *fakeStore) FindIdentity(_ context.Context, provider, subject string) (*store.Identity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	identity, ok := f.identities[provider+"|"+subject]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *identity
	return &copied, nil
}

func (f *fakeStore) BindIdentity(_ context.Context, identity store.Identity) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := identity.Provider + "|" + identity.Subject
	if _, exists := f.identities[key]; exists {
		return store.ErrConflict
	}
	for _, existing := range f.identities {
		if existing.Provider == identity.Provider && existing.AccountID == identity.AccountID {
			return store.ErrConflict
		}
	}
	copied := identity
	f.identities[key] = &copied
	return nil
}

func (f *fakeStore) TouchIdentity(_ context.Context, provider, subject, email string, emailVerified bool, picture string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	identity, ok := f.identities[provider+"|"+subject]
	if !ok {
		return store.ErrNotFound
	}
	identity.Email = email
	identity.EmailVerified = emailVerified
	identity.Picture = picture
	identity.LastLoginAt = &at
	return nil
}

func (f *fakeStore) unusedSaveAuthorizationCode(_ context.Context, code store.AuthorizationCode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.codes[code.CodeHash] = &code
	return nil
}

func (f *fakeStore) FindAuthorizationCode(_ context.Context, codeHash string) (*store.AuthorizationCode, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	code, ok := f.codes[codeHash]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *code
	return &copied, nil
}

func (f *fakeStore) ConsumeCodeAndSaveTokens(_ context.Context, codeHash string, now time.Time, tokens []store.Token) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	code, ok := f.codes[codeHash]
	if !ok || code.UsedAt != nil || !now.Before(code.ExpiresAt) {
		return store.ErrNotFound
	}
	code.UsedAt = &now
	for _, item := range tokens {
		copied := item
		f.tokens[item.TokenHash] = &copied
	}
	return nil
}

func (f *fakeStore) SaveToken(_ context.Context, token store.Token) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	copied := token
	f.tokens[token.TokenHash] = &copied
	return nil
}

func (f *fakeStore) FindToken(_ context.Context, tokenHash string) (*store.Token, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	found, ok := f.tokens[tokenHash]
	if !ok {
		return nil, store.ErrNotFound
	}
	copied := *found
	return &copied, nil
}

func (f *fakeStore) RotateTokens(_ context.Context, oldRefreshHash string, now time.Time, tokens []store.Token) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	old, ok := f.tokens[oldRefreshHash]
	if !ok || old.RevokedAt != nil || !now.Before(old.ExpiresAt) {
		return store.ErrNotFound
	}
	old.RevokedAt = &now
	if len(tokens) > 0 {
		old.ReplacedByHash = tokens[0].TokenHash
	}
	for _, item := range tokens {
		copied := item
		f.tokens[item.TokenHash] = &copied
	}
	return nil
}

func (f *fakeStore) RevokeToken(_ context.Context, tokenHash string, now time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	found, ok := f.tokens[tokenHash]
	if !ok || found.RevokedAt != nil {
		return false, nil
	}
	found.RevokedAt = &now
	return true, nil
}

const (
	testClientID    = "agt_AAAAAAAAAAAAAAAAAAAAAA"
	testAccountID   = "1001"
	testSecret      = "agts_test_secret"
	testPassword    = "correct-horse"
	testRedirectURI = "https://client.example/callback"
)

type testEnv struct {
	server         *Server
	store          *fakeStore
	tokens         *token.HMACTokenManager
	cfg            config.Config
	humanAccountID string
	humanPublicID  string
	humanToken     string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	secretHash, err := bcrypt.GenerateFromPassword([]byte(testSecret), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt secret: %v", err)
	}
	fake := newFakeStore()
	account := &store.Account{
		AccountID:     testAccountID,
		PublicID:      testClientID,
		Email:         "agent@example.test",
		DisplayName:   "Test Agent",
		AccountTypeDB: 2,
		EmailVerified: true,
	}
	fake.accounts[testAccountID] = account
	fake.credentials[testClientID] = &store.Credential{
		ClientID:   testClientID,
		AccountID:  testAccountID,
		SecretHash: string(secretHash),
		Scopes:     "mcp:message.read mcp:message.write mcp:group.read mcp:contact.read",
	}
	fake.clients[testClientID] = &store.Client{
		ClientID:                testClientID,
		AccountID:               testAccountID,
		ClientName:              "Test Agent",
		RedirectURIs:            []string{testRedirectURI},
		GrantTypes:              []string{"client_credentials", "authorization_code", "refresh_token"},
		Scopes:                  "mcp:message.read mcp:message.write mcp:group.read mcp:contact.read",
		TokenEndpointAuthMethod: store.AuthMethodClientSecretBasic,
		Source:                  store.ClientSourceAgent,
	}
	// The human and the agent share the same email (1 human + 1 agent), so the
	// pre-provisioned test client can be authorized by the human and the agent is
	// reused instead of auto-created.
	humanAccountID := "9001"
	humanPublicID := "hum_AAAAAAAAAAAAAAAAAAAAAA"
	fake.accounts[humanAccountID] = &store.Account{
		AccountID:     humanAccountID,
		PublicID:      humanPublicID,
		Email:         "agent@example.test",
		DisplayName:   "Test Human",
		AccountTypeDB: 1,
		EmailVerified: true,
	}

	cfg := config.Config{
		Name:                  "oauth",
		Host:                  "127.0.0.1",
		Port:                  8089,
		DataSource:            "postgres://test",
		IssuerURL:             "https://issuer.example",
		ResourceURL:           "https://mcp.example",
		WebBaseURL:            "https://agtim.io",
		AccessTokenTTL:        3600,
		RefreshTokenTTL:       86400,
		AuthCodeTTL:           300,
		TokenAuth:             appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
		IdentityInternalToken: testInternalToken,
	}
	tokens := token.NewHMACTokenManager(cfg.TokenAuth.AccessSecret, time.Hour)
	humanToken, _, err := tokens.IssueForAccount(humanAccountID, humanPublicID, "agent@example.test", "human", "oauth-test", "127.0.0.1")
	if err != nil {
		t.Fatalf("issue human token: %v", err)
	}
	return &testEnv{
		server:         New(cfg, fake, tokens, log.New(io.Discard, "", 0)),
		store:          fake,
		tokens:         tokens,
		cfg:            cfg,
		humanAccountID: humanAccountID,
		humanPublicID:  humanPublicID,
		humanToken:     humanToken,
	}
}

// addHumanSession switches the logged-in human to a fresh account.
func (e *testEnv) addHumanSession(t *testing.T, accountID, publicID, email string) {
	t.Helper()
	e.store.mu.Lock()
	e.store.accounts[accountID] = &store.Account{
		AccountID: accountID, PublicID: publicID, Email: email,
		DisplayName: "Human", AccountTypeDB: 1, EmailVerified: true,
	}
	e.store.mu.Unlock()
	raw, _, err := e.tokens.IssueForAccount(accountID, publicID, email, "human", "oauth-test", "127.0.0.1")
	if err != nil {
		t.Fatalf("issue human token: %v", err)
	}
	e.humanAccountID = accountID
	e.humanPublicID = publicID
	e.humanToken = raw
}

// agentsByEmail returns the seeded/provisioned agent accounts for email.
func (e *testEnv) agentsByEmail(email string) []store.Account {
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	normalized := strings.ToLower(strings.TrimSpace(email))
	var out []store.Account
	for _, account := range e.store.accounts {
		if account.AccountTypeDB == 2 && strings.EqualFold(account.Email, normalized) {
			out = append(out, *account)
		}
	}
	return out
}

// agentsOwnedBy returns the Agent accounts explicitly owned by ownerAccountID.
func (e *testEnv) agentsOwnedBy(ownerAccountID string) []store.Account {
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	var out []store.Account
	for agentID, ownerID := range e.store.agentOwners {
		if ownerID != ownerAccountID {
			continue
		}
		if account, ok := e.store.accounts[agentID]; ok && account.AccountTypeDB == 2 {
			out = append(out, *account)
		}
	}
	return out
}

// addPublicClient seeds a DCR-style public client (no account binding).
func (e *testEnv) addPublicClient(t *testing.T, clientID string) {
	t.Helper()
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	e.store.clients[clientID] = &store.Client{
		ClientID:                clientID,
		ClientName:              "Public MCP Client",
		RedirectURIs:            []string{testRedirectURI},
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		Scopes:                  "mcp:message.read mcp:message.write",
		TokenEndpointAuthMethod: store.AuthMethodNone,
		Source:                  store.ClientSourceDCR,
	}
}

// exchangeCodeFor exchanges a code for any client (including DCR/CIMD public
// clients, where secret is empty).
func (e *testEnv) exchangeCodeFor(t *testing.T, clientID, secret, code, verifier string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {testRedirectURI},
		"code_verifier": {verifier},
	}
	if secret != "" {
		form.Set("client_secret", secret)
	}
	return e.tokenRequest(t, form, false)
}

func (e *testEnv) tokenRequest(t *testing.T, form url.Values, basic bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/c/auth/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basic {
		req.SetBasicAuth(url.QueryEscape(testClientID), url.QueryEscape(testSecret))
	}
	rec := httptest.NewRecorder()
	e.server.Handler(nil).ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) clientCredentialsForm() url.Values {
	return url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {testClientID},
		"client_secret": {testSecret},
	}
}

func decodeJSONResponse(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return payload
}

func TestClientCredentialsIssuesAgentToken(t *testing.T) {
	env := newTestEnv(t)
	form := env.clientCredentialsForm()
	form.Set("scope", "mcp:message.read")
	rec := env.tokenRequest(t, form, true)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	body := decodeJSONResponse(t, rec)
	if body["token_type"] != "Bearer" || body["expires_in"].(float64) != 3600 {
		t.Fatalf("unexpected token response: %+v", body)
	}
	accessToken, _ := body["access_token"].(string)
	claims, err := env.tokens.Validate(accessToken)
	if err != nil {
		t.Fatalf("validate access token: %v", err)
	}
	if claims.UserID != testClientID || claims.ClientID != testClientID {
		t.Fatalf("sub/client_id = %q/%q", claims.UserID, claims.ClientID)
	}
	if claims.Kind() != "agent" || claims.Audience != "https://mcp.example" || claims.Scope != "mcp:message.read" {
		t.Fatalf("claims = %+v", claims)
	}
	if _, ok := env.store.tokens[hashOpaqueToken(accessToken)]; !ok {
		t.Fatal("access token hash was not persisted")
	}
	if body["refresh_token"] != nil {
		t.Fatal("client_credentials must not issue a refresh token")
	}
}

func TestClientCredentialsProvisionsMissingAgentClient(t *testing.T) {
	env := newTestEnv(t)
	// Simulate an Agent credential created while registration only wrote
	// agent_credentials (the bug): no oauth_clients row exists yet.
	delete(env.store.clients, testClientID)

	rec := env.tokenRequest(t, env.clientCredentialsForm(), false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s; a missing Agent client must be provisioned instead of failing the token FK", rec.Code, rec.Body.String())
	}
	client, ok := env.store.clients[testClientID]
	if !ok {
		t.Fatal("client_credentials did not provision the missing oauth_clients row")
	}
	if client.Source != store.ClientSourceAgent || client.TokenEndpointAuthMethod != store.AuthMethodClientSecretPost {
		t.Fatalf("provisioned client = %+v, want source=agent auth=client_secret_post", client)
	}
	if client.Scopes != env.store.credentials[testClientID].Scopes {
		t.Fatalf("provisioned scopes = %q", client.Scopes)
	}
}

func TestClientCredentialsSupportsClientSecretPost(t *testing.T) {
	env := newTestEnv(t)
	rec := env.tokenRequest(t, env.clientCredentialsForm(), false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestClientCredentialsRejectsWrongSecretAndUnverifiedAgent(t *testing.T) {
	env := newTestEnv(t)

	wrong := env.clientCredentialsForm()
	wrong.Set("client_secret", "agts_wrong")
	rec := env.tokenRequest(t, wrong, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong secret status = %d", rec.Code)
	}
	if decodeJSONResponse(t, rec)["error"] != "invalid_client" {
		t.Fatalf("wrong secret error = %s", rec.Body.String())
	}
	if len(env.store.tokens) != 0 {
		t.Fatal("a failed client_credentials request must not persist a token")
	}

	unverified := newTestEnv(t)
	unverified.store.accounts[testAccountID].EmailVerified = false
	rec = unverified.tokenRequest(t, unverified.clientCredentialsForm(), false)
	if rec.Code != http.StatusBadRequest || decodeJSONResponse(t, rec)["error"] != "unauthorized_client" {
		t.Fatalf("unverified agent response = %d %s", rec.Code, rec.Body.String())
	}

	unknown := env.clientCredentialsForm()
	unknown.Set("client_id", "agt_BBBBBBBBBBBBBBBBBBBBBB")
	rec = env.tokenRequest(t, unknown, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown client status = %d", rec.Code)
	}
}

func TestClientCredentialsAllowsOwnedAgentWithUnverifiedOptionalEmail(t *testing.T) {
	env := newTestEnv(t)
	agent := env.store.accounts[testAccountID]
	agent.Email = "owned-agent@example.test"
	agent.EmailVerified = false
	env.store.agentOwners[testAccountID] = "owner-1"

	rec := env.tokenRequest(t, env.clientCredentialsForm(), false)
	if rec.Code != http.StatusOK {
		t.Fatalf("owned agent with optional unverified email = %d %s", rec.Code, rec.Body.String())
	}
}

func TestClientCredentialsRejectsScopeOutsideGrant(t *testing.T) {
	env := newTestEnv(t)
	form := env.clientCredentialsForm()
	form.Set("scope", "mcp:message.read mcp:agent.manage")
	rec := env.tokenRequest(t, form, false)
	if rec.Code != http.StatusBadRequest || decodeJSONResponse(t, rec)["error"] != "invalid_scope" {
		t.Fatalf("scope response = %d %s", rec.Code, rec.Body.String())
	}
	if len(env.store.tokens) != 0 {
		t.Fatal("scope rejection must not persist a token")
	}
}

func TestUnsupportedGrantType(t *testing.T) {
	env := newTestEnv(t)
	form := env.clientCredentialsForm()
	form.Set("grant_type", "password")
	rec := env.tokenRequest(t, form, false)
	if rec.Code != http.StatusBadRequest || decodeJSONResponse(t, rec)["error"] != "unsupported_grant_type" {
		t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
	}
}

const testVerifier = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"

func testChallenge(t *testing.T) string {
	t.Helper()
	sum := sha256.Sum256([]byte(testVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func authorizeQuery(challenge string) url.Values {
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {testClientID},
		"redirect_uri":          {testRedirectURI},
		"scope":                 {"mcp:message.read"},
		"state":                 {"state-123"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
}

func (e *testEnv) sessionCookie() *http.Cookie {
	return &http.Cookie{Name: gatewayauth.HumanSessionCookieName, Value: e.humanToken}
}

func (e *testEnv) authorizeGET(t *testing.T, query url.Values) *httptest.ResponseRecorder {
	t.Helper()
	return e.authorizeGETWithSession(t, query, true)
}

func (e *testEnv) authorizeGETAnon(t *testing.T, query url.Values) *httptest.ResponseRecorder {
	t.Helper()
	return e.authorizeGETWithSession(t, query, false)
}

func (e *testEnv) authorizeGETWithSession(t *testing.T, query url.Values, withSession bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/c/auth/oauth/authorize?"+query.Encode(), nil)
	if withSession {
		req.AddCookie(e.sessionCookie())
	}
	rec := httptest.NewRecorder()
	e.server.Handler(nil).ServeHTTP(rec, req)
	return rec
}

var consentTokenPattern = regexp.MustCompile(`name="consent_token" value="([^"]+)"`)

// consentTokenFor renders the consent page and extracts the hidden CSRF token.
func (e *testEnv) consentTokenFor(t *testing.T, query url.Values) string {
	t.Helper()
	page := e.authorizeGET(t, query)
	if page.Code != http.StatusOK {
		t.Fatalf("authorize page = %d body=%s", page.Code, page.Body.String())
	}
	match := consentTokenPattern.FindStringSubmatch(page.Body.String())
	if len(match) != 2 {
		t.Fatalf("consent token missing from page: %s", page.Body.String())
	}
	return match[1]
}

// authorizePOST submits the consent form as the logged-in human. It fetches a
// fresh CSRF token unless the caller supplied one (CSRF tests use the raw form).
func (e *testEnv) authorizePOST(t *testing.T, query, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	if form.Get("consent_token") == "" {
		form.Set("consent_token", e.consentTokenFor(t, query))
	}
	return e.authorizePOSTWithSession(t, query, form, true)
}

func (e *testEnv) authorizePOSTRaw(t *testing.T, query, form url.Values, withSession bool) *httptest.ResponseRecorder {
	t.Helper()
	return e.authorizePOSTWithSession(t, query, form, withSession)
}

func (e *testEnv) authorizePOSTWithSession(t *testing.T, query, form url.Values, withSession bool) *httptest.ResponseRecorder {
	t.Helper()
	// POST /oauth/authorize carries its parameters in the form body.
	for key, values := range query {
		for _, value := range values {
			form.Add(key, value)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/c/auth/oauth/authorize", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if withSession {
		req.AddCookie(e.sessionCookie())
	}
	rec := httptest.NewRecorder()
	e.server.Handler(nil).ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) issueCode(t *testing.T) (code string, state string) {
	t.Helper()
	challenge := testChallenge(t)
	rec := e.authorizePOST(t, authorizeQuery(challenge), url.Values{
		"consent": {"approve"},
	})
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize POST status = %d body=%s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	if location.Query().Get("state") != "state-123" {
		t.Fatalf("state missing from redirect: %s", location)
	}
	return location.Query().Get("code"), location.Query().Get("state")
}

func (e *testEnv) exchangeCode(t *testing.T, code, verifier string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {testClientID},
		"client_secret": {testSecret},
		"code":          {code},
		"redirect_uri":  {testRedirectURI},
		"code_verifier": {verifier},
	}
	return e.tokenRequest(t, form, false)
}

func TestAuthorizePageCSPAllowsClientRedirectAfterPost(t *testing.T) {
	env := newTestEnv(t)
	query := authorizeQuery(testChallenge(t))
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK {
		t.Fatalf("authorize page = %d body=%s", page.Code, page.Body.String())
	}
	csp := page.Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "form-action") {
		t.Fatalf("CSP must not contain form-action (Chromium blocks cross-origin redirect after consent POST): %q", csp)
	}
	for _, directive := range []string{"default-src 'none'", "style-src 'unsafe-inline'", "base-uri 'none'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, directive) {
			t.Fatalf("CSP missing %q: %q", directive, csp)
		}
	}
	rec := env.authorizePOST(t, query, url.Values{"consent": {"approve"}})
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize POST status = %d body=%s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	if location.Scheme != "https" || location.Host != "client.example" || location.Path != "/callback" {
		t.Fatalf("redirect must go to the validated client callback, got %s", location)
	}
	if location.Query().Get("code") == "" || location.Query().Get("state") != "state-123" {
		t.Fatalf("redirect missing code/state: %s", location)
	}
}

func TestAuthorizationCodePKCEFlow(t *testing.T) {
	env := newTestEnv(t)

	page := env.authorizeGET(t, authorizeQuery(testChallenge(t)))
	if page.Code != http.StatusOK {
		t.Fatalf("authorize page = %d %s", page.Code, page.Body.String())
	}
	pageBody := page.Body.String()
	if !strings.Contains(pageBody, "Test Agent") || !strings.Contains(pageBody, "agent@example.test") {
		t.Fatalf("authorize page missing client/human: %s", pageBody)
	}
	if strings.Contains(pageBody, `type="password"`) || strings.Contains(pageBody, `name="password"`) {
		t.Fatalf("authorize page must not contain a password field: %s", pageBody)
	}

	code, _ := env.issueCode(t)
	if code == "" {
		t.Fatal("authorization code missing from redirect")
	}
	consent, ok := env.store.consents[testAccountID+"|"+testClientID]
	if !ok || consent.ActAccountID != env.humanAccountID {
		t.Fatalf("consent = %+v ok=%v", consent, ok)
	}

	// A wrong verifier must not burn the code.
	wrong := env.exchangeCode(t, code, strings.Repeat("x", 50))
	if wrong.Code != http.StatusBadRequest || decodeJSONResponse(t, wrong)["error"] != "invalid_grant" {
		t.Fatalf("wrong verifier response = %d %s", wrong.Code, wrong.Body.String())
	}
	if env.store.codes[hashOpaqueToken(code)].UsedAt != nil {
		t.Fatal("failed PKCE verification must not consume the code")
	}

	rec := env.exchangeCode(t, code, testVerifier)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeJSONResponse(t, rec)
	if body["refresh_token"] == nil || body["access_token"] == nil {
		t.Fatalf("exchange response = %+v", body)
	}
	claims, err := env.tokens.Validate(body["access_token"].(string))
	if err != nil || claims.Scope != "mcp:message.read" {
		t.Fatalf("access claims = %+v err=%v", claims, err)
	}
	if claims.UserID != testClientID || claims.Kind() != "agent" || claims.ActSubject != env.humanPublicID {
		t.Fatalf("access claims sub/typ/act = %q/%q/%q", claims.UserID, claims.Kind(), claims.ActSubject)
	}

	// One-time code: a second exchange is invalid_grant.
	replay := env.exchangeCode(t, code, testVerifier)
	if replay.Code != http.StatusBadRequest || decodeJSONResponse(t, replay)["error"] != "invalid_grant" {
		t.Fatalf("code replay response = %d %s", replay.Code, replay.Body.String())
	}
}

func TestAuthorizeRejectsUnregisteredRedirectAndMissingPKCE(t *testing.T) {
	env := newTestEnv(t)

	bad := authorizeQuery(testChallenge(t))
	bad.Set("redirect_uri", "https://evil.example/callback")
	rec := env.authorizeGET(t, bad)
	if rec.Code != http.StatusBadRequest || rec.Header().Get("Location") != "" {
		t.Fatalf("unregistered redirect = %d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	noPKCE := authorizeQuery("")
	rec = env.authorizeGET(t, noPKCE)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "PKCE") {
		t.Fatalf("missing PKCE = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAuthorizeRequiresHumanSessionAndRejectsForeignAgentClient(t *testing.T) {
	env := newTestEnv(t)
	query := authorizeQuery(testChallenge(t))

	// No cookie: GET redirects to the web login page with return_to pointing at
	// the exact authorize URL.
	rec := env.authorizeGETAnon(t, query)
	if rec.Code != http.StatusFound {
		t.Fatalf("anonymous authorize = %d %s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse login redirect: %v", err)
	}
	if location.Scheme != "https" || location.Host != "agtim.io" || location.Path != "/login" {
		t.Fatalf("login redirect = %s", location)
	}
	returnTo := location.Query().Get("return_to")
	if returnTo == "" || !strings.HasSuffix(returnTo, "/c/auth/oauth/authorize?"+query.Encode()) {
		t.Fatalf("return_to = %q", returnTo)
	}

	// No cookie on POST: also redirect to login, never issue a code.
	rec = env.authorizePOSTRaw(t, query, url.Values{"consent": {"approve"}}, false)
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "/login?return_to=") {
		t.Fatalf("anonymous authorize POST = %d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	// A pre-provisioned client owned by another agent email is forbidden even
	// for a valid human session.
	foreignClientID := "agt_CCCCCCCCCCCCCCCCCCCCCC"
	env.store.clients[foreignClientID] = &store.Client{
		ClientID:                foreignClientID,
		AccountID:               "2002",
		ClientName:              "Foreign Agent",
		RedirectURIs:            []string{testRedirectURI},
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		Scopes:                  "mcp:message.read",
		TokenEndpointAuthMethod: store.AuthMethodClientSecretBasic,
		Source:                  store.ClientSourceAgent,
	}
	env.store.accounts["2002"] = &store.Account{
		AccountID: "2002", PublicID: foreignClientID, Email: "other@example.test", AccountTypeDB: 2, EmailVerified: true,
	}
	foreignQuery := authorizeQuery(testChallenge(t))
	foreignQuery.Set("client_id", foreignClientID)
	if rec := env.authorizeGET(t, foreignQuery); rec.Code != http.StatusForbidden {
		t.Fatalf("foreign agent client = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAuthorizeDeclinedConsentRedirectsWithAccessDenied(t *testing.T) {
	env := newTestEnv(t)
	rec := env.authorizePOST(t, authorizeQuery(testChallenge(t)), url.Values{
		"consent": {"deny"},
	})
	if rec.Code != http.StatusFound {
		t.Fatalf("declined consent status = %d", rec.Code)
	}
	location, _ := url.Parse(rec.Header().Get("Location"))
	if location.Query().Get("error") != "access_denied" || location.Query().Get("state") != "state-123" {
		t.Fatalf("declined consent redirect = %s", location)
	}
	if len(env.store.codes) != 0 {
		t.Fatalf("declined consent minted a code: %+v", env.store.codes)
	}
}

func TestAuthorizeCreatesAgentWhenExplicitlyChosen(t *testing.T) {
	env := newTestEnv(t)
	const email = "new-human@example.test"
	const clientID = "mcp_auto_provision_client"
	env.addHumanSession(t, "9100", "hum_BBBBBBBBBBBBBBBBBBBBBB", email)
	env.addPublicClient(t, clientID)

	query := authorizeQuery(testChallenge(t))
	query.Set("client_id", clientID)
	page := env.authorizeGET(t, query)
	if page.Code != http.StatusOK {
		t.Fatalf("authorize page = %d %s", page.Code, page.Body.String())
	}
	if !strings.Contains(page.Body.String(), "创建一个新 Agent") || strings.Contains(page.Body.String(), "自动创建") {
		t.Fatalf("page must offer explicit Agent creation: %s", page.Body.String())
	}

	rec := env.authorizePOST(t, query, url.Values{"consent": {"approve"}, "agent_id": {agentChoiceCreate}})
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize = %d %s", rec.Code, rec.Body.String())
	}
	agents := env.agentsOwnedBy("9100")
	if len(agents) != 1 {
		t.Fatalf("owned agents for %s = %d, want 1", email, len(agents))
	}
	agent := agents[0]
	if agent.Email != "" || agent.EmailVerified {
		t.Fatalf("owner-provisioned agent must have blank unverified email: %+v", agent)
	}
	if !strings.HasPrefix(agent.PublicID, "agt_") || agent.AccountID == "9100" {
		t.Fatalf("auto-created agent = %+v", agent)
	}

	location, _ := url.Parse(rec.Header().Get("Location"))
	code := location.Query().Get("code")
	stored := env.store.codes[hashOpaqueToken(code)]
	if stored == nil || stored.AccountID != agent.AccountID || stored.ActAccountID != "9100" {
		t.Fatalf("stored code = %+v", stored)
	}

	body := decodeJSONResponse(t, env.exchangeCodeFor(t, clientID, "", code, testVerifier))
	claims, err := env.tokens.Validate(body["access_token"].(string))
	if err != nil {
		t.Fatalf("validate token: %v", err)
	}
	if claims.UserID != agent.PublicID || claims.ActSubject != "hum_BBBBBBBBBBBBBBBBBBBBBB" {
		t.Fatalf("claims = %+v", claims)
	}
	if claims.Kind() != "agent" {
		t.Fatalf("typ = %q", claims.Kind())
	}
}

func TestAuthorizeReusesExistingAgent(t *testing.T) {
	env := newTestEnv(t)
	before := len(env.agentsByEmail("agent@example.test"))
	code, _ := env.issueCode(t)
	if code == "" {
		t.Fatal("code missing")
	}
	if after := len(env.agentsByEmail("agent@example.test")); after != before || after != 1 {
		t.Fatalf("agents after consent = %d, want %d", after, before)
	}
}

func TestConcurrentExplicitCreateRespectsQuota(t *testing.T) {
	env := newTestEnv(t)
	const email = "race@example.test"
	env.addHumanSession(t, "9200", "hum_CCCCCCCCCCCCCCCCCCCCCC", email)
	const clientID = "mcp_concurrent_explicit_create"
	env.addPublicClient(t, clientID)
	query := authorizeQuery(testChallenge(t))
	query.Set("client_id", clientID)
	csrf := env.consentTokenFor(t, query)

	const workers = 8
	var wg sync.WaitGroup
	successes := make([]int, workers)
	quotaErrors := make([]int, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			form := url.Values{"consent": {"approve"}, "agent_id": {agentChoiceCreate}, "consent_token": {csrf}}
			rec := env.authorizePOSTRaw(t, query, form, true)
			location, err := url.Parse(rec.Header().Get("Location"))
			if err != nil || rec.Code != http.StatusFound {
				return
			}
			if location.Query().Get("code") != "" {
				successes[index] = 1
			}
			if location.Query().Get("error_description") == "AGENT_QUOTA_EXCEEDED" {
				quotaErrors[index] = 1
			}
		}(i)
	}
	wg.Wait()
	totalSuccess, totalQuota := 0, 0
	for i := 0; i < workers; i++ {
		totalSuccess += successes[i]
		totalQuota += quotaErrors[i]
	}
	if totalSuccess != 3 || totalQuota != 5 {
		t.Fatalf("concurrent explicit creates success=%d quota=%d, want 3/5", totalSuccess, totalQuota)
	}
	if agents := env.agentsOwnedBy("9200"); len(agents) != 3 {
		t.Fatalf("concurrent consent created %d agents, want 3", len(agents))
	}
	if got := env.store.boundAgentFor("9200", clientID); got == "" {
		t.Fatal("concurrent explicit creates left no active client binding")
	}
}

func TestConsentTokenIsRequiredAndBound(t *testing.T) {
	env := newTestEnv(t)
	query := authorizeQuery(testChallenge(t))

	// Missing token.
	rec := env.authorizePOSTRaw(t, query, url.Values{"consent": {"approve"}}, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing consent token = %d body=%s", rec.Code, rec.Body.String())
	}
	// Forged token.
	rec = env.authorizePOSTRaw(t, query, url.Values{
		"consent": {"approve"}, "consent_token": {"forged.token"},
	}, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("forged consent token = %d body=%s", rec.Code, rec.Body.String())
	}
	// Token bound to a different client / scope.
	token := env.consentTokenFor(t, query)
	tampered := url.Values{}
	for key, values := range query {
		tampered[key] = append([]string(nil), values...)
	}
	tampered.Set("scope", "mcp:message.read mcp:message.write")
	rec = env.authorizePOSTRaw(t, tampered, url.Values{
		"consent": {"approve"}, "consent_token": {token},
	}, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("tampered consent = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(env.store.codes) != 0 {
		t.Fatalf("rejected CSRF attempts minted codes: %+v", env.store.codes)
	}
}

func TestConsentTokenExpires(t *testing.T) {
	env := newTestEnv(t)
	base := time.Now().UTC()
	env.server.now = func() time.Time { return base }
	query := authorizeQuery(testChallenge(t))
	token := env.consentTokenFor(t, query)

	env.server.now = func() time.Time { return base.Add(consentTokenTTL + time.Second) }
	rec := env.authorizePOSTRaw(t, query, url.Values{
		"consent": {"approve"}, "consent_token": {token},
	}, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expired consent token = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRefreshTokenRotation(t *testing.T) {
	env := newTestEnv(t)
	code, _ := env.issueCode(t)
	exchange := env.exchangeCode(t, code, testVerifier)
	body := decodeJSONResponse(t, exchange)
	refreshToken := body["refresh_token"].(string)

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {testClientID},
		"client_secret": {testSecret},
		"refresh_token": {refreshToken},
	}
	rec := env.tokenRequest(t, form, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh status = %d body=%s", rec.Code, rec.Body.String())
	}
	rotated := decodeJSONResponse(t, rec)
	if rotated["refresh_token"] == refreshToken {
		t.Fatal("refresh token must rotate")
	}

	// The old refresh token is revoked by the rotation.
	replay := env.tokenRequest(t, form, false)
	if replay.Code != http.StatusBadRequest || decodeJSONResponse(t, replay)["error"] != "invalid_grant" {
		t.Fatalf("old refresh replay = %d %s", replay.Code, replay.Body.String())
	}

	// The new refresh token still works.
	form.Set("refresh_token", rotated["refresh_token"].(string))
	if rec := env.tokenRequest(t, form, false); rec.Code != http.StatusOK {
		t.Fatalf("rotated refresh status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRefreshTokenRejectsNarrowingOutsideGrant(t *testing.T) {
	env := newTestEnv(t)
	code, _ := env.issueCode(t)
	body := decodeJSONResponse(t, env.exchangeCode(t, code, testVerifier))
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {testClientID},
		"client_secret": {testSecret},
		"refresh_token": {body["refresh_token"].(string)},
		"scope":         {"mcp:agent.manage"},
	}
	rec := env.tokenRequest(t, form, false)
	if rec.Code != http.StatusBadRequest || decodeJSONResponse(t, rec)["error"] != "invalid_scope" {
		t.Fatalf("refresh scope response = %d %s", rec.Code, rec.Body.String())
	}
}

func TestRevokeUnknownTokenIsOkAndKnownTokenIsRevoked(t *testing.T) {
	env := newTestEnv(t)

	unknown := url.Values{"client_id": {testClientID}, "client_secret": {testSecret}, "token": {"nope"}}
	rec := env.tokenRequestWithPath(t, "/c/auth/oauth/revoke", unknown)
	if rec.Code != http.StatusOK {
		t.Fatalf("unknown token revoke status = %d body=%s", rec.Code, rec.Body.String())
	}

	issued := decodeJSONResponse(t, env.tokenRequest(t, env.clientCredentialsForm(), false))
	accessToken := issued["access_token"].(string)
	revoke := url.Values{"client_id": {testClientID}, "client_secret": {testSecret}, "token": {accessToken}}
	rec = env.tokenRequestWithPath(t, "/c/auth/oauth/revoke", revoke)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke status = %d body=%s", rec.Code, rec.Body.String())
	}
	stored, err := env.store.FindToken(context.Background(), hashOpaqueToken(accessToken))
	if err != nil || stored.RevokedAt == nil {
		t.Fatalf("access token not revoked: %+v err=%v", stored, err)
	}
}

func (e *testEnv) tokenRequestWithPath(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	e.server.Handler(nil).ServeHTTP(rec, req)
	return rec
}

func TestExpiredCodeAndRefreshTokenAreRejected(t *testing.T) {
	env := newTestEnv(t)
	challenge := testChallenge(t)
	rec := env.authorizePOST(t, authorizeQuery(challenge), url.Values{
		"consent": {"approve"},
	})
	location, _ := url.Parse(rec.Header().Get("Location"))
	code := location.Query().Get("code")

	// Move the clock past the 5-minute code lifetime.
	env.server.now = func() time.Time { return time.Now().UTC().Add(10 * time.Minute) }
	expired := env.exchangeCode(t, code, testVerifier)
	if expired.Code != http.StatusBadRequest || decodeJSONResponse(t, expired)["error"] != "invalid_grant" {
		t.Fatalf("expired code = %d %s", expired.Code, expired.Body.String())
	}

	// A refresh token past its lifetime is rejected too.
	env2 := newTestEnv(t)
	code2, _ := env2.issueCode(t)
	body := decodeJSONResponse(t, env2.exchangeCode(t, code2, testVerifier))
	env2.server.now = func() time.Time { return time.Now().UTC().Add(48 * time.Hour) }
	form := url.Values{
		"grant_type": {"refresh_token"}, "client_id": {testClientID},
		"client_secret": {testSecret}, "refresh_token": {body["refresh_token"].(string)},
	}
	if rec := env2.tokenRequest(t, form, false); rec.Code != http.StatusBadRequest {
		t.Fatalf("expired refresh = %d %s", rec.Code, rec.Body.String())
	}
}

func TestWellKnownMetadata(t *testing.T) {
	t.Setenv("OAUTH_CIMD_ENABLED", "true")
	env := newTestEnv(t)
	mux := env.server.Handler(nil)

	for path, want := range map[string]string{
		"/.well-known/oauth-authorization-server": "authorization_endpoint",
		"/.well-known/oauth-protected-resource":   "authorization_servers",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", path, rec.Code)
		}
		body := decodeJSONResponse(t, rec)
		if _, ok := body[want]; !ok {
			t.Fatalf("%s missing %q: %v", path, want, body)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	body := decodeJSONResponse(t, rec)
	if body["issuer"] != "https://issuer.example" {
		t.Fatalf("issuer = %v", body["issuer"])
	}
	for field, want := range map[string]string{
		"authorization_endpoint": "https://issuer.example/c/auth/oauth/authorize",
		"token_endpoint":         "https://issuer.example/c/auth/oauth/token",
		"registration_endpoint":  "https://issuer.example/c/auth/oauth/register",
		"revocation_endpoint":    "https://issuer.example/c/auth/oauth/revoke",
	} {
		if body[field] != want {
			t.Fatalf("%s = %v, want %s", field, body[field], want)
		}
	}
	if body["code_challenge_methods_supported"].([]any)[0] != "S256" {
		t.Fatalf("code_challenge_methods_supported = %v", body["code_challenge_methods_supported"])
	}
	if body["registration_endpoint"] != "https://issuer.example/c/auth/oauth/register" {
		t.Fatalf("registration_endpoint = %v", body["registration_endpoint"])
	}
	if body["client_id_metadata_document_supported"] != true {
		t.Fatalf("client_id_metadata_document_supported = %v", body["client_id_metadata_document_supported"])
	}
	methods := body["token_endpoint_auth_methods_supported"].([]any)
	foundNone := false
	for _, method := range methods {
		if method == "none" {
			foundNone = true
		}
	}
	if !foundNone {
		t.Fatalf("token_endpoint_auth_methods_supported = %v, want none", methods)
	}
}

// TestWellKnownMetadataOmitsCIMDWhenDisabled pins the existing gate: the
// client_id_metadata_document_supported field is advertised only when
// OAUTH_CIMD_ENABLED=true.
func TestWellKnownMetadataOmitsCIMDWhenDisabled(t *testing.T) {
	t.Setenv("OAUTH_CIMD_ENABLED", "false")
	env := newTestEnv(t)

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
	rec := httptest.NewRecorder()
	env.server.Handler(nil).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := decodeJSONResponse(t, rec)
	if _, ok := body["client_id_metadata_document_supported"]; ok {
		t.Fatalf("CIMD advertised while disabled: %v", body["client_id_metadata_document_supported"])
	}
}
