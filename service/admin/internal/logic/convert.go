package logic

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im_protocol/admin/v1"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// ---- 跨域只读 → pb 转换（内容做敏感词脱敏，时间统一 RFC3339Nano） ----

// adminUserPB 把 user-rpc UserEntity 直接转成 admin.AdminUser（不再经 model.User 过渡态）。
// UserEntity 只有 user_id，admin 的 user_id/account_id 同源；时间是 UnixMilli。
func adminUserPB(u *userpb.UserEntity) *admin.AdminUser {
	if u == nil {
		return &admin.AdminUser{}
	}
	publicUserID := publicOrInternal(u.GetPublicUserId(), u.GetUserId())
	return &admin.AdminUser{
		UserId:              publicUserID,
		AccountId:           publicUserID,
		PublicUserId:        publicUserID,
		Email:               u.GetEmail(),
		DisplayName:         u.GetDisplayName(),
		Name:                u.GetName(),
		Gender:              u.GetGender(),
		BirthDate:           u.GetBirthDate(),
		Region:              u.GetRegion(),
		AccountType:         u.GetAccountType(),
		AvatarMediaId:       publicOrInternal(u.GetPublicAvatarMediaId(), u.GetAvatarMediaId()),
		PublicAvatarMediaId: publicOrInternal(u.GetPublicAvatarMediaId(), u.GetAvatarMediaId()),
		AvatarUrl:           u.GetAvatarUrl(),
		CreatedAt:           formatAdminTimeMillis(u.GetCreatedAt()),
		UpdatedAt:           formatAdminTimeMillis(u.GetUpdatedAt()),
	}
}

// adminMessagePB 把属主 messages 的 pb Message 转成 admin.AdminMessage（内容做敏感词脱敏）。
// SendTime/CreatedAt 已是 UnixMilli（与旧 repository.Message 一致），直接透传。
func adminMessagePB(message *msgpb.Message) *admin.AdminMessage {
	if message == nil {
		return nil
	}
	serverMsgID := publicOrInternal(message.GetPublicServerMsgId(), message.GetServerMsgId())
	senderID := publicOrInternal(message.GetPublicSenderId(), message.GetSenderId())
	receiverID := publicOrInternal(message.GetPublicReceiverId(), message.GetReceiverId())
	groupID := publicOrInternal(message.GetPublicGroupId(), message.GetGroupId())
	agentAccountID := publicOrInternal(message.GetPublicAgentAccountId(), message.GetAgentAccountId())
	triggerID := publicOrInternal(message.GetPublicTriggerServerMsgId(), message.GetTriggerServerMsgId())
	return &admin.AdminMessage{
		ServerMsgId:              serverMsgID,
		PublicServerMsgId:        serverMsgID,
		ClientMsgId:              message.GetClientMsgId(),
		ConversationId:           message.GetConversationId(),
		Seq:                      message.GetSeq(),
		SenderId:                 senderID,
		PublicSenderId:           senderID,
		ReceiverId:               receiverID,
		PublicReceiverId:         receiverID,
		GroupId:                  groupID,
		PublicGroupId:            groupID,
		ChatType:                 message.GetChatType(),
		ContentType:              message.GetContentType(),
		Content:                  sanitizeAdminText(message.GetContent()),
		MessageOrigin:            message.GetMessageOrigin(),
		AgentAccountId:           agentAccountID,
		PublicAgentAccountId:     agentAccountID,
		TriggerServerMsgId:       triggerID,
		PublicTriggerServerMsgId: triggerID,
		AgentRunId:               message.GetAgentRunId(),
		AllowRecursiveTrigger:    message.GetAllowRecursiveTrigger(),
		SendTime:                 message.GetSendTime(),
		CreatedAt:                message.GetCreatedAt(),
	}
}

func adminMessagesPB(messages []*msgpb.Message) []*admin.AdminMessage {
	out := make([]*admin.AdminMessage, 0, len(messages))
	for _, message := range messages {
		out = append(out, adminMessagePB(message))
	}
	return out
}

func adminConversationsPB(states []*msgpb.ConversationSeqState) []*admin.AdminConversation {
	out := make([]*admin.AdminConversation, 0, len(states))
	for _, state := range states {
		conversation := &admin.AdminConversation{
			ConversationId: state.GetConversationId(),
			MaxSeq:         state.GetMaxSeq(),
			HasReadSeq:     state.GetHasReadSeq(),
			UnreadCount:    state.GetUnreadCount(),
			MaxSeqTime:     state.GetMaxSeqTime(),
		}
		if state.GetLastMessage() != nil {
			conversation.LastMessage = adminMessagePB(state.GetLastMessage())
		}
		out = append(out, conversation)
	}
	return out
}

func adminFeedbackPB(feedback model.Feedback) (*admin.AdminFeedback, error) {
	var clientMeta *structpb.Struct
	if len(feedback.ClientMeta) > 0 {
		st, err := structpb.NewStruct(feedback.ClientMeta)
		if err != nil {
			return nil, apperror.Internal("encode feedback client_meta: " + err.Error())
		}
		clientMeta = st
	}
	return &admin.AdminFeedback{
		FeedbackId: feedback.FeedbackID,
		UserId:     feedback.UserID,
		Category:   string(feedback.Category),
		Status:     string(feedback.Status),
		Title:      feedback.Title,
		Content:    feedback.Content,
		Contact:    feedback.Contact,
		PageUrl:    feedback.PageURL,
		UserAgent:  feedback.UserAgent,
		ClientMeta: clientMeta,
		AdminNote:  feedback.AdminNote,
		CreatedAt:  formatAdminTime(feedback.CreatedAt),
		UpdatedAt:  formatAdminTime(feedback.UpdatedAt),
	}, nil
}

// ---- 校验与小工具 ----

func validateRequiredAdminID(value, field string, maxLen int) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", apperror.InvalidArgument(field + " is required")
	}
	if len([]rune(value)) > maxLen {
		return "", apperror.InvalidArgument(fmt.Sprintf("%s must be %d characters or fewer", field, maxLen))
	}
	if strings.Contains(value, "\x00") {
		return "", apperror.InvalidArgument(field + " cannot contain NUL")
	}
	return value, nil
}

func normalizeAdminLimit(value, fallback, max int) int {
	if value <= 0 {
		value = fallback
	}
	if value > max {
		value = max
	}
	return value
}

func formatAdminTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}

// formatAdminTimeMillis 把 user-rpc 的 UnixMilli 时间戳渲染成 admin pb 的 RFC3339Nano(UTC) 串；
// 0 → 空串（与 formatAdminTime 零值行为一致）。
func formatAdminTimeMillis(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano)
}

// redactedValue is the placeholder substituted for detected secrets.
const redactedValue = "[REDACTED]"

var adminSensitiveInlinePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bbearer\s+[a-z0-9._~+/=-]+`),
	regexp.MustCompile(`(?i)\b(?:api[_-]?key|api[_-]?token|access[_-]?token|refresh[_-]?token|token|secret|bearer|dsn|database[_-]?url|` + "pass" + `word)\s*[:=]\s*[^\s,;]+`),
}

func sanitizeAdminText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	for _, pattern := range adminSensitiveInlinePatterns {
		value = pattern.ReplaceAllString(value, redactedValue)
	}
	return value
}

// publicOrInternal prefers the external public id and falls back to the legacy
// internal id for rows that predate migration 031.
func publicOrInternal(public, internal string) string {
	if value := strings.TrimSpace(public); value != "" {
		return value
	}
	return strings.TrimSpace(internal)
}
