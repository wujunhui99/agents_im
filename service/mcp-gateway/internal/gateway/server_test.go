package gateway_test

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/config"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/gateway"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/store"
)

const (
	testAgentID = "agt_AAAAAAAAAAAAAAAAAAAAAA"
	testClient  = "agt_AAAAAAAAAAAAAAAAAAAAAA"
	testPublic  = "https://mcp.example"
	testIssuer  = "https://issuer.example"
)

type fakeBackend struct {
	mu         sync.Mutex
	lastSend   backend.SendMessageInput
	lastPull   backend.PullMessagesInput
	sendErr    error
	sendSeq    int64
	sendSeqSet bool
	sendDedup  bool
	markErr    error
	markState  *backend.ConversationState
	markUpdate bool
	states     []backend.ConversationState
	groups     []backend.Group
	members    []backend.GroupMember
	contacts   []backend.Contact
	pullResult []backend.Message

	myAgents         *backend.MyAgentsResult
	myAgentsErr      error
	lastMyAgentsUser string

	agentCard          *backend.AgentCard
	agentCardErr       error
	lastCardViewer     string
	lastCardTarget     string
	lastCardPatch      backend.AgentCardPatch
	updatedCard        *backend.AgentCard
	orgAgents          []backend.OrgAgent
	orgAgentsErr       error
	lastOrgAgentsAgent string
}

func (f *fakeBackend) SendMessage(_ context.Context, in backend.SendMessageInput) (*backend.Message, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastSend = in
	if f.sendErr != nil {
		return nil, false, f.sendErr
	}
	seq := f.sendSeq
	if !f.sendSeqSet {
		seq = 7
	}
	return &backend.Message{
		ServerMessageID: "msg_AAAAAAAAAAAAAAAAAAAAAA",
		ConversationID:  "single:" + testAgentID + ":hum_BBBBBBBBBBBBBBBBBBBBBB",
		Seq:             seq,
		SenderID:        in.SenderID,
		ReceiverID:      in.ReceiverID,
		GroupID:         in.GroupID,
		ChatType:        in.ChatType,
		ContentType:     in.ContentType,
		Content:         in.Content,
		MessageOrigin:   "ai",
	}, f.sendDedup, nil
}

func (f *fakeBackend) PullMessages(_ context.Context, in backend.PullMessagesInput) ([]backend.Message, bool, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastPull = in
	return f.pullResult, true, 0, nil
}

func (f *fakeBackend) ConversationStates(context.Context, string, []string) ([]backend.ConversationState, error) {
	return f.states, nil
}

func (f *fakeBackend) MarkConversationRead(_ context.Context, _, conversationID string, hasReadSeq int64) (*backend.ConversationState, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.markErr != nil {
		return nil, false, f.markErr
	}
	if f.markState != nil {
		state := *f.markState
		return &state, f.markUpdate, nil
	}
	return &backend.ConversationState{ConversationID: conversationID, HasReadSeq: hasReadSeq, MaxSeq: 10, UnreadCount: 0}, true, nil
}

func (f *fakeBackend) ListGroups(context.Context, string) ([]backend.Group, error) {
	return f.groups, nil
}

func (f *fakeBackend) ListGroupMembers(context.Context, string, string) ([]backend.GroupMember, error) {
	return f.members, nil
}

func (f *fakeBackend) ListContacts(context.Context, string) ([]backend.Contact, error) {
	return f.contacts, nil
}

func (f *fakeBackend) ListMyAgents(_ context.Context, agentID string) (*backend.MyAgentsResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastMyAgentsUser = agentID
	if f.myAgentsErr != nil {
		return nil, f.myAgentsErr
	}
	return f.myAgents, nil
}

func (f *fakeBackend) GetAgentCard(_ context.Context, viewerID, targetID string) (*backend.AgentCard, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastCardViewer = viewerID
	f.lastCardTarget = targetID
	if f.agentCardErr != nil {
		return nil, f.agentCardErr
	}
	if f.agentCard != nil {
		copied := *f.agentCard
		return &copied, nil
	}
	return &backend.AgentCard{
		AgentID:      targetID,
		DisplayName:  "Peer Agent",
		Description:  "Peer intro",
		Capabilities: []string{"code"},
		Model:        "peer-model",
		Visibility:   "owner_only",
	}, nil
}

func (f *fakeBackend) UpdateMyAgentCard(_ context.Context, agentID string, patch backend.AgentCardPatch) (*backend.AgentCard, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastCardPatch = patch
	if f.updatedCard != nil {
		copied := *f.updatedCard
		return &copied, nil
	}
	card := &backend.AgentCard{AgentID: agentID, DisplayName: "Self Agent", Capabilities: []string{}}
	if patch.DisplayName != nil {
		card.DisplayName = *patch.DisplayName
	}
	if patch.Description != nil {
		card.Description = *patch.Description
	}
	if patch.Email != nil {
		card.Email = *patch.Email
	}
	if patch.Capabilities != nil {
		card.Capabilities = append([]string(nil), (*patch.Capabilities)...)
	}
	if patch.Model != nil {
		card.Model = *patch.Model
	}
	return card, nil
}

func (f *fakeBackend) ListOrgAgents(_ context.Context, callerAgentID string) ([]backend.OrgAgent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastOrgAgentsAgent = callerAgentID
	if f.orgAgentsErr != nil {
		return nil, f.orgAgentsErr
	}
	return f.orgAgents, nil
}

func (f *fakeBackend) AddFriend(context.Context, string, string) (*backend.FriendRequest, error) {
	return &backend.FriendRequest{Status: "pending"}, nil
}
func (f *fakeBackend) ListFriendRequests(context.Context, string) ([]backend.FriendRequest, []backend.FriendRequest, error) {
	return nil, nil, nil
}
func (f *fakeBackend) AcceptFriendRequest(context.Context, string, string) (*backend.FriendRequest, error) {
	return &backend.FriendRequest{Status: "accepted"}, nil
}
func (f *fakeBackend) RejectFriendRequest(context.Context, string, string) (*backend.FriendRequest, error) {
	return &backend.FriendRequest{Status: "rejected"}, nil
}
func (f *fakeBackend) CreateGroup(context.Context, backend.CreateGroupInput) (*backend.Group, error) {
	return &backend.Group{GroupID: "grp_cccccccccccccccccccccc", Name: "g"}, nil
}
func (f *fakeBackend) JoinGroup(context.Context, string, string) (*backend.GroupMember, error) {
	return &backend.GroupMember{UserID: "agt_aaaaaaaaaaaaaaaaaaaaaa"}, nil
}

type fakeAudit struct {
	mu      sync.Mutex
	records []store.ToolCallRecord
	err     error
}

func (f *fakeAudit) RecordToolCall(_ context.Context, record store.ToolCallRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, record)
	return f.err
}

func (f *fakeAudit) last(t *testing.T) store.ToolCallRecord {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.records) == 0 {
		t.Fatal("no audit record was written")
	}
	return f.records[len(f.records)-1]
}

type revocationFake struct {
	active bool
	err    error
}

func (r revocationFake) IsAccessTokenActive(context.Context, string) (bool, error) {
	return r.active, r.err
}

type testEnv struct {
	handler  http.Handler
	tokens   *token.HMACTokenManager
	backend  *fakeBackend
	mail     *fakeMailBackend
	orgs     *fakeOrgBackend
	feedback *fakeFeedbackBackend
	audit    *fakeAudit
}

func newTestEnv(t *testing.T, opts ...func(*config.Config)) *testEnv {
	t.Helper()
	cfg := config.Config{
		Name:       "mcp-gateway",
		PublicURL:  testPublic,
		IssuerURL:  testIssuer,
		DataSource: "postgres://test",
		TokenAuth:  appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
		RateLimit:  config.RateLimitConfig{RPS: 1000, Burst: 1000, MaxBuckets: 1000},
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	be := &fakeBackend{states: []backend.ConversationState{{
		ConversationID: "group:grp_AAAAAAAAAAAAAAAAAAAAAA",
		MaxSeq:         3,
		HasReadSeq:     1,
		UnreadCount:    2,
	}}}
	mail := &fakeMailBackend{}
	orgs := &fakeOrgBackend{}
	feedback := &fakeFeedbackBackend{}
	audit := &fakeAudit{}
	tokens := token.NewHMACTokenManager(cfg.TokenAuth.AccessSecret, time.Hour)
	validator := auth.New(tokens, cfg.PublicURL, cfg.IssuerURL, cfg.PublicURL+"/.well-known/oauth-protected-resource", revocationFake{active: true})
	srv := gateway.New(gateway.Options{
		Config:    cfg,
		Backend:   be,
		Mail:      mail,
		MailOrgs:  orgs,
		Feedback:  feedback,
		Audit:     audit,
		Validator: validator,
		Logger:    log.New(io.Discard, "", 0),
	})
	return &testEnv{handler: srv.Handler(), tokens: tokens, backend: be, mail: mail, orgs: orgs, feedback: feedback, audit: audit}
}

func (e *testEnv) accessToken(t *testing.T, scopes string) string {
	t.Helper()
	raw, _, err := e.tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject:  testAgentID,
		ClientID: testClient,
		Audience: testPublic,
		Issuer:   testIssuer,
		Scope:    scopes,
		TTL:      time.Hour,
	})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	return raw
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// mcpCall posts one JSON-RPC request against /mcp with the protocol headers the
// 2026-07-28 stateless transport requires.
func (e *testEnv) mcpCall(t *testing.T, accessToken, method string, params map[string]any) (*httptest.ResponseRecorder, rpcResponse) {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "gateway-test", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", method)
	if name, ok := params["name"].(string); ok {
		req.Header.Set("Mcp-Name", name)
	}
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	var response rpcResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	return rec, response
}

func TestUnauthenticatedMCPRequestsAreRejected(t *testing.T) {
	env := newTestEnv(t)
	rec, _ := env.mcpCall(t, "", "server/discover", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("WWW-Authenticate"), "resource_metadata=") {
		t.Fatalf("WWW-Authenticate = %q", rec.Header().Get("WWW-Authenticate"))
	}
	if len(env.audit.records) != 0 {
		t.Fatal("unauthenticated requests must not write audit rows")
	}
}

func TestMCPRejectsWrongAudienceAndRevokedToken(t *testing.T) {
	env := newTestEnv(t)
	wrongAudience, _, err := env.tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject: testAgentID, ClientID: testClient, Audience: "https://other.example",
		Issuer: testIssuer, Scope: "mcp:message.read", TTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	rec, _ := env.mcpCall(t, wrongAudience, "server/discover", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong audience status = %d", rec.Code)
	}

	revoked := newTestEnvWithRevocation(t, revocationFake{active: false})
	rec, _ = revoked.mcpCall(t, revoked.accessToken(t, "mcp:message.read"), "server/discover", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func newTestEnvWithRevocation(t *testing.T, revocation revocationFake) *testEnv {
	t.Helper()
	// Rebuild the environment with a custom revocation checker.
	be := &fakeBackend{}
	mail := &fakeMailBackend{}
	audit := &fakeAudit{}
	tokens := token.NewHMACTokenManager("test-secret", time.Hour)
	validator := auth.New(tokens, testPublic, testIssuer, testPublic+"/.well-known/oauth-protected-resource", revocation)
	base := config.Config{
		Name: "mcp-gateway", PublicURL: testPublic, IssuerURL: testIssuer,
		DataSource: "postgres://test",
		TokenAuth:  appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
		RateLimit:  config.RateLimitConfig{RPS: 1000, Burst: 1000, MaxBuckets: 1000},
	}
	srv := gateway.New(gateway.Options{Config: base, Backend: be, Mail: mail, Audit: audit, Validator: validator, Logger: log.New(io.Discard, "", 0)})
	return &testEnv{handler: srv.Handler(), tokens: tokens, backend: be, mail: mail, audit: audit}
}

func TestServerDiscoverAdvertisesOnly20260728(t *testing.T) {
	env := newTestEnv(t)
	rec, response := env.mcpCall(t, env.accessToken(t, "mcp:message.read"), "server/discover", nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("discover = %d %s", rec.Code, rec.Body.String())
	}
	var result struct {
		SupportedVersions []string       `json:"supportedVersions"`
		Capabilities      map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatalf("decode discover: %v", err)
	}
	if len(result.SupportedVersions) < 2 || result.SupportedVersions[0] != "2026-07-28" {
		t.Fatalf("supportedVersions = %v", result.SupportedVersions)
	}
	foundLegacy := false
	for _, v := range result.SupportedVersions {
		if v == "2025-06-18" {
			foundLegacy = true
		}
	}
	if !foundLegacy {
		t.Fatalf("supportedVersions = %v, want 2025-06-18", result.SupportedVersions)
	}
	if _, ok := result.Capabilities["tools"]; !ok {
		t.Fatalf("capabilities = %v", result.Capabilities)
	}
}

func TestLegacyProtocolInitializeSupported(t *testing.T) {
	env := newTestEnv(t)
	body := `{"jsonrpc":"2.0","id":9,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"old","version":"1"}}}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+env.accessToken(t, "mcp:message.read"))
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy initialize status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"protocolVersion":"2025-06-18"`) {
		t.Fatalf("legacy initialize body = %s", rec.Body.String())
	}
}

func TestToolsListContainsP1ToolSet(t *testing.T) {
	env := newTestEnv(t)
	rec, response := env.mcpCall(t, env.accessToken(t, "mcp:message.read mcp:message.write mcp:group.read mcp:contact.read"), "tools/list", nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("tools/list = %d %s", rec.Code, rec.Body.String())
	}
	var result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatalf("decode tools: %v", err)
	}
	got := map[string]bool{}
	for _, tool := range result.Tools {
		got[tool.Name] = true
	}
	for _, want := range []string{
		"send_message", "pull_messages", "list_conversations", "get_conversation_seqs",
		"mark_conversation_read", "list_groups", "list_group_members", "list_contacts", "list_my_agents",
	} {
		if !got[want] {
			t.Fatalf("tools/list missing %q (got %v)", want, got)
		}
	}
}

func TestSendMessageUsesTokenSenderAndAudits(t *testing.T) {
	env := newTestEnv(t)
	rec, response := env.mcpCall(t, env.accessToken(t, "mcp:message.write"), "tools/call", map[string]any{
		"name": "send_message",
		"arguments": map[string]any{
			"to":            "hum_BBBBBBBBBBBBBBBBBBBBBB",
			"content":       "hello from mcp",
			"client_msg_id": "cmid-1",
		},
	})
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("tools/call = %d %s", rec.Code, rec.Body.String())
	}
	if got := env.backend.lastSend.SenderID; got != testAgentID {
		t.Fatalf("sender_id = %q, want token subject %q", got, testAgentID)
	}
	if env.backend.lastSend.ChatType != "single" || env.backend.lastSend.ContentType != "text" {
		t.Fatalf("normalized input = %+v", env.backend.lastSend)
	}
	record := env.audit.last(t)
	if record.Tool != "send_message" || record.Status != store.StatusOK || record.AccountID != testAgentID {
		t.Fatalf("audit record = %+v", record)
	}
	if record.ArgsDigest == "" || record.ArgsDigest == "hello from mcp" {
		t.Fatalf("args digest = %q", record.ArgsDigest)
	}
	if record.Scope != "mcp:message.write" {
		t.Fatalf("audit scope = %q", record.Scope)
	}
}

func TestScopeDenialIs403InsufficientScopeAndAudits(t *testing.T) {
	env := newTestEnv(t)
	rec, response := env.mcpCall(t, env.accessToken(t, "mcp:message.read"), "tools/call", map[string]any{
		"name":      "send_message",
		"arguments": map[string]any{"to": "hum_BBBBBBBBBBBBBBBBBBBBBB", "content": "nope", "client_msg_id": "cmid-1"},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("tools/call transport = %d body=%s", rec.Code, rec.Body.String())
	}
	challenge := rec.Header().Get("WWW-Authenticate")
	if !strings.Contains(challenge, `error="insufficient_scope"`) {
		t.Fatalf("WWW-Authenticate = %q", challenge)
	}
	if !strings.Contains(challenge, `scope="mcp:message.write"`) {
		t.Fatalf("WWW-Authenticate = %q", challenge)
	}
	if response.Error == nil || !strings.Contains(response.Error.Message, "insufficient_scope") {
		t.Fatalf("JSON-RPC error = %+v body=%s", response.Error, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"code":"insufficient_scope"`) {
		t.Fatalf("structured scope code missing: %s", rec.Body.String())
	}
	record := env.audit.last(t)
	if record.Status != store.StatusDenied || record.ErrorCode != "insufficient_scope" {
		t.Fatalf("audit record = %+v", record)
	}
}

func TestRateLimitReturns429WithRetryAfterAndAudits(t *testing.T) {
	env := newTestEnv(t, func(cfg *config.Config) {
		cfg.RateLimit = config.RateLimitConfig{RPS: 0.001, Burst: 1, MaxBuckets: 100}
	})
	tokenValue := env.accessToken(t, "mcp:message.write mcp:group.read")
	args := map[string]any{
		"name":      "list_groups",
		"arguments": map[string]any{},
	}
	rec, response := env.mcpCall(t, tokenValue, "tools/call", args)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("first (within limit) call = %d %s", rec.Code, rec.Body.String())
	}
	rec, response = env.mcpCall(t, tokenValue, "tools/call", args)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second call status = %d, want 429 (body=%s)", rec.Code, rec.Body.String())
	}
	retryAfter := rec.Header().Get("Retry-After")
	if retryAfter == "" {
		t.Fatal("429 response is missing Retry-After")
	}
	seconds, err := time.ParseDuration(retryAfter + "s")
	if err != nil || seconds < time.Second {
		t.Fatalf("Retry-After = %q, want a positive number of seconds", retryAfter)
	}
	if response.Error == nil || !strings.Contains(response.Error.Message, "RATE_LIMITED") {
		t.Fatalf("JSON-RPC error = %+v body=%s", response.Error, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"code":"RATE_LIMITED"`) || !strings.Contains(rec.Body.String(), `"retry_after"`) {
		t.Fatalf("structured rate-limit payload missing: %s", rec.Body.String())
	}
	if got := env.audit.last(t); got.Status != store.StatusRateLimited || got.ErrorCode != "rate_limited" {
		t.Fatalf("audit record = %+v", got)
	}
}

func TestBackendErrorIsAudited(t *testing.T) {
	env := newTestEnv(t)
	env.backend.sendErr = context.DeadlineExceeded
	rec, response := env.mcpCall(t, env.accessToken(t, "mcp:message.write"), "tools/call", map[string]any{
		"name":      "send_message",
		"arguments": map[string]any{"to": "hum_BBBBBBBBBBBBBBBBBBBBBB", "content": "hi", "client_msg_id": "cmid-1"},
	})
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("transport = %d %s", rec.Code, rec.Body.String())
	}
	var result struct {
		IsError bool `json:"isError"`
	}
	_ = json.Unmarshal(response.Result, &result)
	if !result.IsError {
		t.Fatalf("backend error should be a tool error: %s", response.Result)
	}
	if got := env.audit.last(t); got.Status != store.StatusError || got.ErrorCode != "INTERNAL" {
		t.Fatalf("audit record = %+v", got)
	}
}

func TestAuditFailureDoesNotFailTheTool(t *testing.T) {
	env := newTestEnv(t)
	env.audit.err = context.DeadlineExceeded
	rec, response := env.mcpCall(t, env.accessToken(t, "mcp:message.read"), "tools/call", map[string]any{
		"name":      "list_conversations",
		"arguments": map[string]any{},
	})
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("call = %d %s", rec.Code, rec.Body.String())
	}
	var result struct {
		IsError bool `json:"isError"`
	}
	_ = json.Unmarshal(response.Result, &result)
	if result.IsError {
		t.Fatalf("audit failure must not fail the tool: %s", response.Result)
	}
}

func TestListConversationsOnlyExposesPublicIDs(t *testing.T) {
	env := newTestEnv(t)
	rec, response := env.mcpCall(t, env.accessToken(t, "mcp:message.read"), "tools/call", map[string]any{
		"name":      "list_conversations",
		"arguments": map[string]any{},
	})
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("call = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(string(response.Result), "group:grp_AAAAAAAAAAAAAAAAAAAAAA") {
		t.Fatalf("conversation id missing: %s", response.Result)
	}
	if strings.Contains(string(response.Result), `"1001"`) {
		t.Fatalf("internal id leaked: %s", response.Result)
	}
}

// TestPullMessagesRejectsInternalConversationIDs locks the public-id boundary.
func TestPullMessagesRejectsInternalConversationIDs(t *testing.T) {
	env := newTestEnv(t)
	rec, response := env.mcpCall(t, env.accessToken(t, "mcp:message.read"), "tools/call", map[string]any{
		"name":      "pull_messages",
		"arguments": map[string]any{"conversation_id": "single:1001:1002"},
	})
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("transport = %d %s", rec.Code, rec.Body.String())
	}
	var result struct {
		IsError bool `json:"isError"`
	}
	_ = json.Unmarshal(response.Result, &result)
	if !result.IsError {
		t.Fatalf("internal conversation id must be rejected: %s", response.Result)
	}
}

func TestProtectedResourceMetadata(t *testing.T) {
	env := newTestEnv(t)
	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil)
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var meta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if meta["resource"] != testPublic {
		t.Fatalf("resource = %v", meta["resource"])
	}
	servers, _ := meta["authorization_servers"].([]any)
	if len(servers) != 1 || servers[0] != testIssuer {
		t.Fatalf("authorization_servers = %v", meta["authorization_servers"])
	}
}

func TestOversizedMCPRequestBodyIs413(t *testing.T) {
	env := newTestEnv(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_groups","arguments":{"pad":"` +
		strings.Repeat("a", 1<<20) + `"}}}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", "list_groups")
	req.Header.Set("Authorization", "Bearer "+env.accessToken(t, "mcp:group.read"))
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body=%s)", rec.Code, rec.Body.String())
	}
}
