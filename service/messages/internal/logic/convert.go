package logic

import (
	"strconv"
	"strings"

	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"
)

// messageToPB 把存库行（goctl Messages）映射成对外 proto Message。
//
// 这条 legacy 转换仍被 admin / get_message_ref 两个只读投影使用（它们直接读 model，
// 没有 SQL/事务）；新读写路径统一走 domainMessageToPB。
func messageToPB(m *model.Messages) *msg.Message {
	if m == nil {
		return nil
	}
	return &msg.Message{
		ServerMsgId:           publicOrInternal(m.PublicId, strconv.FormatInt(m.MessageId, 10)),
		PublicServerMsgId:     publicOrInternal(m.PublicId, strconv.FormatInt(m.MessageId, 10)),
		ClientMsgId:           m.ClientMsgId,
		ConversationId:        m.ConversationId,
		Seq:                   m.Seq,
		SenderId:              m.SenderAccountId,
		ReceiverId:            m.ReceiverAccountId,
		GroupId:               m.GroupId,
		ChatType:              model.ConversationTypeString(m.ConversationType),
		ContentType:           model.ContentTypeString(m.ContentType),
		Content:               model.DecodeMessageContent(m.ContentType, m.Content),
		MessageOrigin:         model.MessageOriginString(m.MessageOrigin),
		AgentAccountId:        m.AgentAccountId,
		TriggerServerMsgId:    m.TriggerMessageId,
		AgentRunId:            m.AgentRunId,
		AllowRecursiveTrigger: m.AllowRecursiveTrigger,
		SendTime:              model.MessageSendTime(m),
		CreatedAt:             m.ServerReceivedAt.UTC().UnixMilli(),
	}
}

func publicOrInternal(public, internal string) string {
	if value := strings.TrimSpace(public); value != "" {
		return value
	}
	return strings.TrimSpace(internal)
}

// seqStateToPB 是 admin 最近会话投影的 legacy 转换。
func seqStateToPB(s model.ConversationSeqState) *msg.ConversationSeqState {
	out := &msg.ConversationSeqState{
		ConversationId: s.ConversationID,
		MaxSeq:         s.MaxSeq,
		HasReadSeq:     s.HasReadSeq,
		UnreadCount:    s.UnreadCount,
		MaxSeqTime:     s.MaxSeqTime,
	}
	if s.LastMessage != nil {
		out.LastMessage = messageToPB(s.LastMessage)
	}
	return out
}

// domainMessageToPB 把领域消息映射成对外 proto Message：枚举→string、content 解码、
// send_time coalesce 语义与旧实现一致。
func domainMessageToPB(m *domainmodel.Message) *msg.Message {
	if m == nil {
		return nil
	}
	return &msg.Message{
		ServerMsgId:              publicOrInternal(m.PublicID, m.ID.String()),
		PublicServerMsgId:        publicOrInternal(m.PublicID, m.ID.String()),
		ClientMsgId:              m.ClientMsgID,
		ConversationId:           publicOrInternal(m.ConversationPublicID, m.ConversationID.String()),
		Seq:                      m.Seq.Int64(),
		SenderId:                 m.SenderID,
		PublicSenderId:           publicOrInternal(m.SenderPublicID, m.SenderID),
		ReceiverId:               m.ReceiverID,
		PublicReceiverId:         publicOrInternal(m.ReceiverPublicID, m.ReceiverID),
		GroupId:                  m.GroupID,
		PublicGroupId:            publicOrInternal(m.GroupPublicID, m.GroupID),
		ChatType:                 m.ChatType.String(),
		ContentType:              m.Content.Type().String(),
		Content:                  m.Content.ClientValue(),
		MessageOrigin:            m.Origin.String(),
		AgentAccountId:           m.Agent.AgentAccountID,
		PublicAgentAccountId:     publicOrInternal(m.AgentPublicID, m.Agent.AgentAccountID),
		TriggerServerMsgId:       m.Agent.TriggerMessageID,
		PublicTriggerServerMsgId: publicOrInternal(m.TriggerPublicID, m.Agent.TriggerMessageID),
		AgentRunId:               m.Agent.AgentRunID,
		AllowRecursiveTrigger:    m.Agent.AllowRecursiveTrigger,
		SendTime:                 m.SendTimeMillis(),
		CreatedAt:                m.ServerReceivedAt.UTC().UnixMilli(),
	}
}

// domainStateToPB 把领域会话 seq 视图映射成对外 proto。
func domainStateToPB(s domainmodel.ConversationState) *msg.ConversationSeqState {
	out := &msg.ConversationSeqState{
		ConversationId: publicOrInternal(s.PublicConversationID, s.ConversationID.String()),
		MaxSeq:         s.MaxSeq.Int64(),
		HasReadSeq:     s.HasReadSeq.Int64(),
		UnreadCount:    s.UnreadCount,
		MaxSeqTime:     s.MaxSeqTime,
	}
	if s.LastMessage != nil {
		out.LastMessage = domainMessageToPB(s.LastMessage)
	}
	return out
}
