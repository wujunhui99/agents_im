package postgres

import (
	"context"

	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/errormap"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
	msgmodel "github.com/wujunhui99/agents_im/service/messages/internal/model"
)

// conversationRepository implements repository.ConversationRepository on the
// conversation_threads table.
type conversationRepository struct {
	threads msgmodel.ConversationThreadsModel
}

var _ repository.ConversationRepository = (*conversationRepository)(nil)

func (r *conversationRepository) Count(ctx context.Context) (int64, error) {
	if r.threads == nil {
		return 0, domainerrors.Internal("conversation repository is not configured")
	}
	count, err := r.threads.CountConversations(ctx)
	if err != nil {
		return 0, errormap.FromStorageError(err)
	}
	return count, nil
}

func (r *conversationRepository) ListRecent(ctx context.Context, limit int) ([]repository.RecentConversation, error) {
	if r.threads == nil {
		return nil, domainerrors.Internal("conversation repository is not configured")
	}
	rows, err := r.threads.ListRecentConversations(ctx, limit)
	if err != nil {
		return nil, errormap.FromStorageError(err)
	}
	recent := make([]repository.RecentConversation, 0, len(rows))
	for _, row := range rows {
		conversationID, err := domainmodel.ParseConversationID(row.ConversationID)
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		lastMessageID, err := parseLastMessageID(row.LastMessageID)
		if err != nil {
			return nil, err
		}
		recent = append(recent, repository.RecentConversation{
			ConversationID: conversationID,
			MaxSeq:         domainmodel.Seq(row.MaxSeq),
			LastMessageID:  lastMessageID,
		})
	}
	return recent, nil
}
