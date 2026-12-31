package redisstore

import (
	"context"
	"errors"
	"sort"

	"github.com/redis/go-redis/v9"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
)

// conversationRepository implements repository.ConversationRepository on the
// conversation hash + activity ZSET.
type conversationRepository struct {
	store *Store
}

var _ repository.ConversationRepository = (*conversationRepository)(nil)

func (r *conversationRepository) Count(ctx context.Context) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	count, err := r.store.client.ZCard(ctx, r.store.convsKey()).Result()
	if err != nil {
		return 0, domainerrors.InternalWithCause(err)
	}
	return count, nil
}

func (r *conversationRepository) ListRecent(ctx context.Context, limit int) ([]repository.RecentConversation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	ids, err := r.store.client.ZRevRange(ctx, r.store.convsKey(), 0, int64(limit-1)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, domainerrors.InternalWithCause(err)
	}
	if len(ids) == 0 {
		return []repository.RecentConversation{}, nil
	}

	pipe := r.store.client.Pipeline()
	commands := make([]*redis.MapStringStringCmd, len(ids))
	for i, raw := range ids {
		conversationID, err := domainmodel.ParseConversationID(raw)
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		commands[i] = pipe.HGetAll(ctx, r.store.convKey(conversationID))
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, domainerrors.InternalWithCause(err)
	}

	type recentRow struct {
		conversation repository.RecentConversation
		activity     int64
	}
	rows := make([]recentRow, 0, len(commands))
	for i, command := range commands {
		fields, err := command.Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return nil, domainerrors.InternalWithCause(err)
		}
		if len(fields) == 0 {
			continue
		}
		conversationID, err := domainmodel.ParseConversationID(ids[i])
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		activity := parseInt64(fields["last_message_at"])
		if activity == 0 {
			activity = parseInt64(fields["updated_at"])
		}
		rows = append(rows, recentRow{
			conversation: repository.RecentConversation{
				ConversationID: conversationID,
				MaxSeq:         domainmodel.Seq(parseInt64(fields["max_seq"])),
				LastMessageID:  domainmodel.MessageID(parseInt64(fields["last_message_id"])),
			},
			activity: activity,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].activity != rows[j].activity {
			return rows[i].activity > rows[j].activity
		}
		return rows[i].conversation.ConversationID.String() < rows[j].conversation.ConversationID.String()
	})
	recent := make([]repository.RecentConversation, 0, len(rows))
	for _, row := range rows {
		recent = append(recent, row.conversation)
	}
	return recent, nil
}

// hgetAllMap is a small helper used by the state repository for pipeline reads.
func hgetAllMap(command *redis.MapStringStringCmd) (map[string]string, error) {
	fields, err := command.Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	return fields, nil
}
