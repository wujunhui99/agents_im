package msg

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/msg/rpc/msgclient"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	agentChatHumanInternalID = "usr_human"
	agentChatHumanPublicID   = "hum_human"
	agentChatAgentInternalID = "usr_agent"
	agentChatAgentPublicID   = "agt_agent"
	agentChatEmail           = "alice@example.test"
)

func TestMain(m *testing.M) {
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	os.Exit(m.Run())
}

func agentChatHumanEntity() *userpb.UserEntity {
	return &userpb.UserEntity{
		UserId:       agentChatHumanInternalID,
		PublicUserId: agentChatHumanPublicID,
		Email:        agentChatEmail,
		DisplayName:  "Alice",
		AccountType:  ctxuser.AccountTypeHuman,
	}
}

func agentChatAgentEntity() *userpb.UserEntity {
	return &userpb.UserEntity{
		UserId:       agentChatAgentInternalID,
		PublicUserId: agentChatAgentPublicID,
		Email:        agentChatEmail,
		DisplayName:  "Alice Agent",
		AccountType:  ctxuser.AccountTypeAgent,
	}
}

type fakeAgentChatUsers struct {
	userclient.User
	user  *userpb.UserEntity
	err   error
	calls []string
}

func (f *fakeAgentChatUsers) GetUserByID(_ context.Context, in *userpb.GetUserByIDRequest, _ ...grpc.CallOption) (*userpb.UserResponse, error) {
	f.calls = append(f.calls, in.GetUserId())
	if f.err != nil {
		return nil, f.err
	}
	if f.user == nil {
		return &userpb.UserResponse{}, nil
	}
	return &userpb.UserResponse{User: f.user}, nil
}

type fakeAgentChatAccounts struct {
	userclient.AccountDirectory
	agent *userpb.UserEntity
	err   error
	calls []*userpb.GetAccountByEmailRequest
}

func (f *fakeAgentChatAccounts) GetAccountByEmail(_ context.Context, in *userpb.GetAccountByEmailRequest, _ ...grpc.CallOption) (*userpb.UserResponse, error) {
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	if f.agent == nil {
		return &userpb.UserResponse{}, nil
	}
	return &userpb.UserResponse{User: f.agent}, nil
}

type fakeAgentChatMsgRPC struct {
	msgclient.Msg
	sendFn     func(context.Context, *msgpb.SendMessageRequest) (*msgpb.SendMessageResponse, error)
	pullFn     func(context.Context, *msgpb.PullMessagesRequest) (*msgpb.PullMessagesResponse, error)
	seqsFn     func(context.Context, *msgpb.GetConversationsSeqStateRequest) (*msgpb.GetConversationsSeqStateResponse, error)
	markReadFn func(context.Context, *msgpb.MarkConversationAsReadRequest) (*msgpb.MarkConversationAsReadResponse, error)

	sendCalls     []*msgpb.SendMessageRequest
	pullCalls     []*msgpb.PullMessagesRequest
	seqsCalls     []*msgpb.GetConversationsSeqStateRequest
	markReadCalls []*msgpb.MarkConversationAsReadRequest
}

func (f *fakeAgentChatMsgRPC) SendMessage(ctx context.Context, in *msgpb.SendMessageRequest, _ ...grpc.CallOption) (*msgpb.SendMessageResponse, error) {
	f.sendCalls = append(f.sendCalls, in)
	if f.sendFn == nil {
		return nil, status.Error(codes.Internal, "unexpected SendMessage call")
	}
	return f.sendFn(ctx, in)
}

func (f *fakeAgentChatMsgRPC) PullMessages(ctx context.Context, in *msgpb.PullMessagesRequest, _ ...grpc.CallOption) (*msgpb.PullMessagesResponse, error) {
	f.pullCalls = append(f.pullCalls, in)
	if f.pullFn == nil {
		return nil, status.Error(codes.Internal, "unexpected PullMessages call")
	}
	return f.pullFn(ctx, in)
}

func (f *fakeAgentChatMsgRPC) GetConversationsSeqState(ctx context.Context, in *msgpb.GetConversationsSeqStateRequest, _ ...grpc.CallOption) (*msgpb.GetConversationsSeqStateResponse, error) {
	f.seqsCalls = append(f.seqsCalls, in)
	if f.seqsFn == nil {
		return nil, status.Error(codes.Internal, "unexpected GetConversationsSeqState call")
	}
	return f.seqsFn(ctx, in)
}

func (f *fakeAgentChatMsgRPC) MarkConversationAsRead(ctx context.Context, in *msgpb.MarkConversationAsReadRequest, _ ...grpc.CallOption) (*msgpb.MarkConversationAsReadResponse, error) {
	f.markReadCalls = append(f.markReadCalls, in)
	if f.markReadFn == nil {
		return nil, status.Error(codes.Internal, "unexpected MarkConversationAsRead call")
	}
	return f.markReadFn(ctx, in)
}

type agentChatEnv struct {
	svc      *svc.ServiceContext
	users    *fakeAgentChatUsers
	accounts *fakeAgentChatAccounts
	msg      *fakeAgentChatMsgRPC
}

func newAgentChatEnv() *agentChatEnv {
	users := &fakeAgentChatUsers{user: agentChatHumanEntity()}
	accounts := &fakeAgentChatAccounts{agent: agentChatAgentEntity()}
	msg := &fakeAgentChatMsgRPC{}
	return &agentChatEnv{
		svc:      &svc.ServiceContext{MsgRPC: msg, Users: users, Accounts: accounts},
		users:    users,
		accounts: accounts,
		msg:      msg,
	}
}

func agentChatRequest(method, target, body string, vars map[string]string, userID, publicID, accountType string) *http.Request {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	ctx := req.Context()
	if userID != "" {
		ctx = context.WithValue(ctx, ctxuser.UserIDClaim, userID)
	}
	if publicID != "" {
		ctx = context.WithValue(ctx, ctxuser.PublicUserIDClaim, publicID)
	}
	if accountType != "" {
		ctx = context.WithValue(ctx, ctxuser.AccountTypeClaim, accountType)
	}
	req = req.WithContext(ctx)
	if len(vars) > 0 {
		req = pathvar.WithVars(req, vars)
	}
	return req
}

func agentChatHumanRequest(method, target, body string, vars map[string]string) *http.Request {
	return agentChatRequest(method, target, body, vars, agentChatHumanInternalID, agentChatHumanPublicID, ctxuser.AccountTypeHuman)
}

func agentChatAgentTokenRequest(method, target, body string, vars map[string]string) *http.Request {
	return agentChatRequest(method, target, body, vars, agentChatAgentInternalID, agentChatAgentPublicID, ctxuser.AccountTypeAgent)
}

func performAgentChat(handler http.HandlerFunc, req *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler(recorder, req)
	return recorder
}

type agentChatEnvelope struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func decodeAgentChatEnvelope(t *testing.T, recorder *httptest.ResponseRecorder) agentChatEnvelope {
	t.Helper()
	var envelope agentChatEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode response envelope: %v; body=%s", err, recorder.Body.String())
	}
	return envelope
}

func requireAgentChatOK(t *testing.T, recorder *httptest.ResponseRecorder) agentChatEnvelope {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	envelope := decodeAgentChatEnvelope(t, recorder)
	if envelope.Code != "OK" || envelope.Message != "ok" {
		t.Fatalf("code/message = %q/%q, want OK/ok; body=%s", envelope.Code, envelope.Message, recorder.Body.String())
	}
	return envelope
}

func requireAgentChatError(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int, wantCode string) agentChatEnvelope {
	t.Helper()
	if recorder.Code != wantStatus {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, wantStatus, recorder.Body.String())
	}
	envelope := decodeAgentChatEnvelope(t, recorder)
	if envelope.Code != wantCode {
		t.Fatalf("code = %q, want %q; body=%s", envelope.Code, wantCode, recorder.Body.String())
	}
	if string(envelope.Data) != "null" {
		t.Fatalf("error data = %s, want null", string(envelope.Data))
	}
	return envelope
}

func varsAgentConversation(conversationID string) map[string]string {
	return map[string]string{"conversation_id": conversationID}
}

const agentOwnedSingleConversation = "single:" + agentChatAgentPublicID + ":" + agentChatHumanPublicID

func TestAgentGetConversationSeqsResolvesPairedAgent(t *testing.T) {
	env := newAgentChatEnv()
	env.msg.seqsFn = func(_ context.Context, in *msgpb.GetConversationsSeqStateRequest) (*msgpb.GetConversationsSeqStateResponse, error) {
		return &msgpb.GetConversationsSeqStateResponse{States: []*msgpb.ConversationSeqState{{
			ConversationId: agentOwnedSingleConversation,
			MaxSeq:         7,
			HasReadSeq:     3,
			UnreadCount:    4,
		}}}, nil
	}
	recorder := performAgentChat(
		AgentGetConversationSeqsHandler(env.svc),
		agentChatHumanRequest(http.MethodGet, "/agent/conversations/seqs?conversationIds="+agentOwnedSingleConversation, "", nil),
	)
	envelope := requireAgentChatOK(t, recorder)
	if !strings.Contains(string(envelope.Data), `"maxSeq":7`) {
		t.Fatalf("data = %s", envelope.Data)
	}
	if len(env.users.calls) != 1 || env.users.calls[0] != agentChatHumanInternalID {
		t.Fatalf("identity user calls = %v, want human internal id", env.users.calls)
	}
	if len(env.accounts.calls) != 1 {
		t.Fatalf("account lookup calls = %d, want 1", len(env.accounts.calls))
	}
	gotLookup := env.accounts.calls[0]
	if gotLookup.GetEmail() != agentChatEmail || gotLookup.GetAccountType() != ctxuser.AccountTypeAgent {
		t.Fatalf("paired agent lookup = %+v, want same-email agent lookup", gotLookup)
	}
	if len(env.msg.seqsCalls) != 1 {
		t.Fatalf("msg rpc calls = %d, want 1", len(env.msg.seqsCalls))
	}
	if got := env.msg.seqsCalls[0].GetUserId(); got != agentChatAgentInternalID {
		t.Fatalf("msg rpc user_id = %q, want paired agent %q", got, agentChatAgentInternalID)
	}
	if ids := env.msg.seqsCalls[0].GetConversationIds(); len(ids) != 1 || ids[0] != agentOwnedSingleConversation {
		t.Fatalf("msg rpc conversation ids = %v", ids)
	}
}

// Empty/absent conversationIds for Agent mode must list all conversations that
// msg-rpc considers readable for the resolved paired Agent. The gateway forwards
// an empty id list with the paired Agent as user; msg-rpc does the access filter.
func TestAgentGetConversationSeqsEmptyQueryListsAllReadableStates(t *testing.T) {
	for _, target := range []string{
		"/agent/conversations/seqs?conversationIds=",
		"/agent/conversations/seqs",
	} {
		t.Run(target, func(t *testing.T) {
			env := newAgentChatEnv()
			env.msg.seqsFn = func(_ context.Context, in *msgpb.GetConversationsSeqStateRequest) (*msgpb.GetConversationsSeqStateResponse, error) {
				if in.GetUserId() != agentChatAgentInternalID {
					t.Fatalf("msg rpc user_id = %q, want paired agent", in.GetUserId())
				}
				if ids := in.GetConversationIds(); len(ids) != 0 {
					t.Fatalf("msg rpc conversation ids = %v, want empty list", ids)
				}
				return &msgpb.GetConversationsSeqStateResponse{States: []*msgpb.ConversationSeqState{
					{ConversationId: agentOwnedSingleConversation, MaxSeq: 7, HasReadSeq: 3, UnreadCount: 4},
					{ConversationId: "group:grp_agent", MaxSeq: 2, HasReadSeq: 2},
				}}, nil
			}
			recorder := performAgentChat(
				AgentGetConversationSeqsHandler(env.svc),
				agentChatHumanRequest(http.MethodGet, target, "", nil),
			)
			envelope := requireAgentChatOK(t, recorder)
			if !strings.Contains(string(envelope.Data), `"conversationId":"`+agentOwnedSingleConversation+`"`) ||
				!strings.Contains(string(envelope.Data), `"conversationId":"group:grp_agent"`) {
				t.Fatalf("data = %s, want all readable states from msg-rpc", envelope.Data)
			}
			if len(env.accounts.calls) != 1 {
				t.Fatalf("empty query must still resolve pairing; account calls = %d", len(env.accounts.calls))
			}
			if len(env.msg.seqsCalls) != 1 {
				t.Fatalf("empty query msg rpc calls = %d, want 1", len(env.msg.seqsCalls))
			}
			if got := env.msg.seqsCalls[0].GetUserId(); got != agentChatAgentInternalID {
				t.Fatalf("msg rpc user_id = %q, want paired agent %q", got, agentChatAgentInternalID)
			}
			if ids := env.msg.seqsCalls[0].GetConversationIds(); len(ids) != 0 {
				t.Fatalf("msg rpc conversation ids = %v, want empty list", ids)
			}
		})
	}

	// The same empty query without a paired Agent must fail visibly instead of
	// returning a fake empty list.
	unpaired := newAgentChatEnv()
	unpaired.accounts.agent = nil
	recorder := performAgentChat(
		AgentGetConversationSeqsHandler(unpaired.svc),
		agentChatHumanRequest(http.MethodGet, "/agent/conversations/seqs", "", nil),
	)
	requireAgentChatError(t, recorder, http.StatusForbidden, "FORBIDDEN")
	if len(unpaired.msg.seqsCalls) != 0 {
		t.Fatalf("unpaired human reached msg rpc")
	}
}

func TestAgentGetConversationSeqsRejectsMissingOrForeignConversations(t *testing.T) {
	cases := []struct {
		name         string
		conversation string
		wantStatus   int
		wantCode     string
	}{
		{name: "foreign single", conversation: "single:hum_a:hum_b", wantStatus: http.StatusForbidden, wantCode: "FORBIDDEN"},
		{name: "opaque arbitrary", conversation: "tenant:abc", wantStatus: http.StatusBadRequest, wantCode: "INVALID_ARGUMENT"},
		{name: "malformed single", conversation: "single:only_one", wantStatus: http.StatusBadRequest, wantCode: "INVALID_ARGUMENT"},
		{name: "empty group", conversation: "group:", wantStatus: http.StatusBadRequest, wantCode: "INVALID_ARGUMENT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newAgentChatEnv()
			recorder := performAgentChat(
				AgentGetConversationSeqsHandler(env.svc),
				agentChatHumanRequest(http.MethodGet, "/agent/conversations/seqs?conversationIds="+tc.conversation, "", nil),
			)
			requireAgentChatError(t, recorder, tc.wantStatus, tc.wantCode)
			if len(env.msg.seqsCalls) != 0 {
				t.Fatalf("rejected conversation reached msg rpc: %+v", env.msg.seqsCalls)
			}
		})
	}
}

func TestAgentGetConversationSeqsPropagatesGroupOwnershipRejection(t *testing.T) {
	env := newAgentChatEnv()
	env.msg.seqsFn = func(_ context.Context, in *msgpb.GetConversationsSeqStateRequest) (*msgpb.GetConversationsSeqStateResponse, error) {
		if in.GetUserId() != agentChatAgentInternalID {
			t.Fatalf("msg rpc user_id = %q, want paired agent", in.GetUserId())
		}
		return nil, status.Error(codes.PermissionDenied, "caller is not a conversation participant")
	}
	recorder := performAgentChat(
		AgentGetConversationSeqsHandler(env.svc),
		agentChatHumanRequest(http.MethodGet, "/agent/conversations/seqs?conversationIds=group:grp_foreign", "", nil),
	)
	envelope := requireAgentChatError(t, recorder, http.StatusForbidden, "FORBIDDEN")
	if !strings.Contains(envelope.Message, "participant") {
		t.Fatalf("error message = %q", envelope.Message)
	}
	if len(env.msg.seqsCalls) != 1 {
		t.Fatalf("group ownership check must reach msg rpc once; calls = %d", len(env.msg.seqsCalls))
	}
}

func TestAgentPullMessagesResolvesPairedAgent(t *testing.T) {
	env := newAgentChatEnv()
	env.msg.pullFn = func(_ context.Context, in *msgpb.PullMessagesRequest) (*msgpb.PullMessagesResponse, error) {
		return &msgpb.PullMessagesResponse{
			Messages: []*msgpb.Message{{
				PublicServerMsgId: "msg_public_1",
				ClientMsgId:       "client-1",
				ConversationId:    in.GetConversationId(),
				Seq:               4,
				SenderId:          agentChatAgentInternalID,
				PublicSenderId:    agentChatAgentPublicID,
				MessageOrigin:     "human",
				ContentType:       "text",
				Content:           "hello",
			}},
			IsEnd:   true,
			NextSeq: 5,
		}, nil
	}
	recorder := performAgentChat(
		AgentPullMessagesHandler(env.svc),
		agentChatHumanRequest(http.MethodGet, "/agent/conversations/"+agentOwnedSingleConversation+"/messages?fromSeq=1&limit=20&order=asc", "", varsAgentConversation(agentOwnedSingleConversation)),
	)
	envelope := requireAgentChatOK(t, recorder)
	if !strings.Contains(string(envelope.Data), `"serverMsgId":"msg_public_1"`) ||
		!strings.Contains(string(envelope.Data), `"messageOrigin":"human"`) {
		t.Fatalf("data = %s", envelope.Data)
	}
	if len(env.msg.pullCalls) != 1 {
		t.Fatalf("msg pull calls = %d, want 1", len(env.msg.pullCalls))
	}
	got := env.msg.pullCalls[0]
	if got.GetUserId() != agentChatAgentInternalID {
		t.Fatalf("msg rpc user_id = %q, want paired agent %q", got.GetUserId(), agentChatAgentInternalID)
	}
	if got.GetConversationId() != agentOwnedSingleConversation || got.GetFromSeq() != 1 || got.GetLimit() != 20 || got.GetOrder() != "asc" {
		t.Fatalf("msg pull request = %+v", got)
	}
}

func TestAgentPullMessagesRejectsForeignAndArbitraryConversations(t *testing.T) {
	for _, tc := range []struct {
		name         string
		target       string
		conversation string
		wantStatus   int
		wantCode     string
	}{
		{name: "foreign single", target: "/agent/conversations/single:hum_a:hum_b/messages", conversation: "single:hum_a:hum_b", wantStatus: http.StatusForbidden, wantCode: "FORBIDDEN"},
		{name: "opaque arbitrary", target: "/agent/conversations/tenant:abc/messages", conversation: "tenant:abc", wantStatus: http.StatusBadRequest, wantCode: "INVALID_ARGUMENT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newAgentChatEnv()
			recorder := performAgentChat(
				AgentPullMessagesHandler(env.svc),
				agentChatHumanRequest(http.MethodGet, tc.target, "", varsAgentConversation(tc.conversation)),
			)
			requireAgentChatError(t, recorder, tc.wantStatus, tc.wantCode)
			if len(env.msg.pullCalls) != 0 {
				t.Fatalf("rejected conversation reached msg rpc")
			}
		})
	}
}

func TestAgentPullMessagesPropagatesGroupOwnershipRejection(t *testing.T) {
	env := newAgentChatEnv()
	env.msg.pullFn = func(_ context.Context, in *msgpb.PullMessagesRequest) (*msgpb.PullMessagesResponse, error) {
		if in.GetUserId() != agentChatAgentInternalID {
			t.Fatalf("msg rpc user_id = %q, want paired agent", in.GetUserId())
		}
		return nil, status.Error(codes.PermissionDenied, "requester is not a group member")
	}
	recorder := performAgentChat(
		AgentPullMessagesHandler(env.svc),
		agentChatHumanRequest(http.MethodGet, "/agent/conversations/group:grp_foreign/messages", "", varsAgentConversation("group:grp_foreign")),
	)
	requireAgentChatError(t, recorder, http.StatusForbidden, "FORBIDDEN")
	if len(env.msg.pullCalls) != 1 {
		t.Fatalf("group ownership check calls = %d, want 1", len(env.msg.pullCalls))
	}
}

func TestAgentMarkConversationAsReadResolvesPairedAgent(t *testing.T) {
	env := newAgentChatEnv()
	env.msg.markReadFn = func(_ context.Context, in *msgpb.MarkConversationAsReadRequest) (*msgpb.MarkConversationAsReadResponse, error) {
		return &msgpb.MarkConversationAsReadResponse{
			ConversationId: in.GetConversationId(),
			HasReadSeq:     in.GetHasReadSeq(),
			MaxSeq:         7,
			UnreadCount:    0,
			Updated:        true,
		}, nil
	}
	recorder := performAgentChat(
		AgentMarkConversationAsReadHandler(env.svc),
		agentChatHumanRequest(http.MethodPost, "/agent/conversations/"+agentOwnedSingleConversation+"/read", `{"hasReadSeq":7}`, varsAgentConversation(agentOwnedSingleConversation)),
	)
	envelope := requireAgentChatOK(t, recorder)
	if !strings.Contains(string(envelope.Data), `"updated":true`) {
		t.Fatalf("data = %s", envelope.Data)
	}
	if len(env.msg.markReadCalls) != 1 {
		t.Fatalf("msg mark-read calls = %d, want 1", len(env.msg.markReadCalls))
	}
	got := env.msg.markReadCalls[0]
	if got.GetUserId() != agentChatAgentInternalID || got.GetConversationId() != agentOwnedSingleConversation || got.GetHasReadSeq() != 7 {
		t.Fatalf("mark-read request = %+v", got)
	}
}

func TestAgentMarkConversationAsReadRejectsForeignConversation(t *testing.T) {
	env := newAgentChatEnv()
	recorder := performAgentChat(
		AgentMarkConversationAsReadHandler(env.svc),
		agentChatHumanRequest(http.MethodPost, "/agent/conversations/single:hum_a:hum_b/read", `{"hasReadSeq":1}`, varsAgentConversation("single:hum_a:hum_b")),
	)
	requireAgentChatError(t, recorder, http.StatusForbidden, "FORBIDDEN")
	if len(env.msg.markReadCalls) != 0 {
		t.Fatalf("foreign conversation reached msg rpc")
	}
}

func TestAgentSendMessagePersistsPairedAgentAndHumanOrigin(t *testing.T) {
	for _, senderID := range []string{"", agentChatAgentInternalID, agentChatAgentPublicID} {
		t.Run("sender="+senderID, func(t *testing.T) {
			env := newAgentChatEnv()
			env.msg.sendFn = func(_ context.Context, in *msgpb.SendMessageRequest) (*msgpb.SendMessageResponse, error) {
				return &msgpb.SendMessageResponse{
					Message: &msgpb.Message{
						PublicServerMsgId: "msg_sent_1",
						ClientMsgId:       in.GetClientMsgId(),
						ConversationId:    "single:" + agentChatAgentPublicID + ":" + "hum_peer",
						Seq:               1,
						SenderId:          in.GetSenderId(),
						PublicSenderId:    agentChatAgentPublicID,
						MessageOrigin:     in.GetMessageOrigin(),
						ContentType:       in.GetContentType(),
						Content:           in.GetContent(),
					},
				}, nil
			}
			body := `{"senderId":"` + senderID + `","receiverId":"hum_peer","chatType":"single","clientMsgId":"client-1","contentType":"text","content":"hi from human"}`
			recorder := performAgentChat(
				AgentSendMessageHandler(env.svc),
				agentChatHumanRequest(http.MethodPost, "/agent/messages", body, nil),
			)
			envelope := requireAgentChatOK(t, recorder)
			if !strings.Contains(string(envelope.Data), `"senderId":"agt_agent"`) ||
				!strings.Contains(string(envelope.Data), `"messageOrigin":"human"`) {
				t.Fatalf("data = %s", envelope.Data)
			}
			if len(env.msg.sendCalls) != 1 {
				t.Fatalf("msg send calls = %d, want 1", len(env.msg.sendCalls))
			}
			got := env.msg.sendCalls[0]
			if got.GetSenderId() != agentChatAgentInternalID {
				t.Fatalf("persisted sender_id = %q, want paired agent %q", got.GetSenderId(), agentChatAgentInternalID)
			}
			if got.GetMessageOrigin() != "human" {
				t.Fatalf("message_origin = %q, want human", got.GetMessageOrigin())
			}
			if got.GetAgentAccountId() != "" || got.GetTriggerServerMsgId() != "" || got.GetAgentRunId() != "" || got.GetAllowRecursiveTrigger() {
				t.Fatalf("agent metadata must stay empty: %+v", got)
			}
			if got.GetReceiverId() != "hum_peer" || got.GetChatType() != "single" || got.GetContent() != "hi from human" {
				t.Fatalf("send request = %+v", got)
			}
			if len(env.users.calls) != 1 || len(env.accounts.calls) != 1 {
				t.Fatalf("pairing lookup calls = users:%d accounts:%d, want 1/1", len(env.users.calls), len(env.accounts.calls))
			}
		})
	}
}

func TestAgentSendMessageRejectsSenderMismatch(t *testing.T) {
	for _, senderID := range []string{agentChatHumanInternalID, "agt_other", "usr_other"} {
		t.Run("sender="+senderID, func(t *testing.T) {
			env := newAgentChatEnv()
			body := `{"senderId":"` + senderID + `","receiverId":"hum_peer","chatType":"single","clientMsgId":"client-1","contentType":"text","content":"hi"}`
			recorder := performAgentChat(
				AgentSendMessageHandler(env.svc),
				agentChatHumanRequest(http.MethodPost, "/agent/messages", body, nil),
			)
			requireAgentChatError(t, recorder, http.StatusBadRequest, "INVALID_ARGUMENT")
			if len(env.msg.sendCalls) != 0 {
				t.Fatalf("mismatched sender reached msg rpc")
			}
		})
	}
}

func TestAgentSendMessageRejectsClientOriginOverride(t *testing.T) {
	bodies := map[string]string{
		"messageOrigin":         `{"receiverId":"hum_peer","chatType":"single","clientMsgId":"c1","contentType":"text","content":"hi","messageOrigin":"ai"}`,
		"messageOrigin human":   `{"receiverId":"hum_peer","chatType":"single","clientMsgId":"c2","contentType":"text","content":"hi","messageOrigin":"human"}`,
		"agentAccountId":        `{"receiverId":"hum_peer","chatType":"single","clientMsgId":"c3","contentType":"text","content":"hi","agentAccountId":"agt_other"}`,
		"triggerServerMsgId":    `{"receiverId":"hum_peer","chatType":"single","clientMsgId":"c4","contentType":"text","content":"hi","triggerServerMsgId":"msg_x"}`,
		"agentRunId":            `{"receiverId":"hum_peer","chatType":"single","clientMsgId":"c5","contentType":"text","content":"hi","agentRunId":"run_x"}`,
		"allowRecursiveTrigger": `{"receiverId":"hum_peer","chatType":"single","clientMsgId":"c6","contentType":"text","content":"hi","allowRecursiveTrigger":true}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			env := newAgentChatEnv()
			recorder := performAgentChat(
				AgentSendMessageHandler(env.svc),
				agentChatHumanRequest(http.MethodPost, "/agent/messages", body, nil),
			)
			requireAgentChatError(t, recorder, http.StatusBadRequest, "INVALID_ARGUMENT")
			if len(env.msg.sendCalls) != 0 {
				t.Fatalf("origin override reached msg rpc")
			}
		})
	}
}

func TestAgentSendMessageMapsRpcErrors(t *testing.T) {
	env := newAgentChatEnv()
	env.msg.sendFn = func(_ context.Context, in *msgpb.SendMessageRequest) (*msgpb.SendMessageResponse, error) {
		return nil, status.Error(codes.PermissionDenied, "sender is not a group member")
	}
	recorder := performAgentChat(
		AgentSendMessageHandler(env.svc),
		agentChatHumanRequest(http.MethodPost, "/agent/messages", `{"receiverId":"hum_peer","groupId":"grp_x","chatType":"group","clientMsgId":"c1","contentType":"text","content":"hi"}`, nil),
	)
	envelope := requireAgentChatError(t, recorder, http.StatusForbidden, "FORBIDDEN")
	if !strings.Contains(envelope.Message, "group member") {
		t.Fatalf("error message = %q", envelope.Message)
	}
}

func TestAgentChatHandlersRejectAgentTokensAndUnpairedHumans(t *testing.T) {
	type routeCase struct {
		name    string
		handler func(*svc.ServiceContext) http.HandlerFunc
		method  string
		target  string
		body    string
		vars    map[string]string
	}
	routes := []routeCase{
		{
			name:    "seqs",
			handler: AgentGetConversationSeqsHandler,
			method:  http.MethodGet,
			target:  "/agent/conversations/seqs?conversationIds=" + agentOwnedSingleConversation,
		},
		{
			name:    "pull",
			handler: AgentPullMessagesHandler,
			method:  http.MethodGet,
			target:  "/agent/conversations/" + agentOwnedSingleConversation + "/messages",
			vars:    varsAgentConversation(agentOwnedSingleConversation),
		},
		{
			name:    "send",
			handler: AgentSendMessageHandler,
			method:  http.MethodPost,
			target:  "/agent/messages",
			body:    `{"receiverId":"hum_peer","chatType":"single","clientMsgId":"c1","contentType":"text","content":"hi"}`,
		},
		{
			name:    "read",
			handler: AgentMarkConversationAsReadHandler,
			method:  http.MethodPost,
			target:  "/agent/conversations/" + agentOwnedSingleConversation + "/read",
			body:    `{"hasReadSeq":1}`,
			vars:    varsAgentConversation(agentOwnedSingleConversation),
		},
	}
	for _, tc := range routes {
		t.Run(tc.name+"/agent token", func(t *testing.T) {
			env := newAgentChatEnv()
			recorder := performAgentChat(tc.handler(env.svc), agentChatAgentTokenRequest(tc.method, tc.target, tc.body, tc.vars))
			envelope := requireAgentChatError(t, recorder, http.StatusForbidden, "FORBIDDEN")
			if !strings.Contains(envelope.Message, "human account required") {
				t.Fatalf("error message = %q", envelope.Message)
			}
			if len(env.users.calls) != 0 || len(env.accounts.calls) != 0 {
				t.Fatalf("agent token triggered identity lookup: users=%v accounts=%d", env.users.calls, len(env.accounts.calls))
			}
			assertNoAgentChatMsgCalls(t, env.msg)
		})
		t.Run(tc.name+"/missing pairing", func(t *testing.T) {
			env := newAgentChatEnv()
			env.accounts.agent = nil
			recorder := performAgentChat(tc.handler(env.svc), agentChatHumanRequest(tc.method, tc.target, tc.body, tc.vars))
			envelope := requireAgentChatError(t, recorder, http.StatusForbidden, "FORBIDDEN")
			if !strings.Contains(envelope.Message, "paired agent") {
				t.Fatalf("error message = %q", envelope.Message)
			}
			assertNoAgentChatMsgCalls(t, env.msg)
		})
		t.Run(tc.name+"/identity notfound", func(t *testing.T) {
			env := newAgentChatEnv()
			env.accounts.err = status.Error(codes.NotFound, "account not found")
			recorder := performAgentChat(tc.handler(env.svc), agentChatHumanRequest(tc.method, tc.target, tc.body, tc.vars))
			envelope := requireAgentChatError(t, recorder, http.StatusForbidden, "FORBIDDEN")
			if !strings.Contains(envelope.Message, "paired agent") {
				t.Fatalf("error message = %q", envelope.Message)
			}
			assertNoAgentChatMsgCalls(t, env.msg)
		})
	}
}

func assertNoAgentChatMsgCalls(t *testing.T, fake *fakeAgentChatMsgRPC) {
	t.Helper()
	if len(fake.sendCalls) != 0 || len(fake.pullCalls) != 0 || len(fake.seqsCalls) != 0 || len(fake.markReadCalls) != 0 {
		t.Fatalf("rejected request reached msg rpc: send=%d pull=%d seqs=%d read=%d",
			len(fake.sendCalls), len(fake.pullCalls), len(fake.seqsCalls), len(fake.markReadCalls))
	}
}

func TestAgentChatIdentityGuardCases(t *testing.T) {
	t.Run("unauthenticated", func(t *testing.T) {
		env := newAgentChatEnv()
		req := agentChatRequest(http.MethodGet, "/agent/conversations/seqs", "", nil, "", "", "")
		recorder := performAgentChat(AgentGetConversationSeqsHandler(env.svc), req)
		requireAgentChatError(t, recorder, http.StatusUnauthorized, "UNAUTHENTICATED")
		assertNoAgentChatMsgCalls(t, env.msg)
	})
	t.Run("agent account returned for human token", func(t *testing.T) {
		env := newAgentChatEnv()
		env.users.user = agentChatAgentEntity()
		recorder := performAgentChat(
			AgentGetConversationSeqsHandler(env.svc),
			agentChatHumanRequest(http.MethodGet, "/agent/conversations/seqs", "", nil),
		)
		requireAgentChatError(t, recorder, http.StatusForbidden, "FORBIDDEN")
		assertNoAgentChatMsgCalls(t, env.msg)
	})
	t.Run("identity unavailable", func(t *testing.T) {
		env := newAgentChatEnv()
		env.svc.Users = nil
		recorder := performAgentChat(
			AgentGetConversationSeqsHandler(env.svc),
			agentChatHumanRequest(http.MethodGet, "/agent/conversations/seqs", "", nil),
		)
		requireAgentChatError(t, recorder, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
	})
	t.Run("identity lookup error propagates", func(t *testing.T) {
		env := newAgentChatEnv()
		env.users.err = status.Error(codes.Unavailable, "identity down")
		recorder := performAgentChat(
			AgentGetConversationSeqsHandler(env.svc),
			agentChatHumanRequest(http.MethodGet, "/agent/conversations/seqs", "", nil),
		)
		requireAgentChatError(t, recorder, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
	})
	t.Run("paired account not an agent is rejected", func(t *testing.T) {
		env := newAgentChatEnv()
		wrong := agentChatAgentEntity()
		wrong.AccountType = ctxuser.AccountTypeHuman
		env.accounts.agent = wrong
		recorder := performAgentChat(
			AgentGetConversationSeqsHandler(env.svc),
			agentChatHumanRequest(http.MethodGet, "/agent/conversations/seqs", "", nil),
		)
		requireAgentChatError(t, recorder, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
	})
}

func TestExistingHumanSendStillUsesTokenUserAndDefaultOrigin(t *testing.T) {
	env := newAgentChatEnv()
	var got *msgpb.SendMessageRequest
	env.msg.sendFn = func(_ context.Context, in *msgpb.SendMessageRequest) (*msgpb.SendMessageResponse, error) {
		got = in
		return &msgpb.SendMessageResponse{Message: &msgpb.Message{
			ServerMsgId:    "1",
			SenderId:       in.GetSenderId(),
			ConversationId: "single:usr_receiver:usr_human",
			Seq:            1,
		}}, nil
	}
	recorder := performAgentChat(
		SendMessageHandler(env.svc),
		agentChatHumanRequest(http.MethodPost, "/messages", `{"receiverId":"usr_receiver","chatType":"single","clientMsgId":"client-human-1","contentType":"text","content":"hi"}`, nil),
	)
	requireAgentChatOK(t, recorder)
	if got == nil || got.GetSenderId() != agentChatHumanInternalID {
		t.Fatalf("existing human send sender = %+v, want token user", got)
	}
	if got.GetMessageOrigin() != "" {
		t.Fatalf("existing human send origin = %q, want empty (msg-rpc default human)", got.GetMessageOrigin())
	}
	if len(env.users.calls) != 0 || len(env.accounts.calls) != 0 {
		t.Fatalf("existing human send must not resolve paired agent: users=%v accounts=%d", env.users.calls, len(env.accounts.calls))
	}
}
