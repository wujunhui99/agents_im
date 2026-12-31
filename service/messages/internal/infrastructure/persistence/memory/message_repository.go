package memory

import (
	"context"
	"sort"
	"time"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
)

// messageRepository implements repository.MessageRepository on the in-memory
// store. Every method takes the store's lock; Append/AppendBatch also own the
// seq allocation, the idempotency mapping and the conversation preview update.
type messageRepository struct {
	store *Store
}

var _ repository.MessageRepository = (*messageRepository)(nil)

func (r *messageRepository) Append(ctx context.Context, message *domainmodel.Message, conversation domainmodel.Conversation) (repository.AppendResult, error) {
	if err := ctx.Err(); err != nil {
		return repository.AppendResult{}, err
	}
	prepared, err := prepareMessage(r.store, message)
	if err != nil {
		return repository.AppendResult{}, err
	}
	if message.ConversationID != conversation.ID {
		return repository.AppendResult{}, domainerrors.Internal("message conversation_id does not match the conversation")
	}

	r.store.mu.Lock()
	defer r.store.mu.Unlock()

	key := idempotencyKey{senderID: prepared.SenderID, clientMsgID: prepared.ClientMsgID}
	if existingID, ok := r.store.bySenderClient[key]; ok {
		return r.resolveExistingLocked(existingID, prepared.PayloadHash)
	}

	conv := r.store.ensureConversationLocked(conversation)
	stored := r.appendLocked(conv, prepared)
	return repository.AppendResult{Message: cloneMessage(stored)}, nil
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
		if message == nil {
			return nil, domainerrors.InvalidArgument("message is required")
		}
		if message.ConversationID != conversation.ID {
			return nil, domainerrors.Internal("message persist batch spans multiple conversations")
		}
		copied, err := prepareMessage(r.store, message)
		if err != nil {
			return nil, err
		}
		prepared[i] = copied
	}

	r.store.mu.Lock()
	defer r.store.mu.Unlock()

	// Resolve idempotency for the whole batch BEFORE writing anything, so a
	// conflict leaves no partial batch behind (the Postgres batch is also one
	// transaction). A duplicate inside the batch shares its leader's row.
	results := make([]repository.AppendResult, len(prepared))
	leaders := make(map[idempotencyKey]*domainmodel.Message, len(prepared))
	duplicateOf := make(map[int]idempotencyKey, len(prepared))
	fresh := make([]*domainmodel.Message, 0, len(prepared))
	freshIndexes := make([]int, 0, len(prepared))
	for i, message := range prepared {
		key := idempotencyKey{senderID: message.SenderID, clientMsgID: message.ClientMsgID}
		if existingID, ok := r.store.bySenderClient[key]; ok {
			result, err := r.resolveExistingLocked(existingID, message.PayloadHash)
			if err != nil {
				return nil, err
			}
			results[i] = result
			continue
		}
		if leader, ok := leaders[key]; ok {
			if leader.PayloadHash != message.PayloadHash {
				return nil, domainerrors.ErrIdempotentConflict
			}
			// The leader has not been sequenced yet; resolve its committed row
			// after the append below.
			duplicateOf[i] = key
			continue
		}
		leaders[key] = message
		fresh = append(fresh, message)
		freshIndexes = append(freshIndexes, i)
	}

	if len(fresh) == 0 {
		return results, nil
	}

	conv := r.store.ensureConversationLocked(conversation)
	storedByKey := make(map[idempotencyKey]*domainmodel.Message, len(fresh))
	for i, message := range fresh {
		stored := r.appendLocked(conv, message)
		key := idempotencyKey{senderID: stored.SenderID, clientMsgID: stored.ClientMsgID}
		storedByKey[key] = stored
		results[freshIndexes[i]] = repository.AppendResult{Message: cloneMessage(stored)}
	}
	for index, key := range duplicateOf {
		leader, ok := storedByKey[key]
		if !ok {
			return nil, domainerrors.Internal("message persist batch lost its idempotency leader")
		}
		results[index] = repository.AppendResult{Message: cloneMessage(leader), Deduplicated: true}
	}
	return results, nil
}

// appendLocked assigns the next seq, stores the message and advances the
// conversation preview. The caller must hold the store's write lock.
func (r *messageRepository) appendLocked(conv *conversation, message *domainmodel.Message) *domainmodel.Message {
	seq := conv.maxSeq + 1
	stored := cloneMessage(message)
	stored.Seq = seq
	if stored.ServerReceivedAt.IsZero() {
		stored.ServerReceivedAt = time.Now().UTC()
	}
	sendTime := stored.SendTime()
	if sendTime.IsZero() {
		sendTime = stored.ServerReceivedAt
	}
	conv.maxSeq = seq
	conv.lastMessageID = stored.ID
	conv.lastMessageAt = sendTime
	conv.updatedAt = time.Now().UTC()

	r.store.messages[stored.ID] = stored
	r.store.messagesByConversation[conv.id] = append(r.store.messagesByConversation[conv.id], stored)
	r.store.bySenderClient[idempotencyKey{senderID: stored.SenderID, clientMsgID: stored.ClientMsgID}] = stored.ID
	// Register only on the fresh-write path: an idempotent replay must not
	// overwrite the committed row's public id with the retry's throwaway one.
	if r.store.publicIDRegistrar != nil && stored.PublicID != "" {
		r.store.publicIDRegistrar.RegisterMessagePublicID(stored.ID.String(), stored.PublicID)
	}
	return stored
}

func (r *messageRepository) resolveExistingLocked(existingID domainmodel.MessageID, payloadHash string) (repository.AppendResult, error) {
	existing, ok := r.store.messages[existingID]
	if !ok {
		return repository.AppendResult{}, domainerrors.Internal("idempotency key points at a missing message")
	}
	if payloadHash != "" && existing.PayloadHash != payloadHash {
		return repository.AppendResult{}, domainerrors.ErrIdempotentConflict
	}
	return repository.AppendResult{Message: cloneMessage(existing), Deduplicated: true}, nil
}

func (r *messageRepository) FindBySenderClient(ctx context.Context, senderID, clientMsgID string) (*domainmodel.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.store.mu.RLock()
	defer r.store.mu.RUnlock()
	id, ok := r.store.bySenderClient[idempotencyKey{senderID: senderID, clientMsgID: clientMsgID}]
	if !ok {
		return nil, domainerrors.ErrNotFound
	}
	message, ok := r.store.messages[id]
	if !ok {
		return nil, domainerrors.ErrNotFound
	}
	return cloneMessage(message), nil
}

func (r *messageRepository) ListRange(ctx context.Context, conversationID domainmodel.ConversationID, fromSeq, toSeq, maxSeq domainmodel.Seq, limit int, order domainmodel.Order) (domainmodel.MessagePage, error) {
	if err := ctx.Err(); err != nil {
		return domainmodel.MessagePage{}, err
	}
	r.store.mu.RLock()
	defer r.store.mu.RUnlock()

	stored := r.store.messagesByConversation[conversationID]
	if toSeq <= 0 || toSeq > maxSeq {
		toSeq = maxSeq
	}
	if fromSeq > toSeq || maxSeq == 0 || len(stored) == 0 {
		return domainmodel.MessagePage{Messages: []*domainmodel.Message{}, IsEnd: true, NextSeq: fromSeq}, nil
	}
	if order != domainmodel.OrderAsc && order != domainmodel.OrderDesc {
		order = domainmodel.OrderAsc
	}
	if limit < 0 {
		limit = 0
	}

	start := sort.Search(len(stored), func(i int) bool { return stored[i].Seq >= fromSeq })
	end := sort.Search(len(stored), func(i int) bool { return stored[i].Seq > toSeq })
	window := stored[start:end]

	isEnd := true
	if len(window) > limit {
		isEnd = false
		window = window[:limit]
	}

	messages := make([]*domainmodel.Message, 0, len(window))
	for _, message := range window {
		messages = append(messages, cloneMessage(message))
	}
	if order == domainmodel.OrderDesc {
		for left, right := 0, len(messages)-1; left < right; left, right = left+1, right-1 {
			messages[left], messages[right] = messages[right], messages[left]
		}
	}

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
	r.store.mu.RLock()
	defer r.store.mu.RUnlock()
	return int64(len(r.store.messages)), nil
}

// prepareMessage validates the write-path invariants and returns a copy whose
// seq is still unassigned (the store allocates it). Content is encoded once, so
// an unencodable body fails before anything is written.
func prepareMessage(store *Store, message *domainmodel.Message) (*domainmodel.Message, error) {
	if message == nil {
		return nil, domainerrors.InvalidArgument("message is required")
	}
	if err := message.Validate(); err != nil {
		return nil, err
	}
	if _, err := message.Content.Encode(); err != nil {
		return nil, err
	}
	copied := cloneMessage(message)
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
