package ws

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wujunhui99/agents_im/pkg/gateway"
	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	gwconfig "github.com/wujunhui99/agents_im/service/msg-gateway/internal/config"
	wspb "github.com/wujunhui99/agents_im_protocol/ws/v1"
	"google.golang.org/protobuf/proto"
)

// dialBinaryGatewayWS opens a WebSocket that offers the binary subprotocol and
// asserts the server selected it.
func dialBinaryGatewayWS(t *testing.T, serverURL string, userID string) *websocket.Conn {
	t.Helper()

	dialer := *websocket.DefaultDialer
	dialer.Subprotocols = []string{SubprotocolBinary}
	conn, _, err := dialer.Dial(testWSURL(serverURL, ""), authHeader(t, userID))
	if err != nil {
		t.Fatalf("dial binary websocket gateway: %v", err)
	}
	if got := conn.Subprotocol(); got != SubprotocolBinary {
		_ = conn.Close()
		t.Fatalf("negotiated subprotocol = %q, want %q", got, SubprotocolBinary)
	}
	return conn
}

func writeBinaryClientFrame(t *testing.T, conn *websocket.Conn, frame *wspb.ClientFrame) {
	t.Helper()

	payload, err := proto.Marshal(frame)
	if err != nil {
		t.Fatalf("marshal client frame: %v", err)
	}
	raw := make([]byte, binaryFrameHeaderSize+len(payload))
	binary.BigEndian.PutUint32(raw[:binaryFrameHeaderSize], uint32(len(payload)))
	copy(raw[binaryFrameHeaderSize:], payload)
	if err := conn.WriteMessage(websocket.BinaryMessage, raw); err != nil {
		t.Fatalf("write binary client frame: %v", err)
	}
}

func readBinaryServerFrame(t *testing.T, conn *websocket.Conn) []*wspb.ServerEvent {
	t.Helper()

	setReadDeadline(t, conn)
	messageType, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read binary server frame: %v", err)
	}
	if messageType != websocket.BinaryMessage {
		t.Fatalf("server frame type = %d, want binary", messageType)
	}
	if len(raw) < binaryFrameHeaderSize {
		t.Fatalf("server frame too short: %d bytes", len(raw))
	}
	size := int(binary.BigEndian.Uint32(raw[:binaryFrameHeaderSize]))
	if size != len(raw)-binaryFrameHeaderSize {
		t.Fatalf("server frame length prefix = %d, payload = %d", size, len(raw)-binaryFrameHeaderSize)
	}
	frame := &wspb.ServerFrame{}
	if err := proto.Unmarshal(raw[binaryFrameHeaderSize:], frame); err != nil {
		t.Fatalf("unmarshal server frame: %v", err)
	}
	return frame.Events
}

func TestWebSocketBinaryHeartbeatRoundTrip(t *testing.T) {
	server, cleanup := newGatewayWSTestServer(t)
	defer cleanup()

	conn := dialBinaryGatewayWS(t, server.URL, "usr_ws_binary_heartbeat")
	defer conn.Close()

	writeBinaryClientFrame(t, conn, &wspb.ClientFrame{
		RequestId: "req-binary-hb",
		TraceId:   "trace-binary-hb",
		Command:   &wspb.ClientFrame_Heartbeat{Heartbeat: &wspb.Heartbeat{}},
	})

	events := readBinaryServerFrame(t, conn)
	if len(events) != 1 {
		t.Fatalf("heartbeat frame events = %d, want 1", len(events))
	}
	ack := events[0].GetHeartbeatAck()
	if ack == nil {
		t.Fatalf("event = %T, want heartbeat_ack", events[0].GetEvent())
	}
	if ack.GetRequestId() != "req-binary-hb" || ack.GetTraceId() != "trace-binary-hb" {
		t.Fatalf("heartbeat ack ids = %q/%q", ack.GetRequestId(), ack.GetTraceId())
	}
	if ack.GetConnectionId() == "" || ack.GetUserId() != "usr_ws_binary_heartbeat" || ack.GetServerTime() == 0 {
		t.Fatalf("heartbeat ack payload = %+v", ack)
	}
}

func TestWebSocketBinarySendMessageReturnsTypedAck(t *testing.T) {
	server, cleanup := newGatewayWSTestServer(t)
	defer cleanup()

	conn := dialBinaryGatewayWS(t, server.URL, "usr_ws_binary_send")
	defer conn.Close()

	writeBinaryClientFrame(t, conn, &wspb.ClientFrame{
		RequestId: "req-binary-send",
		Command: &wspb.ClientFrame_SendMessage{SendMessage: &wspb.SendMessageCommand{
			ChatType:    "single",
			ReceiverId:  "2002",
			ClientMsgId: "cmid-binary-1",
			ContentType: "text",
			Content:     "hello over protobuf",
		}},
	})

	events := readBinaryServerFrame(t, conn)
	if len(events) != 1 {
		t.Fatalf("send frame events = %d, want 1", len(events))
	}
	ack := events[0].GetCommandAck()
	if ack == nil {
		t.Fatalf("event = %T, want command_ack", events[0].GetEvent())
	}
	if ack.GetRequestId() != "req-binary-send" || ack.GetCommand() != gateway.CommandSendMessage || ack.GetStatus() != gateway.AckStatusOK {
		t.Fatalf("send ack = %+v", ack)
	}
	result := ack.GetSendMessage()
	if result == nil || result.GetMessage() == nil {
		t.Fatalf("send ack result = %+v", result)
	}
	if result.GetMessage().GetServerMsgId() == "" || result.GetMessage().GetClientMsgId() != "cmid-binary-1" {
		t.Fatalf("send ack message = %+v", result.GetMessage())
	}
}

func TestWebSocketBinaryMergesEventsIntoOneFrame(t *testing.T) {
	app, server, cleanup := newGatewayWSAppTestServer(t)
	defer cleanup()

	conn := dialBinaryGatewayWS(t, server.URL, "usr_ws_binary_coalesce")
	defer conn.Close()
	waitFor(t, func() bool {
		return app.Connections().UserCount("usr_ws_binary_coalesce") == 1
	}, "binary websocket registered")

	messageEvent := func(messageID string, seq int64) delivery.Event {
		return delivery.NewMessageEvent(delivery.EventMessageReceived, delivery.Message{
			ServerMsgID:    messageID,
			ClientMsgID:    "cmid-" + messageID,
			ConversationID: "group:binary",
			Seq:            seq,
			SenderID:       "usr_sender",
			GroupID:        "binary",
			ChatType:       "group",
			ContentType:    "text",
			Content:        `{"text":"` + messageID + `"}`,
		})
	}

	requests := make([]delivery.ConversationEvent, 0, 5)
	for i := 1; i <= 5; i++ {
		requests = append(requests, delivery.ConversationEvent{
			ConversationID:   "group:binary",
			RecipientUserIDs: []string{"usr_ws_binary_coalesce"},
			Event:            messageEvent("msg_binary_"+string(rune('0'+i)), int64(i)),
		})
	}
	if _, err := app.PushEvents(context.Background(), requests); err != nil {
		t.Fatalf("push binary events: %v", err)
	}

	events := readBinaryServerFrame(t, conn)
	if len(events) != len(requests) {
		t.Fatalf("coalesced frame carried %d events, want %d", len(events), len(requests))
	}
	for i, event := range events {
		message := event.GetMessageReceived()
		if message == nil {
			t.Fatalf("event %d = %T, want message_received", i, event.GetEvent())
		}
		if message.GetSeq() != int64(i+1) {
			t.Fatalf("event %d seq = %d, want %d (order must be preserved)", i, message.GetSeq(), i+1)
		}
	}
}

func TestWebSocketBinaryInvalidFrameReturnsProtocolError(t *testing.T) {
	server, cleanup := newGatewayWSTestServer(t)
	defer cleanup()

	conn := dialBinaryGatewayWS(t, server.URL, "usr_ws_binary_bad_frame")
	defer conn.Close()

	// Length prefix claims 9 bytes but only 1 byte of payload follows.
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0, 0, 0, 9, 0x08}); err != nil {
		t.Fatalf("write malformed binary frame: %v", err)
	}

	events := readBinaryServerFrame(t, conn)
	if len(events) != 1 {
		t.Fatalf("protocol error frame events = %d, want 1", len(events))
	}
	protocolErr := events[0].GetError()
	if protocolErr == nil {
		t.Fatalf("event = %T, want error", events[0].GetEvent())
	}
	if protocolErr.GetCode() != "VALIDATION_ERROR" || protocolErr.GetMessage() == "" {
		t.Fatalf("protocol error = %+v", protocolErr)
	}
}

func TestOutboundQueueCoalescesAndPrioritizes(t *testing.T) {
	queue := newOutboundQueue()
	normal := func(id int64) *wspb.ServerEvent {
		return &wspb.ServerEvent{Event: &wspb.ServerEvent_MessageReceived{MessageReceived: &wspb.Message{Seq: id}}}
	}
	heartbeat := &wspb.ServerEvent{Event: &wspb.ServerEvent_HeartbeatAck{HeartbeatAck: &wspb.HeartbeatAck{RequestId: "hb"}}}

	if err := queue.enqueue([]*wspb.ServerEvent{normal(1), normal(2)}, false); err != nil {
		t.Fatalf("enqueue normal: %v", err)
	}
	if err := queue.enqueue([]*wspb.ServerEvent{heartbeat}, true); err != nil {
		t.Fatalf("enqueue priority: %v", err)
	}

	items := queue.take(10)
	batch := outboundItemEvents(t, items)
	if len(batch) != 3 {
		t.Fatalf("batch size = %d, want 3", len(batch))
	}
	if batch[0].GetHeartbeatAck() == nil || batch[0].GetHeartbeatAck().GetRequestId() != "hb" {
		t.Fatalf("first event = %T, want heartbeat ack", batch[0].GetEvent())
	}
	if batch[1].GetMessageReceived().GetSeq() != 1 || batch[2].GetMessageReceived().GetSeq() != 2 {
		t.Fatalf("normal order = %d,%d, want 1,2",
			batch[1].GetMessageReceived().GetSeq(), batch[2].GetMessageReceived().GetSeq())
	}
	if queue.pendingCount() != 0 {
		t.Fatalf("pending = %d, want 0", queue.pendingCount())
	}

	for i := int64(3); i <= 6; i++ {
		if err := queue.enqueue([]*wspb.ServerEvent{normal(i)}, false); err != nil {
			t.Fatalf("enqueue normal %d: %v", i, err)
		}
	}
	first := outboundItemEvents(t, queue.take(2))
	if len(first) != 2 || queue.pendingCount() != 2 {
		t.Fatalf("split take = %d pending %d, want 2/2", len(first), queue.pendingCount())
	}
	queue.close()
	if err := queue.enqueue([]*wspb.ServerEvent{normal(7)}, false); err == nil {
		t.Fatal("enqueue after close should fail")
	}
}

// outboundItemEvents flattens the event-only items of one take() result in queue
// order. Raw-frame items are unexpected in these event-queue tests.
func outboundItemEvents(t *testing.T, items []outboundItem) []*wspb.ServerEvent {
	t.Helper()
	var events []*wspb.ServerEvent
	for _, item := range items {
		if item.rawFrame != nil {
			t.Fatalf("unexpected raw frame in event queue test")
		}
		events = append(events, item.events...)
	}
	return events
}

func TestWebSocketBinarySubprotocolIsOptionalForJSONClients(t *testing.T) {
	server, cleanup := newGatewayWSTestServer(t)
	defer cleanup()

	conn := dialGatewayWS(t, server.URL, "usr_ws_json_fallback")
	defer conn.Close()
	if conn.Subprotocol() != "" {
		t.Fatalf("JSON connection negotiated subprotocol %q", conn.Subprotocol())
	}

	// Legacy JSON command still gets a JSON response on the same connection.
	writeCommand(t, conn, map[string]interface{}{
		"request_id": "req-json-fallback",
		"type":       CommandHeartbeat,
		"payload":    map[string]interface{}{},
	})
	resp := readWSResponse(t, conn)
	if resp.RequestID != "req-json-fallback" || resp.Type != CommandHeartbeat || resp.Status != gateway.AckStatusOK {
		t.Fatalf("JSON fallback response = %+v", resp)
	}
}

func testWSConfigWithCoalesceWindow(windowMS int64) gwconfig.GatewayWSConfig {
	cfg := gwconfig.DefaultGatewayWSConfig()
	cfg.CoalesceWindowMS = windowMS
	return cfg
}

func TestDecodeClientFrameRejectsMismatchedLength(t *testing.T) {
	if _, err := decodeClientFrame([]byte{0, 0, 0, 4, 0x08}); err == nil {
		t.Fatal("decodeClientFrame accepted a mismatched length prefix")
	}
	if _, err := decodeClientFrame([]byte{0, 0, 0, 0}); err == nil {
		t.Fatal("decodeClientFrame accepted an empty payload")
	}
	if _, err := decodeClientFrame([]byte{0, 0}); err == nil {
		t.Fatal("decodeClientFrame accepted a truncated header")
	}
}

// Guard against a regression where a binary connection silently waits the full
// coalescing window for a single event: writer must flush immediately when idle.
func TestWebSocketBinarySingleEventIsNotDelayed(t *testing.T) {
	app, server, cleanup := newGatewayWSAppTestServer(t, WithGatewayWSConfig(testWSConfigWithCoalesceWindow(900)))
	defer cleanup()

	conn := dialBinaryGatewayWS(t, server.URL, "usr_ws_binary_single")
	defer conn.Close()
	waitFor(t, func() bool {
		return app.Connections().UserCount("usr_ws_binary_single") == 1
	}, "binary websocket registered")

	started := time.Now()
	if _, err := app.PushEvents(context.Background(), []delivery.ConversationEvent{{
		ConversationID:   "group:single",
		RecipientUserIDs: []string{"usr_ws_binary_single"},
		Event: delivery.NewMessageEvent(delivery.EventMessageReceived, delivery.Message{
			ServerMsgID:    "msg_binary_single",
			ConversationID: "group:single",
			Seq:            1,
			SenderID:       "usr_sender",
			ChatType:       "group",
			ContentType:    "text",
		}),
	}}); err != nil {
		t.Fatalf("push single event: %v", err)
	}
	events := readBinaryServerFrame(t, conn)
	if len(events) != 1 || events[0].GetMessageReceived().GetServerMsgId() != "msg_binary_single" {
		t.Fatalf("single event frame = %+v", events)
	}
	if elapsed := time.Since(started); elapsed >= 900*time.Millisecond {
		t.Fatalf("single event took %v, should not wait the coalescing window", elapsed)
	}
}
