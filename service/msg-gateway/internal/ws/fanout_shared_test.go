package ws

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	wspb "github.com/wujunhui99/agents_im_protocol/ws/v1"
	"google.golang.org/protobuf/proto"
)

// newEncodedTestFrame encodes one message_received frame for queue/fanout tests.
func newEncodedTestFrame(t *testing.T, messageID string, seq int64) []byte {
	t.Helper()
	frame, err := encodeServerFrame([]*wspb.ServerEvent{{
		Event: &wspb.ServerEvent_MessageReceived{MessageReceived: &wspb.Message{
			ServerMsgId:    messageID,
			ConversationId: "group:shared",
			Seq:            seq,
			ContentType:    "text",
		}},
	}})
	if err != nil {
		t.Fatalf("encode test frame: %v", err)
	}
	return frame
}

func decodeTestFrame(t *testing.T, raw []byte) []*wspb.ServerEvent {
	t.Helper()
	if len(raw) < binaryFrameHeaderSize {
		t.Fatalf("frame is too short: %d bytes", len(raw))
	}
	size := int(binary.BigEndian.Uint32(raw[:binaryFrameHeaderSize]))
	if size != len(raw)-binaryFrameHeaderSize {
		t.Fatalf("frame length prefix = %d, payload = %d", size, len(raw)-binaryFrameHeaderSize)
	}
	frame := &wspb.ServerFrame{}
	if err := proto.Unmarshal(raw[binaryFrameHeaderSize:], frame); err != nil {
		t.Fatalf("unmarshal test frame: %v", err)
	}
	return frame.Events
}

func testMessageEvent(messageID string, seq int64) delivery.Event {
	return delivery.NewMessageEvent(delivery.EventMessageReceived, delivery.Message{
		ServerMsgID:    messageID,
		ClientMsgID:    "cmid-" + messageID,
		ConversationID: "group:shared",
		Seq:            seq,
		SenderID:       "usr_sender",
		GroupID:        "shared",
		ChatType:       "group",
		ContentType:    "text",
		Content:        `{"text":"` + messageID + `"}`,
	})
}

func newFakeBinaryConnection(t *testing.T, manager *ConnectionManager, userID string) *Connection {
	t.Helper()
	conn := &Connection{
		ID:     "conn_" + userID,
		UserID: userID,
		outbox: newOutboundQueue(),
	}
	conn.binary.Store(true)
	manager.Register(conn)
	return conn
}

// TestOutboundQueueSharesEncodedFrameAcrossConnections proves the N queues hold
// the exact same backing array: enqueueing a shared frame must not copy it.
func TestOutboundQueueSharesEncodedFrameAcrossConnections(t *testing.T) {
	frame := newEncodedTestFrame(t, "msg_shared_queue", 1)
	queues := make([]*outboundQueue, 8)
	for i := range queues {
		queues[i] = newOutboundQueue()
		if err := queues[i].enqueueEncodedFrame(frame, 3, false); err != nil {
			t.Fatalf("enqueue shared frame %d: %v", i, err)
		}
	}

	for i, queue := range queues {
		items := queue.take(10)
		if len(items) != 1 {
			t.Fatalf("queue %d take = %d items, want 1", i, len(items))
		}
		item := items[0]
		if item.rawFrame == nil {
			t.Fatalf("queue %d item has no raw frame", i)
		}
		if item.eventsCount != 3 {
			t.Fatalf("queue %d events count = %d, want 3", i, item.eventsCount)
		}
		if &item.rawFrame[0] != &frame[0] {
			t.Fatalf("queue %d copied the shared frame instead of sharing it", i)
		}
		if queue.pendingCount() != 0 {
			t.Fatalf("queue %d pending = %d, want 0", i, queue.pendingCount())
		}
	}
}

// TestDeliverySharesEncodedFrameAcrossRecipients covers the fanout fast path:
// many users with the same ordered event set share one encoded []byte.
func TestDeliverySharesEncodedFrameAcrossRecipients(t *testing.T) {
	manager := NewConnectionManager()
	const connectionCount = 16
	conns := make([]*Connection, 0, connectionCount)
	recipients := make([]string, 0, connectionCount)
	for i := 0; i < connectionCount; i++ {
		userID := fmt.Sprintf("usr_shared_%d", i)
		conns = append(conns, newFakeBinaryConnection(t, manager, userID))
		recipients = append(recipients, userID)
	}

	dispatcher := NewPresenceAwareDeliveryDispatcher(manager, nil, "")
	requests := []delivery.ConversationEvent{
		{ConversationID: "group:shared", RecipientUserIDs: recipients, Event: testMessageEvent("msg_shared_1", 1)},
		{ConversationID: "group:shared", RecipientUserIDs: recipients, Event: testMessageEvent("msg_shared_2", 2)},
	}
	results, err := dispatcher.DeliverEvents(context.Background(), requests)
	if err != nil {
		t.Fatalf("deliver events: %v", err)
	}
	if len(results) != len(requests) {
		t.Fatalf("results = %d, want %d", len(results), len(requests))
	}
	for i, result := range results {
		if result.DeliveredRecipients != connectionCount || result.DeliveredConnections != connectionCount {
			t.Fatalf("result %d delivered = %d/%d, want %d/%d",
				i, result.DeliveredRecipients, result.DeliveredConnections, connectionCount, connectionCount)
		}
	}

	var sharedFrame []byte
	for i, conn := range conns {
		items := conn.outbox.take(10)
		if len(items) != 1 || items[0].rawFrame == nil {
			t.Fatalf("connection %d items = %+v, want one raw frame", i, items)
		}
		if items[0].eventsCount != len(requests) {
			t.Fatalf("connection %d events count = %d, want %d", i, items[0].eventsCount, len(requests))
		}
		if sharedFrame == nil {
			sharedFrame = items[0].rawFrame
			continue
		}
		if &items[0].rawFrame[0] != &sharedFrame[0] {
			t.Fatalf("connection %d got a different encoded frame; fanout did not share it", i)
		}
	}

	events := decodeTestFrame(t, sharedFrame)
	if len(events) != len(requests) {
		t.Fatalf("shared frame events = %d, want %d", len(events), len(requests))
	}
	if events[0].GetMessageReceived().GetServerMsgId() != "msg_shared_1" ||
		events[1].GetMessageReceived().GetServerMsgId() != "msg_shared_2" {
		t.Fatalf("shared frame events = %+v", events)
	}
}

// TestDeliveryKeepsDistinctEventSetsOnSeparateFrames is the per-connection
// safety net: users whose receiver-specific event sets differ must never share
// a frame just because they are delivered in the same batch.
func TestDeliveryKeepsDistinctEventSetsOnSeparateFrames(t *testing.T) {
	manager := NewConnectionManager()
	connA := newFakeBinaryConnection(t, manager, "usr_distinct_a")
	connB := newFakeBinaryConnection(t, manager, "usr_distinct_b")

	dispatcher := NewPresenceAwareDeliveryDispatcher(manager, nil, "")
	requests := []delivery.ConversationEvent{
		{ConversationID: "single:a", RecipientUserIDs: []string{"usr_distinct_a"}, Event: testMessageEvent("msg_only_a", 1)},
		{ConversationID: "single:b", RecipientUserIDs: []string{"usr_distinct_b"}, Event: testMessageEvent("msg_only_b", 2)},
	}
	if _, err := dispatcher.DeliverEvents(context.Background(), requests); err != nil {
		t.Fatalf("deliver events: %v", err)
	}

	itemsA := connA.outbox.take(10)
	itemsB := connB.outbox.take(10)
	if len(itemsA) != 1 || len(itemsB) != 1 || itemsA[0].rawFrame == nil || itemsB[0].rawFrame == nil {
		t.Fatalf("distinct frames missing: A=%+v B=%+v", itemsA, itemsB)
	}
	if &itemsA[0].rawFrame[0] == &itemsB[0].rawFrame[0] {
		t.Fatal("connections with different event sets shared one frame")
	}

	eventsA := decodeTestFrame(t, itemsA[0].rawFrame)
	eventsB := decodeTestFrame(t, itemsB[0].rawFrame)
	if len(eventsA) != 1 || eventsA[0].GetMessageReceived().GetServerMsgId() != "msg_only_a" {
		t.Fatalf("conn A events = %+v, want msg_only_a", eventsA)
	}
	if len(eventsB) != 1 || eventsB[0].GetMessageReceived().GetServerMsgId() != "msg_only_b" {
		t.Fatalf("conn B events = %+v, want msg_only_b", eventsB)
	}
}

// TestDeliveryFallsBackForOversizeSharedBatch: a batch over the 1 MiB frame cap
// cannot be shared because the writer must split it. It must fall back to
// per-connection event items instead of failing or sending a truncated frame.
func TestDeliveryFallsBackForOversizeSharedBatch(t *testing.T) {
	manager := NewConnectionManager()
	conn := newFakeBinaryConnection(t, manager, "usr_oversize")

	dispatcher := NewPresenceAwareDeliveryDispatcher(manager, nil, "")
	event := delivery.NewMessageEvent(delivery.EventMessageReceived, delivery.Message{
		ServerMsgID:    "msg_oversize",
		ConversationID: "group:oversize",
		Seq:            1,
		ContentType:    "text",
		Content:        strings.Repeat("x", maxBinaryFrameBytes+1),
	})
	results, err := dispatcher.DeliverEvents(context.Background(), []delivery.ConversationEvent{{
		ConversationID:   "group:oversize",
		RecipientUserIDs: []string{"usr_oversize"},
		Event:            event,
	}})
	if err != nil {
		t.Fatalf("deliver oversize event: %v", err)
	}
	if results[0].DeliveredRecipients != 1 {
		t.Fatalf("oversize result = %+v, want delivered", results[0])
	}

	items := conn.outbox.take(10)
	if len(items) != 1 {
		t.Fatalf("oversize take = %d items, want 1", len(items))
	}
	if items[0].rawFrame != nil {
		t.Fatal("oversize batch was shared as one encoded frame; writer cannot split it")
	}
	if len(items[0].events) != 1 || items[0].events[0].GetMessageReceived().GetServerMsgId() != "msg_oversize" {
		t.Fatalf("oversize fallback item = %+v", items[0])
	}
}

// TestOutboundQueuePreservesOrderAroundSharedFrames: an encoded frame is an
// ordering barrier; event items on either side are coalesced only within their
// own segment, never across the frame.
func TestOutboundQueuePreservesOrderAroundSharedFrames(t *testing.T) {
	queue := newOutboundQueue()
	first := &wspb.ServerEvent{Event: &wspb.ServerEvent_MessageReceived{MessageReceived: &wspb.Message{Seq: 1}}}
	last := &wspb.ServerEvent{Event: &wspb.ServerEvent_MessageReceived{MessageReceived: &wspb.Message{Seq: 3}}}
	frame := newEncodedTestFrame(t, "msg_middle", 2)

	if err := queue.enqueue([]*wspb.ServerEvent{first}, false); err != nil {
		t.Fatalf("enqueue first: %v", err)
	}
	if err := queue.enqueueEncodedFrame(frame, 1, false); err != nil {
		t.Fatalf("enqueue shared frame: %v", err)
	}
	if err := queue.enqueue([]*wspb.ServerEvent{last}, false); err != nil {
		t.Fatalf("enqueue last: %v", err)
	}

	items := queue.take(10)
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3 ordered segments", len(items))
	}
	if items[0].rawFrame != nil || items[0].events[0].GetMessageReceived().GetSeq() != 1 {
		t.Fatalf("first item = %+v, want event seq 1", items[0])
	}
	if items[1].rawFrame == nil || &items[1].rawFrame[0] != &frame[0] {
		t.Fatalf("middle item is not the shared frame")
	}
	if items[2].rawFrame != nil || items[2].events[0].GetMessageReceived().GetSeq() != 3 {
		t.Fatalf("last item = %+v, want event seq 3", items[2])
	}
}

// TestOutboundQueueRejectsEncodedFrameWhenFull keeps the queue cap event-based:
// an encoded frame still counts as its carried events.
func TestOutboundQueueRejectsEncodedFrameWhenFull(t *testing.T) {
	queue := newOutboundQueue()
	frame := newEncodedTestFrame(t, "msg_full", 1)
	for i := 0; i < maxOutboundQueue; i++ {
		if err := queue.enqueueEncodedFrame(frame, 1, false); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}
	if err := queue.enqueueEncodedFrame(frame, 1, false); !errors.Is(err, errOutboundOverflow) {
		t.Fatalf("overflow error = %v, want %v", err, errOutboundOverflow)
	}
	if err := queue.enqueueEncodedFrame(frame, maxOutboundQueue+1, false); !errors.Is(err, errOutboundOverflow) {
		t.Fatalf("oversize batch error = %v, want %v", err, errOutboundOverflow)
	}
}

// TestWebSocketMixedJSONAndBinaryFanout keeps the legacy JSON fallback intact
// while the binary connection receives the shared coalesced frame.
func TestWebSocketMixedJSONAndBinaryFanout(t *testing.T) {
	app, server, cleanup := newGatewayWSAppTestServer(t)
	defer cleanup()

	jsonConn := dialGatewayWS(t, server.URL, "usr_mixed_json")
	defer jsonConn.Close()
	binaryConn := dialBinaryGatewayWS(t, server.URL, "usr_mixed_binary")
	defer binaryConn.Close()
	waitFor(t, func() bool {
		return app.Connections().UserCount("usr_mixed_json") == 1 &&
			app.Connections().UserCount("usr_mixed_binary") == 1
	}, "mixed websockets registered")

	requests := []delivery.ConversationEvent{
		{
			ConversationID:   "group:mixed",
			RecipientUserIDs: []string{"usr_mixed_json", "usr_mixed_binary"},
			Event:            testMessageEvent("msg_mixed_1", 1),
		},
		{
			ConversationID:   "group:mixed",
			RecipientUserIDs: []string{"usr_mixed_json", "usr_mixed_binary"},
			Event:            testMessageEvent("msg_mixed_2", 2),
		},
	}
	if _, err := app.PushEvents(context.Background(), requests); err != nil {
		t.Fatalf("push events: %v", err)
	}

	for _, want := range []string{"msg_mixed_1", "msg_mixed_2"} {
		push := readWSPushEvent(t, jsonConn)
		if push.Data.ServerMsgID != want {
			t.Fatalf("JSON push = %+v, want %s", push, want)
		}
	}

	events := readBinaryServerFrame(t, binaryConn)
	if len(events) != len(requests) {
		t.Fatalf("binary frame events = %d, want %d", len(events), len(requests))
	}
	for i, want := range []string{"msg_mixed_1", "msg_mixed_2"} {
		if got := events[i].GetMessageReceived().GetServerMsgId(); got != want {
			t.Fatalf("binary event %d = %q, want %q", i, got, want)
		}
	}
}
