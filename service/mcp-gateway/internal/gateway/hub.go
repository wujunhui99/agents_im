package gateway

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// InboxHub tracks waiters for await_inbox and can fan out resource-updated
// notifications when the gateway observes a matching send on this process.
type InboxHub struct {
	mu      sync.Mutex
	waiters map[string][]chan struct{} // userID\x00listenerID -> waiters
	logger  *log.Logger
	server  *mcp.Server
}

func newInboxHub(server *mcp.Server, logger *log.Logger) *InboxHub {
	return &InboxHub{
		waiters: map[string][]chan struct{}{},
		logger:  logger,
		server:  server,
	}
}

func hubKey(userID, listenerID string) string {
	return strings.TrimSpace(userID) + "\x00" + strings.TrimSpace(listenerID)
}

// NotifyListener wakes await_inbox waiters and emits a resource-updated notification.
func (h *InboxHub) NotifyListener(ctx context.Context, userID, listenerID string) {
	if h == nil {
		return
	}
	key := hubKey(userID, listenerID)
	h.mu.Lock()
	waiters := h.waiters[key]
	h.waiters[key] = nil
	h.mu.Unlock()
	for _, ch := range waiters {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	if h.server != nil && strings.TrimSpace(listenerID) != "" {
		_ = h.server.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{
			URI: inboxURI(listenerID),
		})
	}
}

// Wait registers a waiter until NotifyListener or timeout.
func (h *InboxHub) Wait(ctx context.Context, userID, listenerID string, timeout time.Duration) bool {
	if h == nil {
		return false
	}
	ch := make(chan struct{}, 1)
	key := hubKey(userID, listenerID)
	h.mu.Lock()
	h.waiters[key] = append(h.waiters[key], ch)
	h.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		h.removeWaiter(key, ch)
		return false
	case <-timer.C:
		h.removeWaiter(key, ch)
		return false
	case <-ch:
		h.removeWaiter(key, ch)
		return true
	}
}

func (h *InboxHub) removeWaiter(key string, ch chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := h.waiters[key]
	out := list[:0]
	for _, item := range list {
		if item != ch {
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		delete(h.waiters, key)
	} else {
		h.waiters[key] = out
	}
}
