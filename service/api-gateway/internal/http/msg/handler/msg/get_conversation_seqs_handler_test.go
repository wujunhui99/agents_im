package msg

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"github.com/wujunhui99/agents_im/service/messages/msgclient"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"

	"google.golang.org/grpc"
)

// fakeSeqsRPC records every messages call. Empty conversationIds must still reach
// messages so it can list and access-filter all readable conversations.
type fakeSeqsRPC struct {
	msgclient.Msg
	calls   int
	gotIDs  []string
	gotUser string
	resp    *msgpb.GetConversationsSeqStateResponse
}

func (f *fakeSeqsRPC) GetConversationsSeqState(_ context.Context, in *msgpb.GetConversationsSeqStateRequest, _ ...grpc.CallOption) (*msgpb.GetConversationsSeqStateResponse, error) {
	f.calls++
	f.gotIDs = append([]string(nil), in.GetConversationIds()...)
	f.gotUser = in.GetUserId()
	if f.resp != nil {
		return f.resp, nil
	}
	return &msgpb.GetConversationsSeqStateResponse{}, nil
}

type seqsResponseBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    struct {
		States []json.RawMessage `json:"states"`
	} `json:"data"`
}

func serveSeqs(t *testing.T, fake *fakeSeqsRPC, conversationIDs string, withParam bool) *httptest.ResponseRecorder {
	t.Helper()
	target := "/conversations/seqs"
	if withParam {
		target += "?" + url.Values{"conversationIds": {conversationIDs}}.Encode()
	}
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req = req.WithContext(context.WithValue(req.Context(), ctxuser.UserIDClaim, "usr_test"))
	recorder := httptest.NewRecorder()
	GetConversationSeqsHandler(&svc.ServiceContext{MsgRPC: fake}).ServeHTTP(recorder, req)
	return recorder
}

// GET /conversations/seqs with empty, comma-only, whitespace-only or absent
// conversationIds means "list all readable conversations": the gateway forwards
// an empty id list to messages and returns the states messages reports.
func TestGetConversationSeqsHandlerEmptyIDsListsAllReadableStates(t *testing.T) {
	cases := []struct {
		name         string
		conversation string
		withParam    bool
	}{
		{name: "empty value", conversation: "", withParam: true},
		{name: "only comma", conversation: ",", withParam: true},
		{name: "only whitespace", conversation: "   ", withParam: true},
		{name: "commas and whitespace", conversation: " , , ", withParam: true},
		{name: "parameter absent", withParam: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeSeqsRPC{resp: &msgpb.GetConversationsSeqStateResponse{
				States: []*msgpb.ConversationSeqState{
					{ConversationId: "single:usr_test:usr_a", MaxSeq: 7, HasReadSeq: 3, UnreadCount: 4},
					{ConversationId: "group:grp_1", MaxSeq: 2, HasReadSeq: 2},
				},
			}}
			recorder := serveSeqs(t, fake, tc.conversation, tc.withParam)

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
			}
			var body seqsResponseBody
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v; body=%s", err, recorder.Body.String())
			}
			if body.Code != "OK" || body.Message != "ok" {
				t.Fatalf("code/message = %q/%q, want OK/ok", body.Code, body.Message)
			}
			if len(body.Data.States) != 2 {
				t.Fatalf("states = %#v, want the 2 states from messages; body=%s", body.Data.States, recorder.Body.String())
			}
			if !strings.Contains(recorder.Body.String(), `"conversationId":"single:usr_test:usr_a"`) {
				t.Fatalf("response missing readable state, body=%s", recorder.Body.String())
			}
			if fake.calls != 1 {
				t.Fatalf("messages calls = %d, want 1 for empty conversationIds", fake.calls)
			}
			if fake.gotUser != "usr_test" {
				t.Fatalf("messages user_id = %q, want token user usr_test", fake.gotUser)
			}
			if len(fake.gotIDs) != 0 {
				t.Fatalf("messages conversation ids = %v, want empty list", fake.gotIDs)
			}
		})
	}
}

// When messages reports no readable conversations, the response keeps a present
// empty states array (not null) with 200.
func TestGetConversationSeqsHandlerEmptyIDsEmptyStateArray(t *testing.T) {
	fake := &fakeSeqsRPC{}
	recorder := serveSeqs(t, fake, "", true)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	var body seqsResponseBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, recorder.Body.String())
	}
	if body.Code != "OK" || body.Message != "ok" {
		t.Fatalf("code/message = %q/%q, want OK/ok", body.Code, body.Message)
	}
	if body.Data.States == nil || len(body.Data.States) != 0 {
		t.Fatalf("states = %#v, want present empty array; body=%s", body.Data.States, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"states":[]`) {
		t.Fatalf("states must serialize as [], got body=%s", recorder.Body.String())
	}
	if fake.calls != 1 || len(fake.gotIDs) != 0 {
		t.Fatalf("messages calls=%d ids=%v, want 1 call with empty ids", fake.calls, fake.gotIDs)
	}
}

// Control case: non-empty ids still take the RPC path with trimmed values.
func TestGetConversationSeqsHandlerForwardsNonEmptyIDs(t *testing.T) {
	fake := &fakeSeqsRPC{resp: &msgpb.GetConversationsSeqStateResponse{
		States: []*msgpb.ConversationSeqState{{ConversationId: "conv_a", MaxSeq: 7, HasReadSeq: 3, UnreadCount: 4}},
	}}
	recorder := serveSeqs(t, fake, " conv_a , conv_b ,", true)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	if fake.calls != 1 {
		t.Fatalf("messages calls = %d, want 1", fake.calls)
	}
	if got := strings.Join(fake.gotIDs, ","); got != "conv_a,conv_b" {
		t.Fatalf("rpc conversation ids = %q, want conv_a,conv_b", got)
	}
	var body seqsResponseBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, recorder.Body.String())
	}
	if len(body.Data.States) != 1 {
		t.Fatalf("states = %d, want 1; body=%s", len(body.Data.States), recorder.Body.String())
	}
}
