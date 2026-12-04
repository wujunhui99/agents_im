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
	"github.com/wujunhui99/agents_im/service/msg/rpc/msgclient"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"

	"google.golang.org/grpc"
)

// fakeSeqsRPC records whether the gateway reached msg-rpc. Empty
// conversationIds must be answered by the gateway without an RPC round trip.
type fakeSeqsRPC struct {
	msgclient.Msg
	calls  int
	gotIDs []string
	resp   *msgpb.GetConversationsSeqStateResponse
}

func (f *fakeSeqsRPC) GetConversationsSeqState(_ context.Context, in *msgpb.GetConversationsSeqStateRequest, _ ...grpc.CallOption) (*msgpb.GetConversationsSeqStateResponse, error) {
	f.calls++
	f.gotIDs = append([]string(nil), in.GetConversationIds()...)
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

// GET /conversations/seqs?conversationIds= used to return 500. Empty, comma-only
// and whitespace-only values are all "no ids": 200, an empty array, no RPC call.
func TestGetConversationSeqsHandlerEmptyIDsReturnsEmptyStates(t *testing.T) {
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
			fake := &fakeSeqsRPC{}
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
			if body.Data.States == nil || len(body.Data.States) != 0 {
				t.Fatalf("states = %#v, want present empty array; body=%s", body.Data.States, recorder.Body.String())
			}
			if !strings.Contains(recorder.Body.String(), `"states":[]`) {
				t.Fatalf("states must serialize as [], got body=%s", recorder.Body.String())
			}
			if fake.calls != 0 {
				t.Fatalf("msg-rpc calls = %d, want 0 for empty conversationIds", fake.calls)
			}
		})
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
		t.Fatalf("msg-rpc calls = %d, want 1", fake.calls)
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
