package logic

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/messages/internal/application/command"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/groupsrpc"
	grpcapi "github.com/wujunhui99/agents_im/service/messages/internal/interfaces/grpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type SendMessageLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewSendMessageLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SendMessageLogic {
	return &SendMessageLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// SendMessage 是 proto → application 命令的薄适配器。
//
// 写路径的两阶段语义（issue #704 P1）保持不变，只是责任分层了：
//   - 本层：proto 值规范化、单聊好友 / 群成员 / 附件归属的跨上下文预检
//     （ACL 预检仍走已有的 fail-open 缓存客户端）；
//   - application/command：准入背压、雪花 id、幂等持久化、派生状态投影、下行推送；
//   - infrastructure：batcher / pipeline / stateapply 适配器。
//
// 默认（同步）路径的关键路径只做两件事：会话行锁内分配 seq、写 messages；提交后
// ACK 带真实 seq，派生状态与下行投递交给管道异步执行。打开
// MESSAGES_ASYNC_WRITE=redis-stream 后，application 层改为 XADD 后立即返回
// seq=0 的 ACK（server_msg_id 由 producer 生成），落库/推送由 stream consumer
// 完成；本适配层不感知模式，proto 契约不变。

func (l *SendMessageLogic) SendMessage(in *msg.SendMessageRequest) (*msg.SendMessageResponse, error) {
	normalized, err := l.normalize(in)
	if err != nil {
		return nil, grpcapi.MapError(err)
	}
	result, err := l.svcCtx.App().SendMessage.Handle(l.ctx, command.SendMessage{
		SenderID:              normalized.SenderID,
		ReceiverID:            normalized.ReceiverID,
		GroupID:               normalized.GroupID,
		ChatType:              normalized.ChatType,
		ClientMsgID:           normalized.ClientMsgID,
		ContentType:           normalized.ContentType,
		Content:               normalized.Content,
		MessageOrigin:         normalized.MessageOrigin,
		AgentAccountID:        normalized.AgentAccountID,
		TriggerServerMsgID:    normalized.TriggerServerMsgID,
		AgentRunID:            normalized.AgentRunID,
		AllowRecursiveTrigger: normalized.AllowRecursiveTrigger,
		ParticipantUserIDs:    normalized.ParticipantUserIDs,
	})
	if err != nil {
		return nil, grpcapi.MapError(err)
	}
	if l.svcCtx.PublicMap != nil && result.Message != nil {
		// afterCommit already enriched it for delivery; repeat here so the ACK is
		// correct even when no delivery publisher is wired (tests/preview).
		l.svcCtx.PublicMap.Enrich(l.ctx, result.Message)
	}
	return &msg.SendMessageResponse{
		Message:      domainMessageToPB(result.Message),
		Deduplicated: result.Deduplicated,
	}, nil
}

func (l *SendMessageLogic) normalize(in *msg.SendMessageRequest) (normalizedSend, error) {
	senderRef, err := normalizeMessageConversationComponentID(in.GetSenderId(), "sender_id")
	if err != nil {
		return normalizedSend{}, err
	}
	senderID, err := resolveAccountRef(l.ctx, l.svcCtx, senderRef, "sender_id")
	if err != nil {
		return normalizedSend{}, err
	}
	chatType := strings.ToLower(strings.TrimSpace(in.GetChatType()))
	clientMsgID, err := normalizeMessageRequiredID(in.GetClientMsgId(), "client_msg_id")
	if err != nil {
		return normalizedSend{}, err
	}
	contentType, content, err := normalizeMessageContent(l.ctx, l.svcCtx.Media, senderID, in.GetContentType(), in.GetContent())
	if err != nil {
		return normalizedSend{}, err
	}

	ns := normalizedSend{
		SenderID:    senderID,
		ChatType:    chatType,
		ClientMsgID: clientMsgID,
		ContentType: contentType,
		Content:     content,
	}
	agentAccountID := strings.TrimSpace(in.GetAgentAccountId())
	if agentAccountID != "" {
		agentAccountID, err = resolveAccountRef(l.ctx, l.svcCtx, agentAccountID, "agent_account_id")
		if err != nil {
			return normalizedSend{}, err
		}
	}
	triggerServerMsgID := strings.TrimSpace(in.GetTriggerServerMsgId())
	if triggerServerMsgID != "" {
		triggerServerMsgID, err = resolveMessageRef(l.ctx, l.svcCtx, triggerServerMsgID)
		if err != nil {
			return normalizedSend{}, err
		}
	}
	if err := applyMessageOriginMetadata(&ns, in.GetMessageOrigin(), agentAccountID, triggerServerMsgID, in.GetAgentRunId(), in.GetAllowRecursiveTrigger()); err != nil {
		return normalizedSend{}, err
	}

	switch chatType {
	case string(domainmodel.ChatTypeSingle):
		receiverRef, err := normalizeMessageConversationComponentID(in.GetReceiverId(), "receiver_id")
		if err != nil {
			return normalizedSend{}, err
		}
		receiverID, err := resolveAccountRef(l.ctx, l.svcCtx, receiverRef, "receiver_id")
		if err != nil {
			return normalizedSend{}, err
		}
		if senderID == receiverID {
			return normalizedSend{}, apperror.InvalidArgument("sender_id and receiver_id must be different")
		}
		if strings.TrimSpace(in.GetGroupId()) != "" {
			return normalizedSend{}, apperror.InvalidArgument("group_id must be empty for single chat")
		}
		// 单聊必须先确认好友关系（issue #704 P0-3）：校验发生在持久化之前，
		// 因此非好友请求不会写库，也不会消耗 seq。
		if err := l.requireFriendship(senderID, receiverID); err != nil {
			return normalizedSend{}, err
		}
		ns.ReceiverID = receiverID
		ns.ParticipantUserIDs = []string{senderID, receiverID}
		conversationID, err := domainmodel.NewSingleConversationID(senderID, receiverID)
		if err != nil {
			return normalizedSend{}, err
		}
		ns.ConversationID = conversationID.String()
	case string(domainmodel.ChatTypeGroup):
		groupRef, err := normalizeMessageConversationComponentID(in.GetGroupId(), "group_id")
		if err != nil {
			return normalizedSend{}, err
		}
		groupID, err := resolveGroupRef(l.ctx, l.svcCtx, groupRef, "group_id")
		if err != nil {
			return normalizedSend{}, err
		}
		if strings.TrimSpace(in.GetReceiverId()) != "" {
			return normalizedSend{}, apperror.InvalidArgument("receiver_id must be empty for group chat")
		}
		participants, err := l.resolveGroupParticipants(groupID, senderID)
		if err != nil {
			return normalizedSend{}, err
		}
		ns.GroupID = groupID
		ns.ParticipantUserIDs = participants
		conversationID, err := domainmodel.NewGroupConversationID(groupID)
		if err != nil {
			return normalizedSend{}, err
		}
		ns.ConversationID = conversationID.String()
	default:
		return normalizedSend{}, apperror.InvalidArgument("chat_type must be single or group")
	}

	if _, err := normalizeConversationID(ns.ConversationID); err != nil {
		return normalizedSend{}, err
	}
	return ns, nil
}

// requireFriendship 校验单聊双方是好友（属主 friends-rpc GetFriendship，经
// relationcache 缓存；缓存不可用时 fail-open 回源 RPC）。
//
// 黑名单不在本轮范围：friends.v1 没有 blocklist 契约，需要先扩契约。
func (l *SendMessageLogic) requireFriendship(senderID, receiverID string) error {
	if l.svcCtx.Config.AllowNonFriendSingleChat {
		return nil
	}
	if l.svcCtx.Friends == nil {
		return apperror.Internal("friendship validator is not configured")
	}
	friends, err := l.svcCtx.Friends.AreFriends(l.ctx, senderID, receiverID)
	if err != nil {
		return err
	}
	if !friends {
		return apperror.Forbidden("single chat requires friendship")
	}
	return nil
}

// resolveGroupParticipants 解析群成员并校验发送者在群内（经 groups-rpc ListMembers，#617）。
func (l *SendMessageLogic) resolveGroupParticipants(groupID, senderID string) ([]string, error) {
	if l.svcCtx.Groups == nil {
		return nil, apperror.Internal("group membership validator is not configured")
	}
	members, err := l.svcCtx.Groups.ListMembers(l.ctx, groupsrpc.ListMembersRequest{
		GroupID:         groupID,
		RequesterUserID: senderID,
	})
	if err != nil {
		return nil, err
	}

	participantIDs := make([]string, 0, len(members.Members))
	senderIsMember := false
	seen := make(map[string]struct{}, len(members.Members))
	for _, member := range members.Members {
		if member.State != "" && member.State != "active" {
			continue
		}
		userID := strings.TrimSpace(member.UserID)
		if userID == "" {
			continue
		}
		if _, ok := seen[userID]; ok {
			continue
		}
		seen[userID] = struct{}{}
		participantIDs = append(participantIDs, userID)
		if userID == senderID {
			senderIsMember = true
		}
	}
	if !senderIsMember {
		return nil, apperror.Forbidden("sender is not a group member")
	}
	return participantIDs, nil
}
