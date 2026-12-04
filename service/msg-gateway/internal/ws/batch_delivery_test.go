package ws

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
)

// TestPushEventsDeliversOneBatchToLocalConnections covers the gateway side of the
// batched push (issue #704 P1): one call carries several events, each user's
// connections are resolved once, and every event still reaches every local
// connection of every recipient — in order, with the same JSON payload shape.
func TestPushEventsDeliversOneBatchToLocalConnections(t *testing.T) {
	app, wsServer, cleanup := newGatewayWSAppTestServer(t)
	defer cleanup()

	connA := dialGatewayWS(t, wsServer.URL, "usr_batch_a")
	defer connA.Close()
	connB := dialGatewayWS(t, wsServer.URL, "usr_batch_b")
	defer connB.Close()
	waitFor(t, func() bool {
		return app.Connections().UserCount("usr_batch_a") == 1 && app.Connections().UserCount("usr_batch_b") == 1
	}, "both websockets registered")

	event := func(messageID string, seq int64, content string) delivery.Event {
		return delivery.NewMessageEvent(delivery.EventMessageReceived, delivery.Message{
			ServerMsgID:    messageID,
			ClientMsgID:    "cmid-" + messageID,
			ConversationID: "group:batch",
			Seq:            seq,
			SenderID:       "usr_sender",
			GroupID:        "batch",
			ChatType:       "group",
			ContentType:    "text",
			Content:        `{"text":"` + content + `"}`,
		})
	}

	requests := []delivery.ConversationEvent{
		{
			ConversationID:   "group:batch",
			RecipientUserIDs: []string{"usr_batch_a", "usr_batch_b"},
			Event:            event("msg_batch_1", 1, "one"),
		},
		{
			ConversationID:   "group:batch",
			RecipientUserIDs: []string{"usr_batch_a", "usr_offline"},
			Event:            event("msg_batch_2", 2, "two"),
		},
	}

	results, err := app.PushEvents(context.Background(), requests)
	if err != nil {
		t.Fatalf("push events: %v", err)
	}
	if len(results) != len(requests) {
		t.Fatalf("results = %d, want %d", len(results), len(requests))
	}
	if results[0].DeliveredRecipients != 2 || results[0].DeliveredConnections != 2 {
		t.Fatalf("event 0 delivered = %d recipients / %d connections, want 2/2",
			results[0].DeliveredRecipients, results[0].DeliveredConnections)
	}
	if results[1].DeliveredRecipients != 1 || results[1].OfflineRecipients != 1 {
		t.Fatalf("event 1 delivered=%d offline=%d, want 1/1",
			results[1].DeliveredRecipients, results[1].OfflineRecipients)
	}
	if results[1].Recipients[1].UserID != "usr_offline" || results[1].Recipients[1].Status != delivery.StatusOffline {
		t.Fatalf("event 1 offline recipient = %+v", results[1].Recipients[1])
	}

	// usr_batch_a receives both frames, in batch order, from one write pass.
	for _, want := range []struct {
		messageID string
		seq       int64
	}{{"msg_batch_1", 1}, {"msg_batch_2", 2}} {
		push := readWSPushEvent(t, connA)
		if push.Type != delivery.EventMessageReceived || push.Data.ServerMsgID != want.messageID || push.Data.Seq != want.seq {
			t.Fatalf("conn A push = %+v, want %s/seq %d", push, want.messageID, want.seq)
		}
		if push.Data.Content == "" {
			t.Fatalf("conn A push %s lost its content payload: %+v", want.messageID, push.Data)
		}
	}
	// usr_batch_b is addressed by event 0 only.
	push := readWSPushEvent(t, connB)
	if push.Data.ServerMsgID != "msg_batch_1" {
		t.Fatalf("conn B push = %+v, want msg_batch_1", push)
	}
}

// TestDeliverEventsRejectsMalformedEventIndependently: a malformed event becomes a
// failed recipient on that event only; the healthy event in the same batch is
// still delivered to the connection.
func TestDeliverEventsRejectsMalformedEventIndependently(t *testing.T) {
	app, wsServer, cleanup := newGatewayWSAppTestServer(t)
	defer cleanup()

	conn := dialGatewayWS(t, wsServer.URL, "usr_batch_valid")
	defer conn.Close()
	waitFor(t, func() bool {
		return app.Connections().UserCount("usr_batch_valid") == 1
	}, "websocket registered")

	results, err := app.PushEvents(context.Background(), []delivery.ConversationEvent{
		{ConversationID: "", RecipientUserIDs: []string{"usr_batch_valid"}, Event: delivery.Event{Type: delivery.EventMessageReceived}},
		{
			ConversationID:   "group:batch",
			RecipientUserIDs: []string{"usr_batch_valid"},
			Event: delivery.NewMessageEvent(delivery.EventMessageReceived, delivery.Message{
				ServerMsgID: "msg_after_bad",
				Seq:         7,
				ContentType: "text",
				Content:     `{"text":"ok"}`,
			}),
		},
	})
	if err != nil {
		t.Fatalf("push events: %v", err)
	}
	if results[0].FailedRecipients != 1 || results[0].Recipients[0].Error == "" {
		t.Fatalf("malformed event result = %+v, want one failed recipient with an error", results[0])
	}
	if results[1].DeliveredRecipients != 1 {
		t.Fatalf("healthy event delivered = %d, want 1", results[1].DeliveredRecipients)
	}
	push := readWSPushEvent(t, conn)
	if push.Data.ServerMsgID != "msg_after_bad" {
		t.Fatalf("push = %+v, want msg_after_bad", push)
	}
}
