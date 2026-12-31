package discard

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
)

// messageRepository is the black-hole MessageRepository: it allocates seq,
// resolves the bounded idempotency cache and returns a synthetic message, but
// stores no message rows. ListRange and Count are intentionally empty.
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

	now := time.Now().UTC()
	key := idempotencyKey{senderID: prepared.SenderID, clientMsgID: prepared.ClientMsgID}

	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if entry, ok := r.store.idem.get(key, now); ok {
		if entry.payloadHash != prepared.PayloadHash {
			return repository.AppendResult{}, domainerrors.ErrIdempotentConflict
		}
		return repository.AppendResult{Message: dedupeMessage(prepared, entry.message), Deduplicated: true}, nil
	}

	stored := r.appendLocked(conversation, prepared, now)
	r.store.idem.put(key, idemEntry{message: metadataOf(stored), payloadHash: prepared.PayloadHash}, now)
	return repository.AppendResult{Message: stored}, nil
}

func (r *messageRepository) AppendBatch(ctx context.Context, messages []*domainmodel.Message, conversation domainmodel.Conversation) ([]repository.AppendResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, nil
	}
	prepared := make([]*domainmodel.Message, len(messages))
	for i, message := range messages {
		copied, err := prepareMessage(message)
		if err != nil {
			return nil, err
		}
		if copied.ConversationID != conversation.ID {
			return nil, domainerrors.Internal("message persist batch spans multiple conversations")
		}
		prepared[i] = copied
	}

	now := time.Now().UTC()
	results := make([]repository.AppendResult, len(prepared))
	leaders := make(map[idempotencyKey]*domainmodel.Message, len(prepared))

	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	for i, message := range prepared {
		key := idempotencyKey{senderID: message.SenderID, clientMsgID: message.ClientMsgID}
		if entry, ok := r.store.idem.get(key, now); ok {
			if entry.payloadHash != message.PayloadHash {
				return nil, domainerrors.ErrIdempotentConflict
			}
			results[i] = repository.AppendResult{Message: dedupeMessage(message, entry.message), Deduplicated: true}
			continue
		}
		if leader, ok := leaders[key]; ok {
			if leader.PayloadHash != message.PayloadHash {
				return nil, domainerrors.ErrIdempotentConflict
			}
			results[i] = repository.AppendResult{Message: cloneMessage(leader), Deduplicated: true}
			continue
		}
		stored := r.appendLocked(conversation, message, now)
		leaders[key] = stored
		results[i] = repository.AppendResult{Message: cloneMessage(stored)}
		r.store.idem.put(key, idemEntry{message: metadataOf(stored), payloadHash: message.PayloadHash}, now)
	}
	return results, nil
}

// appendLocked assigns the next seq and advances the in-memory conversation
// counters. The caller holds the store lock.
func (r *messageRepository) appendLocked(conversation domainmodel.Conversation, message *domainmodel.Message, now time.Time) *domainmodel.Message {
	conv := r.store.ensureConversationLocked(conversation)
	seq := conv.maxSeq + 1
	stored := cloneMessage(message)
	stored.Seq = seq
	if stored.ServerReceivedAt.IsZero() {
		stored.ServerReceivedAt = now
	}
	sendTime := stored.SendTime()
	if sendTime.IsZero() {
		sendTime = stored.ServerReceivedAt
	}
	conv.maxSeq = seq
	conv.lastMessageID = stored.ID
	conv.lastMessageAt = sendTime
	conv.updatedAt = now
	return stored
}

// dedupeMessage reuses the retry's payload (identical by hash) but restores the
// originally committed ids, seq and timestamps.
func dedupeMessage(input, meta *domainmodel.Message) *domainmodel.Message {
	stored := cloneMessage(input)
	stored.ID = meta.ID
	stored.PublicID = meta.PublicID
	stored.Seq = meta.Seq
	stored.ClientSendTime = meta.ClientSendTime
	stored.ServerReceivedAt = meta.ServerReceivedAt
	stored.PayloadHash = meta.PayloadHash
	return stored
}

func (r *messageRepository) FindBySenderClient(ctx context.Context, senderID, clientMsgID string) (*domainmodel.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.store.mu.RLock()
	cache := r.store.idem
	r.store.mu.RUnlock()
	entry, ok := cache.get(idempotencyKey{senderID: senderID, clientMsgID: clientMsgID}, time.Now().UTC())
	if !ok {
		return nil, domainerrors.ErrNotFound
	}
	return cloneMessage(entry.message), nil
}

// ListRange is empty by contract: discard keeps no message rows.
func (r *messageRepository) ListRange(ctx context.Context, _ domainmodel.ConversationID, fromSeq, toSeq, maxSeq domainmodel.Seq, _ int, _ domainmodel.Order) (domainmodel.MessagePage, error) {
	if err := ctx.Err(); err != nil {
		return domainmodel.MessagePage{}, err
	}
	if toSeq <= 0 || toSeq > maxSeq {
		toSeq = maxSeq
	}
	if fromSeq > toSeq || maxSeq == 0 {
		fromSeq = 0
	}
	return domainmodel.MessagePage{Messages: []*domainmodel.Message{}, IsEnd: true, NextSeq: fromSeq}, nil
}

// Count is always 0: no message is persisted.
func (r *messageRepository) Count(ctx context.Context) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return 0, nil
}

func prepareMessage(message *domainmodel.Message) (*domainmodel.Message, error) {
	if message == nil {
		return nil, domainerrors.InvalidArgument("message is required")
	}
	if err := message.Validate(); err != nil {
		return nil, err
	}
	copied := cloneMessage(message)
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
	return copied, nil
}
