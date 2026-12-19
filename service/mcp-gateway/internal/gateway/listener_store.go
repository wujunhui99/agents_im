package gateway

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/store"
)

// ListenerStore persists per-session listen preferences and invite tokens.
type ListenerStore interface {
	UpsertListener(ctx context.Context, userID, listenerID string, setPrivate *bool) (*store.Listener, error)
	GetListener(ctx context.Context, userID, listenerID string) (*store.Listener, error)
	PrivateListener(ctx context.Context, userID string) (*store.Listener, error)
	SetGroupListen(ctx context.Context, userID, listenerID, groupID string, listen bool) error
	ListGroupListens(ctx context.Context, userID, listenerID string) ([]store.GroupListen, error)
	ListListenersForGroup(ctx context.Context, userID, groupID string) ([]string, error)
	SaveTempGroup(ctx context.Context, groupID, creatorUserID string, expiresAt time.Time) error
	GetTempGroup(ctx context.Context, groupID string) (*store.TempGroup, error)
	CreateGroupInvite(ctx context.Context, invite store.GroupInvite) error
	ConsumeGroupInvite(ctx context.Context, token string) (*store.GroupInvite, error)
}
