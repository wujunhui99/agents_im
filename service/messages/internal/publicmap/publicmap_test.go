package publicmap

import (
	"context"
	"testing"

	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

type fakeDirectory struct {
	accounts map[string]string
	groups   map[string]string
	messages map[string]string
}

func (f fakeDirectory) AccountPublicIDs(context.Context, []string) (map[string]string, error) {
	return f.accounts, nil
}

func (f fakeDirectory) GroupPublicIDs(context.Context, []string) (map[string]string, error) {
	return f.groups, nil
}

func (f fakeDirectory) MessagePublicIDs(context.Context, []string) (map[string]string, error) {
	return f.messages, nil
}

func TestEnrichFillsCrossDomainPublicIDs(t *testing.T) {
	dir := fakeDirectory{
		accounts: map[string]string{
			"111": "hum_AAAAAAAAAAAAAAAAAAAAAA",
			"222": "hum_BBBBBBBBBBBBBBBBBBBBBB",
		},
		groups:   map[string]string{"333": "grp_CCCCCCCCCCCCCCCCCCCCCC"},
		messages: map[string]string{"444": "msg_DDDDDDDDDDDDDDDDDDDDDD"},
	}
	message := &domainmodel.Message{
		ID:         domainmodel.MessageID(555),
		PublicID:   "msg_EEEEEEEEEEEEEEEEEEEEEE",
		SenderID:   "111",
		ReceiverID: "",
		GroupID:    "333",
		Agent:      domainmodel.AgentMetadata{AgentAccountID: "111", TriggerMessageID: "444"},
	}
	New(dir).Enrich(context.Background(), message)
	if message.SenderPublicID != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("sender public = %q", message.SenderPublicID)
	}
	if message.GroupPublicID != "grp_CCCCCCCCCCCCCCCCCCCCCC" {
		t.Fatalf("group public = %q", message.GroupPublicID)
	}
	if message.AgentPublicID != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("agent public = %q", message.AgentPublicID)
	}
	if message.TriggerPublicID != "msg_DDDDDDDDDDDDDDDDDDDDDD" {
		t.Fatalf("trigger public = %q", message.TriggerPublicID)
	}
	conversation, err := domainmodel.NewGroupConversationID("333")
	if err != nil {
		t.Fatalf("conversation id: %v", err)
	}
	message.ConversationID = conversation
	New(dir).Enrich(context.Background(), message)
	if message.ConversationPublicID != "group:grp_CCCCCCCCCCCCCCCCCCCCCC" {
		t.Fatalf("conversation public id = %q", message.ConversationPublicID)
	}
}

func TestEnrichStatesProjectsConversationComponents(t *testing.T) {
	dir := fakeDirectory{accounts: map[string]string{
		"111": "hum_AAAAAAAAAAAAAAAAAAAAAA",
		"222": "hum_BBBBBBBBBBBBBBBBBBBBBB",
	}}
	conversation, err := domainmodel.NewSingleConversationID("111", "222")
	if err != nil {
		t.Fatalf("conversation id: %v", err)
	}
	states := []domainmodel.ConversationState{{ConversationID: conversation}}
	New(dir).EnrichStates(context.Background(), states)
	if states[0].PublicConversationID != "single:hum_AAAAAAAAAAAAAAAAAAAAAA:hum_BBBBBBBBBBBBBBBBBBBBBB" {
		t.Fatalf("public conversation id = %q", states[0].PublicConversationID)
	}
}

func TestEnrichIsNoOpWithoutDirectory(t *testing.T) {
	message := &domainmodel.Message{ID: 1, PublicID: "msg_EEEEEEEEEEEEEEEEEEEEEE", SenderID: "111"}
	New(nil).Enrich(context.Background(), message)
	if message.SenderPublicID != "" {
		t.Fatalf("sender public = %q, want empty", message.SenderPublicID)
	}
}
