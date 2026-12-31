package logic

import (
	"testing"
	"time"

	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/model"
)

// domainMessageToPB must expose the public id in the field the API/WS actually
// reads, while keeping the internal id in the internal field for server calls.
func TestDomainMessageToPBExposesPublicIDs(t *testing.T) {
	message := &domainmodel.Message{
		ID:               domainmodel.MessageID(121951902360403968),
		PublicID:         "msg_3fRK8SGoVgJBVUvughjMmS",
		ClientMsgID:      "cmid-1",
		SenderID:         "111",
		SenderPublicID:   "hum_AAAAAAAAAAAAAAAAAAAAAA",
		ReceiverID:       "222",
		ReceiverPublicID: "hum_BBBBBBBBBBBBBBBBBBBBBB",
		ChatType:         domainmodel.ChatTypeSingle,
		Content:          domainmodel.StoredContent(domainmodel.ContentTypeText, `{"text":"hi"}`),
		Origin:           domainmodel.MessageOriginHuman,
		ServerReceivedAt: time.Now().UTC(),
	}
	conversationID, err := domainmodel.NewSingleConversationID("111", "222")
	if err != nil {
		t.Fatalf("conversation id: %v", err)
	}
	message.ConversationID = conversationID

	pb := domainMessageToPB(message)
	if pb.GetServerMsgId() != "msg_3fRK8SGoVgJBVUvughjMmS" {
		t.Fatalf("server_msg_id = %q", pb.GetServerMsgId())
	}
	if pb.GetPublicServerMsgId() != pb.GetServerMsgId() {
		t.Fatalf("public_server_msg_id = %q, want %q", pb.GetPublicServerMsgId(), pb.GetServerMsgId())
	}
	if pb.GetSenderId() != "111" {
		t.Fatalf("internal sender_id = %q, want 111", pb.GetSenderId())
	}
	if pb.GetPublicSenderId() != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("public sender = %q", pb.GetPublicSenderId())
	}
	if pb.GetPublicReceiverId() != "hum_BBBBBBBBBBBBBBBBBBBBBB" {
		t.Fatalf("public receiver = %q", pb.GetPublicReceiverId())
	}
}

// The legacy admin projection reads the goctl row; it must at least carry the
// row's public_id even before cross-domain enrichment.
func TestMessageToPBUsesRowPublicID(t *testing.T) {
	pb := messageToPB(&model.Messages{
		MessageId:        121951902360403968,
		PublicId:         "msg_3fRK8SGoVgJBVUvughjMmS",
		ClientMsgId:      "cmid-1",
		SenderAccountId:  "111",
		ConversationId:   "single:111:222",
		Seq:              1,
		ConversationType: 1,
		ContentType:      1,
		Content:          `{"text":"hi"}`,
		PayloadHash:      "h",
		MessageOrigin:    1,
	})
	if pb.GetServerMsgId() != "msg_3fRK8SGoVgJBVUvughjMmS" {
		t.Fatalf("server_msg_id = %q", pb.GetServerMsgId())
	}
}
