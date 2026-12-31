package redisstore

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/codec"
)

// stateRepository implements repository.StateRepository on the per-user state
// hashes. The projections mirror the Postgres join: max_seq from the
// conversation, read/visible from the state row, unread restricted to
// peer-authored messages inside the visibility window, and the last-message
// preview resolved from the conversation's max_seq.
type stateRepository struct {
	store *Store
}

var _ repository.StateRepository = (*stateRepository)(nil)

// loadedState is one (user, conversation) pair read from Redis.
type loadedState struct {
	conversationID domainmodel.ConversationID
	state          map[string]string
	conversation   map[string]string
	unread         int64
	lastMessage    *domainmodel.Message
}

func (l loadedState) maxSeq() int64 { return parseInt64(l.conversation["max_seq"]) }

func (l loadedState) hasReadSeq() int64 { return parseInt64(l.state["last_read_seq"]) }

func (l loadedState) visibleStartSeq() int64 { return parseInt64(l.state["visible_start_seq"]) }

func (r *stateRepository) ListConversationIDs(ctx context.Context, userID string) ([]domainmodel.ConversationID, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rawIDs, err := r.store.client.SMembers(ctx, r.store.stateSetKey(userID)).Result()
	if err != nil {
		return nil, domainerrors.InternalWithCause(err)
	}
	if len(rawIDs) == 0 {
		return []domainmodel.ConversationID{}, nil
	}

	type entry struct {
		id       domainmodel.ConversationID
		activity int64
	}
	pipe := r.store.client.Pipeline()
	commands := make([]*redis.MapStringStringCmd, 0, len(rawIDs))
	ids := make([]domainmodel.ConversationID, 0, len(rawIDs))
	for _, raw := range rawIDs {
		conversationID, err := domainmodel.ParseConversationID(raw)
		if err != nil {
			continue
		}
		ids = append(ids, conversationID)
		commands = append(commands, pipe.HGetAll(ctx, r.store.convKey(conversationID)))
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, domainerrors.InternalWithCause(err)
	}

	entries := make([]entry, 0, len(ids))
	for i, command := range commands {
		fields, err := hgetAllMap(command)
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		if len(fields) == 0 {
			continue
		}
		activity := parseInt64(fields["last_message_at"])
		if activity == 0 {
			activity = parseInt64(fields["updated_at"])
		}
		entries = append(entries, entry{id: ids[i], activity: activity})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].activity != entries[j].activity {
			return entries[i].activity > entries[j].activity
		}
		return entries[i].id.String() < entries[j].id.String()
	})
	out := make([]domainmodel.ConversationID, 0, len(entries))
	for _, item := range entries {
		out = append(out, item.id)
	}
	return out, nil
}

func (r *stateRepository) RepairDirect(ctx context.Context, userID string, conversationID domainmodel.ConversationID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fields, err := r.store.client.HGetAll(ctx, r.store.convKey(conversationID)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return domainerrors.InternalWithCause(err)
	}
	if len(fields) == 0 {
		return nil
	}
	if !isSingleParticipant(fields, userID) {
		return nil
	}
	_, err = repairStateScript.Run(ctx, r.store.client,
		[]string{r.store.stateKey(userID, conversationID), r.store.stateSetKey(userID)},
		codec.UnixMilli(time.Now()), conversationID.String()).Result()
	if err != nil {
		return domainerrors.InternalWithCause(err)
	}
	return nil
}

func (r *stateRepository) RepairAllDirect(ctx context.Context, userID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	iterator := r.store.client.Scan(ctx, 0, r.store.prefix+"conv:*", 1000).Iterator()
	now := codec.UnixMilli(time.Now())
	for iterator.Next(ctx) {
		key := iterator.Val()
		conversationID, err := conversationIDFromKey(r.store.prefix, key)
		if err != nil {
			continue
		}
		fields, err := r.store.client.HGetAll(ctx, key).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return domainerrors.InternalWithCause(err)
		}
		if !isSingleParticipant(fields, userID) {
			continue
		}
		if _, err := repairStateScript.Run(ctx, r.store.client,
			[]string{r.store.stateKey(userID, conversationID), r.store.stateSetKey(userID)},
			now, conversationID.String()).Result(); err != nil {
			return domainerrors.InternalWithCause(err)
		}
	}
	if err := iterator.Err(); err != nil {
		return domainerrors.InternalWithCause(err)
	}
	return nil
}

func (r *stateRepository) LockReadState(ctx context.Context, userID string, conversationID domainmodel.ConversationID) (domainmodel.ReadProgress, error) {
	loaded, err := r.loadState(ctx, userID, conversationID)
	if err != nil {
		return domainmodel.ReadProgress{}, err
	}
	return domainmodel.ReadProgress{
		HasReadSeq:      domainmodel.Seq(loaded.hasReadSeq()),
		MaxSeq:          domainmodel.Seq(loaded.maxSeq()),
		VisibleStartSeq: domainmodel.Seq(loaded.visibleStartSeq()),
	}, nil
}

func (r *stateRepository) AdvanceLastReadSeq(ctx context.Context, userID string, conversationID domainmodel.ConversationID, seq domainmodel.Seq) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := advanceStateScript.Run(ctx, r.store.client,
		[]string{r.store.stateKey(userID, conversationID)},
		seq.Int64(), codec.UnixMilli(time.Now())).Result()
	if err != nil {
		return domainerrors.InternalWithCause(err)
	}
	return nil
}

func (r *stateRepository) QueryState(ctx context.Context, userID string, conversationID domainmodel.ConversationID) (domainmodel.ConversationState, error) {
	loaded, err := r.loadState(ctx, userID, conversationID)
	if err != nil {
		return domainmodel.ConversationState{}, err
	}
	return r.buildState(ctx, loaded)
}

func (r *stateRepository) QueryStates(ctx context.Context, userID string, conversationIDs []domainmodel.ConversationID) ([]domainmodel.ConversationState, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(conversationIDs) == 0 {
		return nil, nil
	}
	loaded, err := r.loadStates(ctx, userID, conversationIDs)
	if err != nil {
		return nil, err
	}
	states := make([]domainmodel.ConversationState, 0, len(loaded))
	for _, item := range loaded {
		state, err := r.buildState(ctx, item)
		if err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, nil
}

func (r *stateRepository) Bounds(ctx context.Context, userID string, conversationID domainmodel.ConversationID) (domainmodel.VisibleBounds, error) {
	loaded, err := r.loadState(ctx, userID, conversationID)
	if err != nil {
		return domainmodel.VisibleBounds{}, err
	}
	return domainmodel.VisibleBounds{
		MaxSeq:          domainmodel.Seq(loaded.maxSeq()),
		VisibleStartSeq: domainmodel.Seq(loaded.visibleStartSeq()),
	}, nil
}

// loadState reads one (user, conversation) pair plus its unread/preview.
func (r *stateRepository) loadState(ctx context.Context, userID string, conversationID domainmodel.ConversationID) (loadedState, error) {
	loaded, err := r.loadStates(ctx, userID, []domainmodel.ConversationID{conversationID})
	if err != nil {
		return loadedState{}, err
	}
	if len(loaded) == 0 {
		return loadedState{}, domainerrors.ErrNotFound
	}
	return loaded[0], nil
}

// loadStates reads many pairs in two pipelines: one for the state/conversation
// hashes, one for the unread window and the last-message preview. Missing pairs
// are absent from the result (the batch contract).
func (r *stateRepository) loadStates(ctx context.Context, userID string, conversationIDs []domainmodel.ConversationID) ([]loadedState, error) {
	pipe := r.store.client.Pipeline()
	stateCommands := make([]*redis.MapStringStringCmd, len(conversationIDs))
	convCommands := make([]*redis.MapStringStringCmd, len(conversationIDs))
	for i, conversationID := range conversationIDs {
		stateCommands[i] = pipe.HGetAll(ctx, r.store.stateKey(userID, conversationID))
		convCommands[i] = pipe.HGetAll(ctx, r.store.convKey(conversationID))
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, domainerrors.InternalWithCause(err)
	}

	loaded := make([]loadedState, 0, len(conversationIDs))
	unreadCommands := make([]*redis.StringSliceCmd, 0, len(conversationIDs))
	lastCommands := make([]*redis.StringCmd, 0, len(conversationIDs))
	unreadPipe := r.store.client.Pipeline()
	for i, conversationID := range conversationIDs {
		state, err := hgetAllMap(stateCommands[i])
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		conversation, err := hgetAllMap(convCommands[i])
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		if len(state) == 0 || len(conversation) == 0 {
			continue
		}
		item := loadedState{conversationID: conversationID, state: state, conversation: conversation}
		loaded = append(loaded, item)

		lower := item.hasReadSeq()
		if item.visibleStartSeq()-1 > lower {
			lower = item.visibleStartSeq() - 1
		}
		unreadCommands = append(unreadCommands, unreadPipe.ZRangeByScore(ctx, r.store.messageSeqsKey(conversationID), &redis.ZRangeBy{
			Min: "(" + strconv.FormatInt(lower, 10),
			Max: "+inf",
		}))
		lastCommands = append(lastCommands, unreadPipe.HGet(ctx, r.store.messagesKey(conversationID), strconv.FormatInt(item.maxSeq(), 10)))
	}
	if len(loaded) == 0 {
		return []loadedState{}, nil
	}
	if _, err := unreadPipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, domainerrors.InternalWithCause(err)
	}

	for i := range loaded {
		seqs, err := unreadCommands[i].Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return nil, domainerrors.InternalWithCause(err)
		}
		if len(seqs) > 0 {
			payloads, err := r.store.client.HMGet(ctx, r.store.messagesKey(loaded[i].conversationID), seqs...).Result()
			if err != nil {
				return nil, domainerrors.InternalWithCause(err)
			}
			for _, raw := range payloads {
				payload, ok := raw.(string)
				if !ok {
					continue
				}
				message, err := codec.UnmarshalMessage([]byte(payload))
				if err != nil {
					return nil, domainerrors.InternalWithCause(err)
				}
				if message.SenderID != userID {
					loaded[i].unread++
				}
			}
		}
		if loaded[i].maxSeq() <= loaded[i].visibleStartSeq() {
			continue
		}
		payload, err := lastCommands[i].Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		message, err := codec.UnmarshalMessage([]byte(payload))
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		loaded[i].lastMessage = message
	}
	return loaded, nil
}

// buildState projects a loaded pair onto the domain read model.
func (r *stateRepository) buildState(_ context.Context, loaded loadedState) (domainmodel.ConversationState, error) {
	state := domainmodel.ConversationState{
		ConversationID: loaded.conversationID,
		MaxSeq:         domainmodel.Seq(loaded.maxSeq()),
		HasReadSeq:     domainmodel.Seq(loaded.hasReadSeq()),
		UnreadCount:    loaded.unread,
	}
	if loaded.lastMessage != nil {
		state.LastMessage = loaded.lastMessage
		state.MaxSeqTime = codec.UnixMilli(loaded.lastMessage.ClientSendTime)
	}
	return state, nil
}

// isSingleParticipant reports whether the conversation hash is a single chat
// whose ordered pair contains userID.
func isSingleParticipant(fields map[string]string, userID string) bool {
	if fields["chat_type"] != domainmodel.ChatTypeSingle.String() {
		return false
	}
	return fields["single_user_a"] == userID || fields["single_user_b"] == userID
}

// conversationIDFromKey strips "{prefix}conv:" from a SCAN result.
func conversationIDFromKey(prefix, key string) (domainmodel.ConversationID, error) {
	trimmed := key
	if len(prefix) < len(key) && key[:len(prefix)] == prefix {
		trimmed = key[len(prefix):]
	}
	if len(trimmed) <= len("conv:") || trimmed[:len("conv:")] != "conv:" {
		return domainmodel.ConversationID{}, domainerrors.InvalidArgument("conversation_id is required")
	}
	return domainmodel.ParseConversationID(trimmed[len("conv:"):])
}
