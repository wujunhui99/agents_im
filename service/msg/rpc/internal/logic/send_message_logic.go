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

// SendMessage 的写路径 = 同步持久化关键路径 + 进程内异步第二阶段
// （target-architecture-v2 §5.1，issue #704 P1 两阶段写）：
//  1. normalize：校验附件/群成员；单聊额外校验好友关系（friends-rpc + relation cache）；
//  2. 背压准入：投递管道 admission 队列 >= 90% 容量时直接 503，不写库；
//  3. 关键路径事务只做两件事：会话行锁内分配 seq、写 messages；
//  4. 提交后 ACK 带真实 seq；派生状态（可见/已读/会话末条投影）与下行投递交给管道异步执行。
//
// 两条异步 lane 的可靠性要求不同：下行投递可丢（客户端 pull_messages 补齐），派生状态
// 不可丢（丢了用户看不到会话），因此 state lane 有独立容量、独立 worker、按会话批量
// 提交，并在排队失败时回退为同步执行。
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
			// 并发重试落到了同一幂等键：已由另一次请求写入并投递，这里不再推一次。
			// 但派生状态是幂等的，重放一次能把"上次提交后状态行写失败"的会话自愈。
			l.enqueueState(ns, existing)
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
		// 幂等重放：原始消息已投递过，不重复推；派生状态幂等，重放一次做自愈。
		l.enqueueState(ns, stored)
		return &msg.SendMessageResponse{Message: messageToPB(stored), Deduplicated: true}, nil
	}

	// 两阶段写的第二阶段：先落派生状态（读投影），再推下行事件。状态先入队，
	// 保证客户端收到推送后立刻查 seqs 时已能看到该会话。
	l.enqueueState(ns, stored)
	l.enqueueDelivery(ns, stored)
	return &msg.SendMessageResponse{Message: messageToPB(stored), Deduplicated: false}, nil
}

// persist 在单事务内完成幂等写入的关键路径（issue #704 P1 两阶段写）：
// 查重 → 会话行锁内分配 seq → 写 messages。事务提交后返回真实落库行。
//
// 原先同事务内的"补可见/已读状态 + 推进 conversation_threads"三件事已移入管道
// 异步执行（见 enqueueState）：它们只服务于读投影，不是 ACK 的必要条件，却把每次
// 发送从 2 条 SQL 拉到 8+ 条，并让事务持有会话行锁的时间变长（同会话并发全堵在
// 这里）。现在锁只覆盖"分配 seq + 插消息"，同会话串行段最短。
func (l *SendMessageLogic) persist(ns normalizedSend, payloadHash string) (*model.Messages, bool, error) {
	var stored *model.Messages
	deduplicated := false
	err := l.svcCtx.Messages.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
		msgs := l.svcCtx.Messages.WithSession(session)
		threads := l.svcCtx.Threads.WithSession(session)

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

		// seq 分配与行锁是同一条 UPDATE ... RETURNING：并发事务在行锁上串行，
		// 各自读到上一个已提交的 max_seq，因此 seq 严格单调、无空洞；事务回滚会
		// 连自增一起回滚，失败的发送不消耗 seq。
		nextSeq, err := threads.AllocateSeq(ctx, ns.ConversationID, model.UpsertConversationParams{
			ChatType:    ns.ChatType,
			SingleUserA: ns.SenderID,
			SingleUserB: ns.ReceiverID,
			GroupID:     ns.GroupID,
		})
		if err != nil {
			return err
		}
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

		stored = inserted
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return stored, deduplicated, nil
}

// enqueueState 把"可见态/已读态/会话末条消息"三件派生写入交给管道异步执行
// （issue #704 P1）。它们不能丢，所以和投递事件不是一条链：
//
//   - 正常：进 state lane，worker 按会话批量、单事务落库；
//   - 排队失败（队列满/关停）：立刻在当前 goroutine 同步落库（fail-safe），
//     延迟变差但语义不变。
//
// 两条路径都最终调用同一个幂等 Applier，因此重放/重试不会改变结果。
func (l *SendMessageLogic) enqueueState(ns normalizedSend, stored *model.Messages) {
	if stored == nil {
		return
	}
	event := buildStateEvent(ns, stored)
	if l.svcCtx.Pipeline != nil {
		if err := l.svcCtx.Pipeline.EnqueueState(l.ctx, event); err == nil {
			return
		} else {
			l.Errorf("message persisted but deferred state could not be queued, applying inline conversation_id=%q seq=%d: %v",
				event.ConversationID, event.Seq, err)
		}
	}
	if l.svcCtx.StateApplier == nil {
		return
	}
	observability.RecordMessageStateApply("inline")
	if err := l.svcCtx.StateApplier.ApplyOne(l.ctx, event); err != nil {
		observability.RecordMessageStateApply("failed")
		l.Errorf("message persisted but deferred state could not be applied conversation_id=%q seq=%d server_msg_id=%s: %v",
			event.ConversationID, event.Seq, event.ServerMsgID, err)
	}
}

// buildStateEvent 把已提交消息投影成异步状态事件。SendTime 取落库的
// client_send_time，保证 conversation_threads.last_message_at 与 messages 一致。
func buildStateEvent(ns normalizedSend, stored *model.Messages) pipeline.StateEvent {
	sendTime := stored.ClientSendTime.Time
	if !stored.ClientSendTime.Valid || sendTime.IsZero() {
		sendTime = time.Now().UTC()
	}
	return pipeline.StateEvent{
		ConversationID: stored.ConversationId,
		ChatType:       ns.ChatType,
		SenderID:       stored.SenderAccountId,
		VisibleUserIDs: model.VisibleUserIDs(ns.SenderID, ns.ReceiverID, ns.ChatType, ns.ParticipantUserIDs),
		Seq:            stored.Seq,
		ServerMsgID:    strconv.FormatInt(stored.MessageId, 10),
		SendTime:       sendTime,
	}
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
		// 单聊必须先确认好友关系（issue #704 P0-3）：校验发生在 normalize 内、
		// persist 之前，因此非好友请求不会写库，也不会消耗 seq。
		if err := l.requireFriendship(senderID, receiverID); err != nil {
			return normalizedSend{}, err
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
