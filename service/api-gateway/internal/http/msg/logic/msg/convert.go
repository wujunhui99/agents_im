package msg

import (
	"strings"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/types"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
)

func publicOrInternal(public, internal string) string {
	if value := strings.TrimSpace(public); value != "" {
		return value
	}
	return strings.TrimSpace(internal)
}

// splitCommaQuery 把逗号分隔的 query 参数拆成去空去重前的 id 列表（移植自旧 message-api handler）。
func splitCommaQuery(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func pbToMessage(m *msgpb.Message) types.Message {
	if m == nil {
		return types.Message{}
	}
	return types.Message{
		ServerMsgID:           publicOrInternal(m.GetPublicServerMsgId(), m.GetServerMsgId()),
		ClientMsgID:           m.GetClientMsgId(),
		ConversationID:        m.GetConversationId(),
		Seq:                   m.GetSeq(),
		SenderID:              publicOrInternal(m.GetPublicSenderId(), m.GetSenderId()),
		ReceiverID:            publicOrInternal(m.GetPublicReceiverId(), m.GetReceiverId()),
		GroupID:               publicOrInternal(m.GetPublicGroupId(), m.GetGroupId()),
		ChatType:              m.GetChatType(),
		ContentType:           m.GetContentType(),
		Content:               m.GetContent(),
		MessageOrigin:         m.GetMessageOrigin(),
		AgentAccountID:        publicOrInternal(m.GetPublicAgentAccountId(), m.GetAgentAccountId()),
		TriggerServerMsgID:    publicOrInternal(m.GetPublicTriggerServerMsgId(), m.GetTriggerServerMsgId()),
		AgentRunID:            m.GetAgentRunId(),
		AllowRecursiveTrigger: m.GetAllowRecursiveTrigger(),
		MediaURL:              m.GetMediaUrl(),
		MediaURLExpiresAt:     m.GetMediaUrlExpiresAt(),
		SendTime:              m.GetSendTime(),
		CreatedAt:             m.GetCreatedAt(),
	}
}

func pbToSeqState(s *msgpb.ConversationSeqState) types.ConversationSeqState {
	state := types.ConversationSeqState{
		ConversationID: s.GetConversationId(),
		MaxSeq:         s.GetMaxSeq(),
		HasReadSeq:     s.GetHasReadSeq(),
		UnreadCount:    s.GetUnreadCount(),
		MaxSeqTime:     s.GetMaxSeqTime(),
	}
	if s.GetLastMessage() != nil {
		last := pbToMessage(s.GetLastMessage())
		state.LastMessage = &last
	}
	return state
}
