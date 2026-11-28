package logic

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/groupsrpc"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/pipeline"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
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

// SendMessage 的写路径 = 同步持久化 + 进程内异步投递（target-architecture-v2 §5.1）：
//  1. 校验成员/附件（normalize 沿用旧逻辑）；
//  2. 背压准入：管道 admission 队列 >= 90% 容量时直接 503，不写库；
//  3. 单事务内分配 seq、写 messages、更新 conversation_threads（含可见/已读状态）；
//  4. 提交后把投递事件放入进程内 channel，ACK 返回真实 seq。
//
// 入队失败（超时/关停）不影响 ACK：消息已持久化，客户端靠 pull_messages 补齐。
func (l *SendMessageLogic) SendMessage(in *msg.SendMessageRequest) (*msg.SendMessageResponse, error) {
	ns, err := l.normalize(in)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if l.svcCtx.Pipeline == nil {
		// 启动期 svc.NewServiceContext 已兜底；这里防手工构造的 svcCtx 误用。
		return nil, rpcerror.ToStatus(apperror.Internal("messages pipeline is not configured"))
	}

	// 准入背压必须在事务之前：饱和时不允许落库（否则客户端重试会把写路径压垮）。
	if err := l.svcCtx.Pipeline.CheckAdmission(); err != nil {
		l.Errorf("send rejected: messages pipeline saturated depth=%d capacity=%d", l.svcCtx.Pipeline.Depth(), l.svcCtx.Pipeline.Capacity())
		return nil, rpcerror.ToStatus(apperror.ServiceUnavailable("message pipeline is saturated, retry later"))
	}

	payloadHash := messagePayloadHash(ns)
	stored, deduplicated, err := l.persist(ns, payloadHash)
	if err != nil {
		if model.IsPostgresUniqueViolation(err) {
			existing, derr := l.svcCtx.Messages.FindBySenderClient(l.ctx, ns.SenderID, ns.ClientMsgID)
			if derr != nil {
				return nil, rpcerror.ToStatus(derr)
			}
			if existing.PayloadHash != payloadHash {
				return nil, rpcerror.ToStatus(apperror.AlreadyExists("idempotency conflict"))
			}
			// 并发重试落到了同一幂等键：已由另一次请求写入并投递，这里只回 ACK。
			return &msg.SendMessageResponse{Message: messageToPB(existing), Deduplicated: true}, nil
		}
		if model.IsPostgresCheckViolation(err) {
			return nil, rpcerror.ToStatus(apperror.InvalidArgument("invalid message"))
		}
		return nil, rpcerror.ToStatus(err)
	}
	if stored == nil {
		return nil, rpcerror.ToStatus(apperror.Internal("message persistence returned no row"))
	}
	if deduplicated {
		// 幂等重放：原始消息已投递过，不重复入队。
		return &msg.SendMessageResponse{Message: messageToPB(stored), Deduplicated: true}, nil
	}

	l.enqueueDelivery(ns, stored)
	return &msg.SendMessageResponse{Message: messageToPB(stored), Deduplicated: false}, nil
}

// persist 在单事务内完成幂等写入：查重 → 锁会话行分配 seq → 写 messages →
// 补可见/已读状态 → 推进 conversation_threads。事务提交后返回真实落库行。
func (l *SendMessageLogic) persist(ns normalizedSend, payloadHash string) (*model.Messages, bool, error) {
	var stored *model.Messages
	deduplicated := false
	err := l.svcCtx.Messages.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
		msgs := l.svcCtx.Messages.WithSession(session)
		threads := l.svcCtx.Threads.WithSession(session)
		states := l.svcCtx.States.WithSession(session)

		existing, err := msgs.FindBySenderClient(ctx, ns.SenderID, ns.ClientMsgID)
		if err == nil {
			if existing.PayloadHash != payloadHash {
				return apperror.AlreadyExists("idempotency conflict")
			}
			stored = existing
			deduplicated = true
			return nil
		}
		if !errors.Is(err, model.ErrNotFound) {
			return err
		}

		maxSeq, err := threads.UpsertAndLock(ctx, ns.ConversationID, model.UpsertConversationParams{
			ChatType:    ns.ChatType,
			SingleUserA: ns.SenderID,
			SingleUserB: ns.ReceiverID,
			GroupID:     ns.GroupID,
		})
		if err != nil {
			return err
		}
		nextSeq := maxSeq + 1
		sendTime := time.Now().UTC()

		messageID, err := l.svcCtx.MsgIDGen.Next(int64(svc.MsgHintForChatType(ns.ChatType)))
		if err != nil {
			return err
		}
		contentJSON, err := model.EncodeMessageContent(ns.ContentType, ns.Content)
		if err != nil {
			return err
		}
		conversationType, err := model.ConversationTypeValue(ns.ChatType)
		if err != nil {
			return err
		}
		contentType, err := model.ContentTypeValue(ns.ContentType)
		if err != nil {
			return err
		}
		messageOrigin, err := model.MessageOriginValue(ns.MessageOrigin)
		if err != nil {
			return err
		}

		inserted, err := msgs.InsertReturning(ctx, &model.Messages{
			MessageId:             messageID,
			ClientMsgId:           ns.ClientMsgID,
			SenderAccountId:       ns.SenderID,
			ConversationId:        ns.ConversationID,
			Seq:                   nextSeq,
			ConversationType:      conversationType,
			ReceiverAccountId:     ns.ReceiverID,
			GroupId:               ns.GroupID,
			ContentType:           contentType,
			Content:               contentJSON,
			MessageOrigin:         messageOrigin,
			AgentAccountId:        ns.AgentAccountID,
			TriggerMessageId:      ns.TriggerServerMsgID,
			AgentRunId:            ns.AgentRunID,
			AllowRecursiveTrigger: ns.AllowRecursiveTrigger,
			PayloadHash:           payloadHash,
			ClientSendTime:        sql.NullTime{Time: sendTime, Valid: true},
		})
		if err != nil {
			return err
		}

		visibleStartSeq := int64(0)
		if ns.ChatType == model.ChatTypeGroup {
			visibleStartSeq = maxSeq
		}
		visible := model.VisibleUserIDs(ns.SenderID, ns.ReceiverID, ns.ChatType, ns.ParticipantUserIDs)
		if err := states.UpsertVisible(ctx, visible, ns.ConversationID, visibleStartSeq); err != nil {
			return err
		}
		if err := states.UpsertSenderRead(ctx, ns.SenderID, ns.ConversationID, nextSeq); err != nil {
			return err
		}
		if err := threads.UpdateAfterMessage(ctx, ns.ConversationID, strconv.FormatInt(messageID, 10), nextSeq, sendTime); err != nil {
			return err
		}

		stored = inserted
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return stored, deduplicated, nil
}

// enqueueDelivery 把已提交消息的投递事件交给进程内管道。失败不改 ACK：消息已持久化，
// 客户端重连后用 pull_messages 补齐（超时/关停已由 pipeline 计入 dropped 指标）。
func (l *SendMessageLogic) enqueueDelivery(ns normalizedSend, stored *model.Messages) {
	payload, err := buildDeliveryEvent(l.ctx, ns, stored)
	if err != nil {
		observability.RecordPipelineDropped()
		l.Errorf("message persisted but delivery event could not be encoded server_msg_id=%d conversation_id=%q: %v",
			stored.MessageId, stored.ConversationId, err)
		return
	}
	recipients := model.VisibleUserIDs(ns.SenderID, ns.ReceiverID, ns.ChatType, ns.ParticipantUserIDs)
	err = l.svcCtx.Pipeline.Enqueue(l.ctx, pipeline.Event{
		ConversationID: ns.ConversationID,
		RecipientIDs:   recipients,
		Payload:        payload,
		ServerMsgID:    strconv.FormatInt(stored.MessageId, 10),
	})
	if err == nil {
		return
	}
	l.Errorf("message persisted but delivery event dropped server_msg_id=%d conversation_id=%q recipients=%d: %v",
		stored.MessageId, stored.ConversationId, len(recipients), err)
}

// buildDeliveryEvent 生成 gateway 下行 message_received 事件（与旧 push 链路的
// deliveryEventFromMessaging 同形）：content 保持落库的 canonical JSON，客户端按
// server_msg_id/seq 归一。
func buildDeliveryEvent(ctx context.Context, ns normalizedSend, stored *model.Messages) ([]byte, error) {
	if stored == nil {
		return nil, errors.New("stored message is required")
	}
	trace := observability.TraceContextFromContext(ctx)
	event := delivery.NewMessageEvent(delivery.EventMessageReceived, delivery.Message{
		ServerMsgID:           strconv.FormatInt(stored.MessageId, 10),
		ClientMsgID:           stored.ClientMsgId,
		ConversationID:        stored.ConversationId,
		Seq:                   stored.Seq,
		SenderID:              stored.SenderAccountId,
		ReceiverID:            stored.ReceiverAccountId,
		GroupID:               stored.GroupId,
		ChatType:              ns.ChatType,
		ContentType:           ns.ContentType,
		Content:               stored.Content,
		MessageOrigin:         ns.MessageOrigin,
		AgentAccountID:        stored.AgentAccountId,
		TriggerServerMsgID:    stored.TriggerMessageId,
		AgentRunID:            stored.AgentRunId,
		AllowRecursiveTrigger: stored.AllowRecursiveTrigger,
		SendTime:              model.MessageSendTime(stored),
		CreatedAt:             stored.ServerReceivedAt.UTC().UnixMilli(),
		TraceID:               trace.TraceID,
		RequestID:             trace.RequestID,
		TraceParent:           trace.TraceParent,
		TraceState:            trace.TraceState,
	})
	encoded, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}
	return encoded, nil
}

func (l *SendMessageLogic) normalize(in *msg.SendMessageRequest) (normalizedSend, error) {
	senderID, err := normalizeMessageConversationComponentID(in.GetSenderId(), "sender_id")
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
	if err := applyMessageOriginMetadata(&ns, in.GetMessageOrigin(), in.GetAgentAccountId(), in.GetTriggerServerMsgId(), in.GetAgentRunId(), in.GetAllowRecursiveTrigger()); err != nil {
		return normalizedSend{}, err
	}

	switch chatType {
	case model.ChatTypeSingle:
		receiverID, err := normalizeMessageConversationComponentID(in.GetReceiverId(), "receiver_id")
		if err != nil {
			return normalizedSend{}, err
		}
		if senderID == receiverID {
			return normalizedSend{}, apperror.InvalidArgument("sender_id and receiver_id must be different")
		}
		if strings.TrimSpace(in.GetGroupId()) != "" {
			return normalizedSend{}, apperror.InvalidArgument("group_id must be empty for single chat")
		}
		ns.ReceiverID = receiverID
		ns.ParticipantUserIDs = []string{senderID, receiverID}
		ns.ConversationID = model.SingleConversationID(senderID, receiverID)
	case model.ChatTypeGroup:
		groupID, err := normalizeMessageConversationComponentID(in.GetGroupId(), "group_id")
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
		ns.ConversationID = model.GroupConversationID(groupID)
	default:
		return normalizedSend{}, apperror.InvalidArgument("chat_type must be single or group")
	}

	if _, err := normalizeConversationID(ns.ConversationID); err != nil {
		return normalizedSend{}, err
	}
	return ns, nil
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
