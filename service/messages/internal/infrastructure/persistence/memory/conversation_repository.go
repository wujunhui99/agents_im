package memory

import (
	"context"

	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
)

// conversationRepository implements repository.ConversationRepository on the
// in-memory conversation rows.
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

	sorted := r.store.sortedConversations()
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
