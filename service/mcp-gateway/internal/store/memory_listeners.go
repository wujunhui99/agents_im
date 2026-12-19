package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// MemoryListeners is an in-process ListenerStore for unit tests.
type MemoryListeners struct {
	mu         sync.Mutex
	listeners  map[string]*Listener
	groups     map[string]map[string]struct{}
	tempGroups map[string]*TempGroup
	invites    map[string]*GroupInvite
}

// NewMemoryListeners builds an empty in-memory listener store.
func NewMemoryListeners() *MemoryListeners {
	return &MemoryListeners{
		listeners:  map[string]*Listener{},
		groups:     map[string]map[string]struct{}{},
		tempGroups: map[string]*TempGroup{},
		invites:    map[string]*GroupInvite{},
	}
}

func listenerKey(userID, listenerID string) string {
	return strings.TrimSpace(userID) + "\x00" + strings.TrimSpace(listenerID)
}

// UpsertListener implements the same semantics as Postgres.UpsertListener.
func (m *MemoryListeners) UpsertListener(ctx context.Context, userID, listenerID string, setPrivate *bool) (*Listener, error) {
	_ = ctx
	userID = strings.TrimSpace(userID)
	listenerID = strings.TrimSpace(listenerID)
	if userID == "" || listenerID == "" {
		return nil, errors.New("mcp-gateway store: user_id and listener_id are required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := listenerKey(userID, listenerID)
	now := time.Now().UTC()
	existing := m.listeners[key]
	if setPrivate != nil && *setPrivate {
		for k, item := range m.listeners {
			if item.UserID == userID && item.PrivateListen && item.ListenerID != listenerID {
				item.PrivateListen = false
				item.UpdatedAt = now
				m.listeners[k] = item
			}
		}
	}
	if existing == nil {
		existing = &Listener{
			UserID:     userID,
			ListenerID: listenerID,
			CreatedAt:  now,
		}
	}
	if setPrivate != nil {
		existing.PrivateListen = *setPrivate
	}
	existing.UpdatedAt = now
	cp := *existing
	m.listeners[key] = &cp
	out := cp
	return &out, nil
}

// GetListener loads one listener.
func (m *MemoryListeners) GetListener(ctx context.Context, userID, listenerID string) (*Listener, error) {
	_ = ctx
	m.mu.Lock()
	defer m.mu.Unlock()
	item := m.listeners[listenerKey(userID, listenerID)]
	if item == nil {
		return nil, nil
	}
	cp := *item
	return &cp, nil
}

// PrivateListener returns the private-chat listener for an account.
func (m *MemoryListeners) PrivateListener(ctx context.Context, userID string) (*Listener, error) {
	_ = ctx
	m.mu.Lock()
	defer m.mu.Unlock()
	userID = strings.TrimSpace(userID)
	for _, item := range m.listeners {
		if item.UserID == userID && item.PrivateListen {
			cp := *item
			return &cp, nil
		}
	}
	return nil, nil
}

// SetGroupListen enables or disables a group binding.
func (m *MemoryListeners) SetGroupListen(ctx context.Context, userID, listenerID, groupID string, listen bool) error {
	if _, err := m.UpsertListener(ctx, userID, listenerID, nil); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := listenerKey(userID, listenerID)
	set := m.groups[key]
	if set == nil {
		set = map[string]struct{}{}
		m.groups[key] = set
	}
	groupID = strings.TrimSpace(groupID)
	if !listen {
		delete(set, groupID)
		return nil
	}
	set[groupID] = struct{}{}
	return nil
}

// ListGroupListens lists group bindings for a listener.
func (m *MemoryListeners) ListGroupListens(ctx context.Context, userID, listenerID string) ([]GroupListen, error) {
	_ = ctx
	m.mu.Lock()
	defer m.mu.Unlock()
	set := m.groups[listenerKey(userID, listenerID)]
	out := make([]GroupListen, 0, len(set))
	for groupID := range set {
		out = append(out, GroupListen{
			UserID:     strings.TrimSpace(userID),
			ListenerID: strings.TrimSpace(listenerID),
			GroupID:    groupID,
		})
	}
	return out, nil
}

// ListListenersForGroup lists listeners bound to a group.
func (m *MemoryListeners) ListListenersForGroup(ctx context.Context, userID, groupID string) ([]string, error) {
	_ = ctx
	m.mu.Lock()
	defer m.mu.Unlock()
	userID = strings.TrimSpace(userID)
	groupID = strings.TrimSpace(groupID)
	out := make([]string, 0)
	for key, set := range m.groups {
		if _, ok := set[groupID]; !ok {
			continue
		}
		parts := strings.SplitN(key, "\x00", 2)
		if len(parts) != 2 || parts[0] != userID {
			continue
		}
		out = append(out, parts[1])
	}
	return out, nil
}

// SaveTempGroup stores temp group metadata.
func (m *MemoryListeners) SaveTempGroup(ctx context.Context, groupID, creatorUserID string, expiresAt time.Time) error {
	_ = ctx
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tempGroups[strings.TrimSpace(groupID)] = &TempGroup{
		GroupID:       strings.TrimSpace(groupID),
		CreatorUserID: strings.TrimSpace(creatorUserID),
		ExpiresAt:     expiresAt.UTC(),
		CreatedAt:     time.Now().UTC(),
	}
	return nil
}

// GetTempGroup loads temp group metadata.
func (m *MemoryListeners) GetTempGroup(ctx context.Context, groupID string) (*TempGroup, error) {
	_ = ctx
	m.mu.Lock()
	defer m.mu.Unlock()
	item := m.tempGroups[strings.TrimSpace(groupID)]
	if item == nil {
		return nil, nil
	}
	cp := *item
	return &cp, nil
}

// CreateGroupInvite stores an invite.
func (m *MemoryListeners) CreateGroupInvite(ctx context.Context, invite GroupInvite) error {
	_ = ctx
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.invites[invite.Token]; exists {
		return fmt.Errorf("mcp-gateway store: invite exists")
	}
	cp := invite
	m.invites[invite.Token] = &cp
	return nil
}

// ConsumeGroupInvite validates and increments use count.
func (m *MemoryListeners) ConsumeGroupInvite(ctx context.Context, token string) (*GroupInvite, error) {
	_ = ctx
	m.mu.Lock()
	defer m.mu.Unlock()
	item := m.invites[strings.TrimSpace(token)]
	if item == nil {
		return nil, errors.New("invite not found")
	}
	if time.Now().UTC().After(item.ExpiresAt.UTC()) {
		return nil, errors.New("invite expired")
	}
	if item.MaxUses > 0 && item.UseCount >= item.MaxUses {
		return nil, errors.New("invite exhausted")
	}
	item.UseCount++
	cp := *item
	return &cp, nil
}
