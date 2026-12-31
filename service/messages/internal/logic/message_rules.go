package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

// mediaValidator 是 image/file 消息的跨域媒体校验入口（keystone 例外，由 svcCtx.Media 注入）。
type mediaValidator interface {
	ValidateMessageMedia(ctx context.Context, ownerUserID, contentType, content string) error
}

// 消息域输入校验 / 规范化：gRPC 适配器只负责把 proto 值交给领域值对象，规则与错误
// 文案都由 domain/model 拥有。注意 application 层会用同一批构造器再校验一次，所以
// 这里不要复制规则（复制会漂移）。
//
// normalizedSend 是 SendMessage 校验/解析后的内部输入。
type normalizedSend struct {
	SenderID              string
	ReceiverID            string
	GroupID               string
	ChatType              string
	ClientMsgID           string
	ContentType           string
	Content               string
	MessageOrigin         string
	AgentAccountID        string
	TriggerServerMsgID    string
	AgentRunID            string
	AllowRecursiveTrigger bool
	ParticipantUserIDs    []string
	ConversationID        string
}

func normalizeMessageRequiredID(value, field string) (string, error) {
	return domainmodel.NormalizeRequiredID(value, field)
}

func normalizeMessageConversationComponentID(value, field string) (string, error) {
	return domainmodel.NormalizeConversationComponent(value, field)
}

func normalizeConversationID(value string) (string, error) {
	conversationID, err := domainmodel.ParseConversationID(value)
	if err != nil {
		return "", err
	}
	return conversationID.String(), nil
}

// normalizeMessageContent 校验/规范化 content：结构规则在领域值对象里，image/file
// 额外要求属主域（media-rpc）确认附件归属。
func normalizeMessageContent(ctx context.Context, media mediaValidator, senderID, rawContentType, rawContent string) (string, string, error) {
	content, err := domainmodel.NewContent(rawContentType, rawContent)
	if err != nil {
		return "", "", err
	}
	if content.Type().RequiresMediaValidation() {
		if media == nil {
			return "", "", apperror.Internal("media validator is not configured")
		}
		if err := media.ValidateMessageMedia(ctx, senderID, content.Type().String(), content.Raw()); err != nil {
			return "", "", err
		}
	}
	return content.Type().String(), content.Raw(), nil
}

// normalizePullRange 是 admin 只读投影仍在用的兼容 shim：范围规则已由领域值对象
// NormalizePullRange 拥有，这里只把结果拆回旧签名的四个返回值。
func normalizePullRange(fromSeq, toSeq int64, limit int, order string) (int64, int64, int, string, error) {
	pullRange, err := domainmodel.NormalizePullRange(fromSeq, toSeq, limit, order)
	if err != nil {
		return 0, 0, 0, "", err
	}
	return pullRange.FromSeq.Int64(), pullRange.ToSeq.Int64(), pullRange.Limit, pullRange.Order.String(), nil
}

// applyMessageOriginMetadata 校验/规范化 message_origin + agent 元数据（领域规则）。
func applyMessageOriginMetadata(input *normalizedSend, origin, agentAccountID, triggerServerMsgID, agentRunID string, allowRecursiveTrigger bool) error {
	parsedOrigin, err := domainmodel.ParseMessageOrigin(origin)
	if err != nil {
		return err
	}
	metadata, err := domainmodel.NewAgentMetadata(parsedOrigin, input.SenderID, domainmodel.AgentMetadata{
		AgentAccountID:        agentAccountID,
		TriggerMessageID:      triggerServerMsgID,
		AgentRunID:            agentRunID,
		AllowRecursiveTrigger: allowRecursiveTrigger,
	})
	if err != nil {
		return err
	}
	input.MessageOrigin = parsedOrigin.String()
	input.AgentAccountID = metadata.AgentAccountID
	input.TriggerServerMsgID = metadata.TriggerMessageID
	input.AgentRunID = metadata.AgentRunID
	input.AllowRecursiveTrigger = metadata.AllowRecursiveTrigger
	return nil
}
