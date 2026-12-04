package gatewayclient

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"

	"google.golang.org/grpc"

	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	gatewaypb "github.com/wujunhui99/agents_im_protocol/gateway/v1"
)

// fakeConn is one gateway instance. batch[i] holds the recipient results it
// reports for event i of the request; calls/lastReq let tests assert that one
// batch produced exactly one RPC per instance.
type fakeConn struct {
	mu      sync.Mutex
	batch   [][]*gatewaypb.RecipientDeliveryResult
	err     error
	calls   int
	lastReq *gatewaypb.BatchPushEventsReq
}

func (f *fakeConn) BatchPushOneMsg(ctx context.Context, req *gatewaypb.BatchPushOneMsgReq, opts ...grpc.CallOption) (*gatewaypb.BatchPushOneMsgResp, error) {
	resp, err := f.BatchPushEvents(ctx, &gatewaypb.BatchPushEventsReq{Events: []*gatewaypb.PushEvent{{
		EventType:      "message_received",
		ConversationId: req.GetConversationId(),
		PushToUserIds:  req.GetPushToUserIds(),
		EventJson:      req.GetEventJson(),
	}}}, opts...)
	if err != nil {
		return nil, err
	}
	var recipients []*gatewaypb.RecipientDeliveryResult
	if len(resp.GetResults()) > 0 {
		recipients = resp.GetResults()[0].GetRecipients()
	}
	return &gatewaypb.BatchPushOneMsgResp{Recipients: recipients}, nil
}

func (f *fakeConn) BatchPushEvents(_ context.Context, req *gatewaypb.BatchPushEventsReq, _ ...grpc.CallOption) (*gatewaypb.BatchPushEventsResp, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastReq = req
	if f.err != nil {
		return nil, f.err
	}
	results := make([]*gatewaypb.PushEventResult, len(req.GetEvents()))
	for i := range req.GetEvents() {
		var recipients []*gatewaypb.RecipientDeliveryResult
		if i < len(f.batch) {
			recipients = f.batch[i]
		}
		results[i] = &gatewaypb.PushEventResult{Index: int32(i), Recipients: recipients}
	}
	return &gatewaypb.BatchPushEventsResp{Results: results}, nil
}

func (f *fakeConn) Close() error { return nil }

func (f *fakeConn) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func delivered(userID string) *gatewaypb.RecipientDeliveryResult {
	return &gatewaypb.RecipientDeliveryResult{UserId: userID, Status: delivery.StatusDelivered}
}

func offline(userID string) *gatewaypb.RecipientDeliveryResult {
	return &gatewaypb.RecipientDeliveryResult{UserId: userID, Status: delivery.StatusOffline}
}

func newTestClient(conns map[string]conn) *Client {
	return &Client{conns: conns}
}

func TestBroadcastAggregatesDeliveredAcrossGateways(t *testing.T) {
	// userA delivered on gw1, userB delivered on gw2, userC nowhere → offline.
	c := newTestClient(map[string]conn{
		"gw1": &fakeConn{batch: [][]*gatewaypb.RecipientDeliveryResult{{delivered("userA"), offline("userB"), offline("userC")}}},
		"gw2": &fakeConn{batch: [][]*gatewaypb.RecipientDeliveryResult{{offline("userA"), delivered("userB"), offline("userC")}}},
	})

	result, err := c.Broadcast(context.Background(), Request{
		ConversationID: "conv1",
		RecipientIDs:   []string{"userA", "userB", "userC"},
	})
	if err != nil {
		t.Fatalf("broadcast: %v", err)
	}
	if !result.Delivered["userA"] || !result.Delivered["userB"] {
		t.Fatalf("expected userA+userB delivered, got %+v", result.Delivered)
	}
	if result.Delivered["userC"] {
		t.Fatalf("userC should not be delivered")
	}
	sort.Strings(result.OfflineUserIDs)
	if len(result.OfflineUserIDs) != 1 || result.OfflineUserIDs[0] != "userC" {
		t.Fatalf("expected offline=[userC], got %v", result.OfflineUserIDs)
	}
}

// TestBroadcastBatchIsOneRPCPerGatewayWithAllEvents is the RPC-count contract
// (issue #704 P1): a batch of N events produces exactly ONE BatchPushEvents call
// per gateway instance, carrying all N events, and per-event results are aligned
// by index.
func TestBroadcastBatchIsOneRPCPerGatewayWithAllEvents(t *testing.T) {
	gw1 := &fakeConn{batch: [][]*gatewaypb.RecipientDeliveryResult{
		{delivered("userA"), offline("userB")},   // event 0
		{offline("userA"), delivered("userB")},   // event 1
		{delivered("userA"), delivered("userB")}, // event 2
	}}
	gw2 := &fakeConn{batch: [][]*gatewaypb.RecipientDeliveryResult{
		{offline("userA"), offline("userB")},
		{offline("userA"), offline("userB")},
		{offline("userA"), offline("userB")},
	}}
	c := newTestClient(map[string]conn{"gw1": gw1, "gw2": gw2})

	requests := []Request{
		{ConversationID: "conv1", RecipientIDs: []string{"userA", "userB"}, EventType: "message_received", EventJSON: []byte(`{"type":"message_received"}`), TraceID: "trace-1"},
		{ConversationID: "conv1", RecipientIDs: []string{"userA", "userB"}, EventType: "message_received", EventJSON: []byte(`{"type":"message_received"}`)},
		{ConversationID: "conv2", RecipientIDs: []string{"userA", "userB"}, EventType: "message_received", EventJSON: []byte(`{"type":"message_received"}`)},
	}
	results, err := c.BroadcastBatch(context.Background(), requests)
	if err != nil {
		t.Fatalf("broadcast batch: %v", err)
	}
	if len(results) != len(requests) {
		t.Fatalf("results = %d, want %d", len(results), len(requests))
	}

	if got := gw1.callCount(); got != 1 {
		t.Fatalf("gw1 RPC calls = %d, want 1 for the whole batch", got)
	}
	if got := gw2.callCount(); got != 1 {
		t.Fatalf("gw2 RPC calls = %d, want 1 for the whole batch", got)
	}
	if got := len(gw1.lastReq.GetEvents()); got != len(requests) {
		t.Fatalf("gw1 carried %d events, want %d", got, len(requests))
	}
	if got := gw1.lastReq.GetEvents()[0]; got.GetConversationId() != "conv1" || got.GetEventType() != "message_received" || got.GetTraceId() != "trace-1" {
		t.Fatalf("event 0 encoded as %+v", got)
	}
	if got := gw1.lastReq.GetEvents()[2].GetConversationId(); got != "conv2" {
		t.Fatalf("event 2 conversation = %q, want conv2", got)
	}

	// event 0: A delivered on gw1; event 1: B delivered on gw1; event 2: both.
	if !results[0].Delivered["userA"] || results[0].Delivered["userB"] {
		t.Fatalf("event 0 delivered = %+v", results[0].Delivered)
	}
	if results[1].Delivered["userA"] || !results[1].Delivered["userB"] {
		t.Fatalf("event 1 delivered = %+v", results[1].Delivered)
	}
	if !results[2].Delivered["userA"] || !results[2].Delivered["userB"] {
		t.Fatalf("event 2 delivered = %+v", results[2].Delivered)
	}
	if len(results[0].OfflineUserIDs) != 1 || results[0].OfflineUserIDs[0] != "userB" {
		t.Fatalf("event 0 offline = %v, want [userB]", results[0].OfflineUserIDs)
	}
}

func TestBroadcastErrorsWhenAnyGatewayFails(t *testing.T) {
	// A gateway RPC failure must fail the whole call: the user might be on that
	// unreachable instance — declaring false offline would mis-route the push.
	c := newTestClient(map[string]conn{
		"gw1": &fakeConn{batch: [][]*gatewaypb.RecipientDeliveryResult{{delivered("userA")}}},
		"gw2": &fakeConn{err: errors.New("gw2 down")},
	})
	if _, err := c.Broadcast(context.Background(), Request{RecipientIDs: []string{"userA"}}); err == nil {
		t.Fatal("expected error when a gateway fails")
	}
	if _, err := c.BroadcastBatch(context.Background(), []Request{
		{RecipientIDs: []string{"userA"}},
		{RecipientIDs: []string{"userA"}},
	}); err == nil {
		t.Fatal("expected batch error when a gateway fails")
	}
}

func TestBroadcastNoConns(t *testing.T) {
	c := newTestClient(map[string]conn{})
	if _, err := c.Broadcast(context.Background(), Request{RecipientIDs: []string{"userA"}}); err == nil {
		t.Fatal("expected error with no gateway conns")
	}
	if results, err := c.BroadcastBatch(context.Background(), nil); err != nil || results != nil {
		t.Fatalf("empty batch = (%v, %v), want (nil, nil)", results, err)
	}
}

func TestNewTargetParsing(t *testing.T) {
	single, err := New(Config{Target: "msg-gateway-headless:9101"})
	if err != nil {
		t.Fatalf("single target: %v", err)
	}
	if single.host != "msg-gateway-headless" || single.port != "9101" || len(single.static) != 0 {
		t.Fatalf("unexpected single parse: host=%q port=%q static=%v", single.host, single.port, single.static)
	}

	list, err := New(Config{Target: "10.0.0.1:9101, 10.0.0.2:9101"})
	if err != nil {
		t.Fatalf("list target: %v", err)
	}
	if len(list.static) != 2 {
		t.Fatalf("expected 2 static targets, got %v", list.static)
	}

	if _, err := New(Config{Target: "  "}); err == nil {
		t.Fatal("expected error for empty target")
	}
}
