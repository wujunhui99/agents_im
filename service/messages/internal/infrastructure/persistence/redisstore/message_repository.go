package redisstore

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/codec"
)

// messageRepository implements repository.MessageRepository on Redis. The write
// path delegates to the Lua scripts; the read path uses the seq ZSET plus the
// message hash.
type messageRepository struct {
	store *Store
}

var _ repository.MessageRepository = (*messageRepository)(nil)

func (r *messageRepository) Append(ctx context.Context, message *domainmodel.Message, conversation domainmodel.Conversation) (repository.AppendResult, error) {
	if err := ctx.Err(); err != nil {
		return repository.AppendResult{}, err
	}
	prepared, err := prepareMessage(message)
	if err != nil {
		return repository.AppendResult{}, err
	}
	if prepared.ConversationID != conversation.ID {
		return repository.AppendResult{}, domainerrors.Internal("message conversation_id does not match the conversation")
	}
	payload, err := codec.MarshalMessage(prepared)
	if err != nil {
		return repository.AppendResult{}, domainerrors.InternalWithCause(err)
	}
	now := codec.UnixMilli(time.Now())
	sendTime := prepared.SendTime()
	if sendTime.IsZero() {
		sendTime = time.Now().UTC()
	}

	keys := []string{
		r.store.seqKey(conversation.ID),
		r.store.convKey(conversation.ID),
		r.store.convsKey(),
		r.store.messagesKey(conversation.ID),
		r.store.messageSeqsKey(conversation.ID),
		r.store.idemKey(prepared.SenderID, prepared.ClientMsgID),
		r.store.messageIndexKey(),
		r.store.messageCountKey(),
	}
	stored, deduplicated, err := r.store.execAppendScript(ctx, keys,
		conversation.ChatType.String(),
		conversation.SingleUserA,
		conversation.SingleUserB,
		conversation.GroupID,
		prepared.ID.String(),
		prepared.PayloadHash,
		string(payload),
		codec.UnixMilli(sendTime),
		now,
		conversation.ID.String(),
	)
	if err != nil {
		if errors.Is(err, errConflict) {
			return repository.AppendResult{}, domainerrors.ErrIdempotentConflict
		}
		if errors.Is(err, errBrokenIndex) {
			return repository.AppendResult{}, domainerrors.Internal("idempotency key points at a missing message")
		}
		return repository.AppendResult{}, domainerrors.InternalWithCause(err)
	}
	return repository.AppendResult{Message: stored, Deduplicated: deduplicated}, nil
}

func (r *messageRepository) AppendBatch(ctx context.Context, messages []*domainmodel.Message, conversation domainmodel.Conversation) ([]repository.AppendResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, nil
	}

	payloads := make([]string, len(messages))
	prepared := make([]*domainmodel.Message, len(messages))
	for i, message := range messages {
		if message == nil {
			return nil, domainerrors.InvalidArgument("message is required")
		}
		if message.ConversationID != conversation.ID {
			return nil, domainerrors.Internal("message persist batch spans multiple conversations")
		}
		copied, err := prepareMessage(message)
		if err != nil {
			return nil, err
		}
		encoded, err := codec.MarshalMessage(copied)
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		prepared[i] = copied
		payloads[i] = string(encoded)
	}

	now := codec.UnixMilli(time.Now())
	keys := make([]string, 0, 7+len(prepared))
	keys = append(keys,
		r.store.seqKey(conversation.ID),
		r.store.convKey(conversation.ID),
		r.store.convsKey(),
		r.store.messagesKey(conversation.ID),
		r.store.messageSeqsKey(conversation.ID),
		r.store.messageIndexKey(),
		r.store.messageCountKey(),
	)
	for _, message := range prepared {
		keys = append(keys, r.store.idemKey(message.SenderID, message.ClientMsgID))
	}

	args := make([]any, 0, 7+len(prepared)*4)
	args = append(args,
		conversation.ChatType.String(),
		conversation.SingleUserA,
		conversation.SingleUserB,
		conversation.GroupID,
		len(prepared),
		now,
		conversation.ID.String(),
	)
	for i, message := range prepared {
		sendTime := message.SendTime()
		if sendTime.IsZero() {
			sendTime = time.Now().UTC()
		}
		args = append(args, message.ID.String(), message.PayloadHash, payloads[i], codec.UnixMilli(sendTime))
	}

	result, err := appendBatchScript.Run(ctx, r.store.client, keys, args...).Result()
	if err != nil {
		return nil, domainerrors.InternalWithCause(err)
	}
	values, ok := result.([]interface{})
	if !ok {
		return nil, domainerrors.Internal("unexpected append batch script result")
	}
	// The script returns {2, index} for a conflict and {3, index} for a broken
	// message-id index, before it has written anything.
	if len(values) == 2 {
		status, _ := values[0].(int64)
		switch status {
		case appendConflict:
			return nil, domainerrors.ErrIdempotentConflict
		case appendBrokenIndex:
			return nil, domainerrors.Internal("idempotency key points at a missing message")
		}
	}
	if len(values) != len(prepared)*2 {
		return nil, domainerrors.Internal("unexpected append batch script result")
	}

	results := make([]repository.AppendResult, len(prepared))
	for i := 0; i < len(prepared); i++ {
		status, _ := values[i*2].(int64)
		payload, _ := values[i*2+1].(string)
		switch status {
		case appendFresh, appendDedup:
			stored, err := codec.UnmarshalMessage([]byte(payload))
			if err != nil {
				return nil, domainerrors.InternalWithCause(err)
			}
			results[i] = repository.AppendResult{Message: stored, Deduplicated: status == appendDedup}
		case appendConflict:
			return nil, domainerrors.ErrIdempotentConflict
		case appendBrokenIndex:
			return nil, domainerrors.Internal("idempotency key points at a missing message")
		default:
			return nil, domainerrors.Internal("unknown append batch script status")
		}
	}
	return results, nil
}

func (r *messageRepository) FindBySenderClient(ctx context.Context, senderID, clientMsgID string) (*domainmodel.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	existing, err := r.store.client.Get(ctx, r.store.idemKey(senderID, clientMsgID)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, domainerrors.ErrNotFound
	}
	if err != nil {
		return nil, domainerrors.InternalWithCause(err)
	}
	messageID := existing
	if index := indexByte(existing, '|'); index >= 0 {
		messageID = existing[:index]
	}
	location, err := r.store.client.HGet(ctx, r.store.messageIndexKey(), messageID).Result()
	if errors.Is(err, redis.Nil) {
		return nil, domainerrors.ErrNotFound
	}
	if err != nil {
		return nil, domainerrors.InternalWithCause(err)
	}
	conversationID, seq, ok := splitLocation(location)
	if !ok {
		return nil, domainerrors.Internal("redis message index is inconsistent")
	}
	parsedConversationID, err := domainmodel.ParseConversationID(conversationID)
	if err != nil {
		return nil, domainerrors.InternalWithCause(err)
	}
	payload, err := r.store.client.HGet(ctx, r.store.messagesKey(parsedConversationID), seq).Result()
	if errors.Is(err, redis.Nil) {
		return nil, domainerrors.ErrNotFound
	}
	if err != nil {
		return nil, domainerrors.InternalWithCause(err)
	}
	message, err := codec.UnmarshalMessage([]byte(payload))
	if err != nil {
		return nil, domainerrors.InternalWithCause(err)
	}
	return message, nil
}

func (r *messageRepository) ListRange(ctx context.Context, conversationID domainmodel.ConversationID, fromSeq, toSeq, maxSeq domainmodel.Seq, limit int, order domainmodel.Order) (domainmodel.MessagePage, error) {
	if err := ctx.Err(); err != nil {
		return domainmodel.MessagePage{}, err
	}
	if toSeq <= 0 || toSeq > maxSeq {
		toSeq = maxSeq
	}
	if fromSeq > toSeq || maxSeq == 0 {
		return domainmodel.MessagePage{Messages: []*domainmodel.Message{}, IsEnd: true, NextSeq: fromSeq}, nil
	}
	if order != domainmodel.OrderAsc && order != domainmodel.OrderDesc {
		order = domainmodel.OrderAsc
	}
	if limit < 0 {
		limit = 0
	}

	seqsKey := r.store.messageSeqsKey(conversationID)
	var seqs []string
	var err error
	if order == domainmodel.OrderDesc {
		seqs, err = r.store.client.ZRevRangeByScore(ctx, seqsKey, &redis.ZRangeBy{
			Min:    fmt.Sprintf("%d", fromSeq.Int64()),
			Max:    fmt.Sprintf("%d", toSeq.Int64()),
			Offset: 0,
			Count:  int64(limit) + 1,
		}).Result()
	} else {
		seqs, err = r.store.client.ZRangeByScore(ctx, seqsKey, &redis.ZRangeBy{
			Min:    fmt.Sprintf("%d", fromSeq.Int64()),
			Max:    fmt.Sprintf("%d", toSeq.Int64()),
			Offset: 0,
			Count:  int64(limit) + 1,
		}).Result()
	}
	if err != nil && !errors.Is(err, redis.Nil) {
		return domainmodel.MessagePage{}, domainerrors.InternalWithCause(err)
	}
	if len(seqs) == 0 {
		return domainmodel.MessagePage{Messages: []*domainmodel.Message{}, IsEnd: true, NextSeq: fromSeq}, nil
	}

	isEnd := true
	if len(seqs) > limit {
		isEnd = false
		seqs = seqs[:limit]
	}

	fields := make([]string, len(seqs))
	for i, seq := range seqs {
		fields[i] = seq
	}
	// ZRangeByScore returns ascending seqs; the seq field key is the same string.
	payloads, err := r.store.client.HMGet(ctx, r.store.messagesKey(conversationID), fields...).Result()
	if err != nil {
		return domainmodel.MessagePage{}, domainerrors.InternalWithCause(err)
	}
	messages := make([]*domainmodel.Message, 0, len(payloads))
	for _, raw := range payloads {
		payload, ok := raw.(string)
		if !ok {
			continue
		}
		message, err := codec.UnmarshalMessage([]byte(payload))
		if err != nil {
			return domainmodel.MessagePage{}, domainerrors.InternalWithCause(err)
		}
		messages = append(messages, message)
	}
	// HMGET follows the field order, which is the descending order for a desc page.
	sort.SliceStable(messages, func(i, j int) bool {
		if order == domainmodel.OrderDesc {
			return messages[i].Seq > messages[j].Seq
		}
		return messages[i].Seq < messages[j].Seq
	})

	nextSeq := fromSeq
	if len(messages) > 0 {
		if order == domainmodel.OrderDesc {
			nextSeq = messages[len(messages)-1].Seq - 1
		} else {
			nextSeq = messages[len(messages)-1].Seq + 1
		}
	}
	return domainmodel.MessagePage{Messages: messages, IsEnd: isEnd, NextSeq: nextSeq}, nil
}

func (r *messageRepository) Count(ctx context.Context) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	value, err := r.store.client.Get(ctx, r.store.messageCountKey()).Result()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, domainerrors.InternalWithCause(err)
	}
	return parseInt64(value), nil
}

// prepareMessage validates the write invariants and returns a copy with an
// unassigned seq (the Lua script owns the allocation) and a payload hash.
func prepareMessage(message *domainmodel.Message) (*domainmodel.Message, error) {
	if message == nil {
		return nil, domainerrors.InvalidArgument("message is required")
	}
	if err := message.Validate(); err != nil {
		return nil, err
	}
	copied := *message
	copied.Participants = append([]string(nil), message.Participants...)
	copied.Seq = 0
	if copied.ServerReceivedAt.IsZero() {
		copied.ServerReceivedAt = time.Now().UTC()
	}
	if copied.PublicID == "" {
		minted, err := publicid.New(publicid.KindMsg)
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		copied.PublicID = minted
	}
	if copied.PayloadHash == "" {
		copied.PayloadHash = copied.ComputePayloadHash()
	}
	if _, err := copied.Content.Encode(); err != nil {
		return nil, err
	}
	return &copied, nil
}

func indexByte(value string, target byte) int {
	for i := 0; i < len(value); i++ {
		if value[i] == target {
			return i
		}
	}
	return -1
}

// splitLocation parses "conversationID\x1fseq".
func splitLocation(raw string) (string, string, bool) {
	for i := 0; i < len(raw); i++ {
		if raw[i] == idSeparator[0] {
			if i == 0 || i == len(raw)-1 {
				return "", "", false
			}
			return raw[:i], raw[i+1:], true
		}
	}
	return "", "", false
}
