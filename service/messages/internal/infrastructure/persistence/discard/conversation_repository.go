package discard

import (
	"context"
	"sort"

	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
)

// conversationRepository exposes the in-memory conversation counters.
type conversationRepository struct {
	store *Store
}

var _ repository.ConversationRepository = (*conversationRepository)(nil)

func (r *conversationRepository) Count(ctx context.Context) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	r.store.mu.RLock()
	defer r.store.mu.RUnlock()
	return int64(len(r.store.conversations)), nil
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
	r.store.mu.RLock()
	defer r.store.mu.RUnlock()

	sorted := sortedConversations(r.store.conversations)
	if len(sorted) > limit {
		sorted = sorted[:limit]
	}
	recent := make([]repository.RecentConversation, 0, len(sorted))
	for _, conv := range sorted {
		recent = append(recent, repository.RecentConversation{
			ConversationID: conv.id,
			MaxSeq:         conv.maxSeq,
			LastMessageID:  conv.lastMessageID,
		})
	}
	return recent, nil
}

// sortConversations orders by activity desc then conversation id asc, matching
// the Postgres admin projection.
func sortConversations(list []*conversation) {
	sort.Slice(list, func(i, j int) bool {
		left, right := list[i].activity(), list[j].activity()
		if !left.Equal(right) {
			return left.After(right)
		}
		return list[i].id.String() < list[j].id.String()
	})
}
