package gateway

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	gatewaypb "github.com/wujunhui99/agents_im_protocol/gateway/v1"
)

type fakeBatchDeliverer struct {
	batchCalls int
	requests   []delivery.ConversationEvent
	results    []delivery.Result
	batchErr   error

	singleCalls int
	singleErr   error
}

func (f *fakeBatchDeliverer) PushToConversation(_ context.Context, conversationID string, recipientUserIDs []string, event delivery.Event) (delivery.Result, error) {
	f.singleCalls++
	if f.singleErr != nil {
		return delivery.Result{}, f.singleErr
	}
	result := delivery.Result{ConversationID: conversationID}
	for _, userID := range recipientUserIDs {
		result.AddRecipient(delivery.RecipientResult{UserID: userID, Status: delivery.StatusDelivered})
	}
	return result, nil
}

func (f *fakeBatchDeliverer) PushEvents(_ context.Context, requests []delivery.ConversationEvent) ([]delivery.Result, error) {
	f.batchCalls++
	f.requests = requests
	if f.batchErr != nil {
		return nil, f.batchErr
	}
	return f.results, nil
}

// singleOnlyDeliverer implements only the single-event surface, forcing the
// per-event fallback in the gRPC server.
type singleOnlyDeliverer struct {
	calls int
}

func (f *singleOnlyDeliverer) PushToConversation(_ context.Context, conversationID string, recipientUserIDs []string, _ delivery.Event) (delivery.Result, error) {
	f.calls++
	result := delivery.Result{ConversationID: conversationID}
	for _, userID := range recipientUserIDs {
		result.AddRecipient(delivery.RecipientResult{UserID: userID, Status: delivery.StatusDelivered})
	}
	return result, nil
}

func eventJSON(serverMsgID, conversationID string) []byte {
	return []byte(`{"type":"message_received","data":{"server_msg_id":"` + serverMsgID + `","conversation_id":"` + conversationID + `","seq":1}}`)
}

// TestBatchPushEventsDeliversBatchInOneCall: two decodable events of a 3-event
// request become ONE batch delivery; the undecodable event is failed on its own
// and does not take the batch down.
func TestBatchPushEventsDeliversBatchInOneCall(t *testing.T) {
	deliverer := &fakeBatchDeliverer{results: []delivery.Result{
		{Recipients: []delivery.RecipientResult{{UserID: "usr_a", Status: delivery.StatusDelivered}}},
		{Recipients: []delivery.RecipientResult{{UserID: "usr_b", Status: delivery.StatusOffline}}},
	}}
	server := New(deliverer)

	response, err := server.BatchPushEvents(context.Background(), &gatewaypb.BatchPushEventsReq{Events: []*gatewaypb.PushEvent{
		{EventType: "message_received", ConversationId: "group:g1", PushToUserIds: []string{"usr_a"}, EventJson: eventJSON("m1", "group:g1")},
		{EventType: "message_received", ConversationId: "group:g1", PushToUserIds: []string{"usr_a"}, EventJson: []byte(`{not-json`)},
		{EventType: "message_received", ConversationId: "group:g1", PushToUserIds: []string{"usr_b"}, EventJson: []byte(`{"data":{"server_msg_id":"m3"}}`)},
	}})
	if err != nil {
		t.Fatalf("batch push: %v", err)
	}
	if deliverer.batchCalls != 1 {
		t.Fatalf("batch delivery calls = %d, want 1 for the whole RPC", deliverer.batchCalls)
	}
	if deliverer.singleCalls != 0 {
		t.Fatalf("single delivery calls = %d, want 0 (batch surface used)", deliverer.singleCalls)
	}
	if len(deliverer.requests) != 2 {
		t.Fatalf("batch requests = %d, want the 2 decodable events", len(deliverer.requests))
	}

	results := response.GetResults()
	if len(results) != 3 {
		t.Fatalf("results = %d, want one per event", len(results))
	}
	for i, result := range results {
		if int(result.GetIndex()) != i {
			t.Fatalf("result %d index = %d", i, result.GetIndex())
		}
	}
	if results[0].GetError() != "" || results[0].GetRecipients()[0].GetStatus() != delivery.StatusDelivered {
		t.Fatalf("event 0 result = %+v", results[0])
	}
	if results[1].GetError() == "" {
		t.Fatal("event 1 must carry a decode error")
	}
	if results[2].GetError() != "" || results[2].GetRecipients()[0].GetStatus() != delivery.StatusOffline {
		t.Fatalf("event 2 result = %+v", results[2])
	}

	// event_type from the wire fills a JSON payload that omits it; conversation_id
	// from the envelope fills a payload that omits it.
	if deliverer.requests[1].Event.Type != delivery.EventMessageReceived {
		t.Fatalf("event 2 type = %q, want %q", deliverer.requests[1].Event.Type, delivery.EventMessageReceived)
	}
	if deliverer.requests[1].Event.Data.ConversationID != "group:g1" {
		t.Fatalf("event 2 conversation = %q", deliverer.requests[1].Event.Data.ConversationID)
	}
	if deliverer.requests[1].Event.Data.ServerMsgID != "m3" {
		t.Fatalf("event 2 server_msg_id = %q", deliverer.requests[1].Event.Data.ServerMsgID)
	}
}

// TestBatchPushEventsFallsBackToSingleDelivery: a deliverer without the batch
// surface still works, one call per decodable event.
func TestBatchPushEventsFallsBackToSingleDelivery(t *testing.T) {
	deliverer := &singleOnlyDeliverer{}
	server := New(deliverer)
	response, err := server.BatchPushEvents(context.Background(), &gatewaypb.BatchPushEventsReq{Events: []*gatewaypb.PushEvent{
		{ConversationId: "group:g1", PushToUserIds: []string{"usr_a"}, EventJson: eventJSON("m1", "group:g1")},
		{ConversationId: "group:g1", PushToUserIds: []string{"usr_b"}, EventJson: eventJSON("m2", "group:g1")},
	}})
	if err != nil {
		t.Fatalf("batch push: %v", err)
	}
	if deliverer.calls != 2 {
		t.Fatalf("single delivery calls = %d, want 2", deliverer.calls)
	}
	if len(response.GetResults()) != 2 {
		t.Fatalf("results = %d, want 2", len(response.GetResults()))
	}
	for i, result := range response.GetResults() {
		if result.GetError() != "" || len(result.GetRecipients()) != 1 {
			t.Fatalf("result %d = %+v", i, result)
		}
	}
}

func TestBatchPushEventsRejectsEmptyRequest(t *testing.T) {
	server := New(&fakeBatchDeliverer{})
	if _, err := server.BatchPushEvents(context.Background(), &gatewaypb.BatchPushEventsReq{}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("empty request code = %v, want InvalidArgument", status.Code(err))
	}
	if _, err := server.BatchPushEvents(context.Background(), nil); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("nil request code = %v, want InvalidArgument", status.Code(err))
	}
}

func TestBatchPushEventsDelivererFailureIsUnavailable(t *testing.T) {
	server := New(&fakeBatchDeliverer{batchErr: errors.New("local delivery broken")})
	_, err := server.BatchPushEvents(context.Background(), &gatewaypb.BatchPushEventsReq{Events: []*gatewaypb.PushEvent{
		{ConversationId: "group:g1", PushToUserIds: []string{"usr_a"}, EventJson: eventJSON("m1", "group:g1")},
	}})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("code = %v, want Unavailable (caller retries the whole batch)", status.Code(err))
	}
}

// TestBatchPushOneMsgStillWorks keeps the single-event compatibility contract.
func TestBatchPushOneMsgStillWorks(t *testing.T) {
	deliverer := &fakeBatchDeliverer{}
	server := New(deliverer)
	response, err := server.BatchPushOneMsg(context.Background(), &gatewaypb.BatchPushOneMsgReq{
		ConversationId: "group:g1",
		PushToUserIds:  []string{"usr_a"},
		EventJson:      eventJSON("m1", "group:g1"),
	})
	if err != nil {
		t.Fatalf("single push: %v", err)
	}
	if deliverer.singleCalls != 1 {
		t.Fatalf("single delivery calls = %d, want 1", deliverer.singleCalls)
	}
	if len(response.GetRecipients()) != 1 || response.GetRecipients()[0].GetUserId() != "usr_a" {
		t.Fatalf("recipients = %+v", response.GetRecipients())
	}
}
