package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Listener is one MCP session endpoint registered by an agent account.
type Listener struct {
	UserID        string
	ListenerID    string
	PrivateListen bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// GroupListen binds a listener to one group.
type GroupListen struct {
	UserID     string
	ListenerID string
	GroupID    string
	CreatedAt  time.Time
}

// TempGroup records an MCP-created temporary group and its expiry.
type TempGroup struct {
	GroupID       string
	CreatorUserID string
	ExpiresAt     time.Time
	CreatedAt     time.Time
}

// GroupInvite is a short-lived join token for a group.
type GroupInvite struct {
	Token         string
	GroupID       string
	CreatorUserID string
	ExpiresAt     time.Time
	MaxUses       int
	UseCount      int
	CreatedAt     time.Time
}

// UpsertListener creates or refreshes a listener row. When setPrivate is non-nil,
// private_listen is updated; enabling private listen clears any previous private
// listener on the same account.
func (p *Postgres) UpsertListener(ctx context.Context, userID, listenerID string, setPrivate *bool) (*Listener, error) {
	userID = strings.TrimSpace(userID)
	listenerID = strings.TrimSpace(listenerID)
	if userID == "" || listenerID == "" {
		return nil, errors.New("mcp-gateway store: user_id and listener_id are required")
	}
	if setPrivate != nil && *setPrivate {
		tx, err := p.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, fmt.Errorf("mcp-gateway store: begin listener tx: %w", err)
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.ExecContext(ctx, `
update mcp_listeners
set private_listen = false, updated_at = now()
where user_id = $1 and private_listen = true and listener_id <> $2`, userID, listenerID); err != nil {
			return nil, fmt.Errorf("mcp-gateway store: clear previous private listener: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
insert into mcp_listeners (user_id, listener_id, private_listen)
values ($1, $2, true)
on conflict (user_id, listener_id) do update
set private_listen = true, updated_at = now()`, userID, listenerID); err != nil {
			return nil, fmt.Errorf("mcp-gateway store: upsert private listener: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("mcp-gateway store: commit listener tx: %w", err)
		}
		return p.GetListener(ctx, userID, listenerID)
	}

	if setPrivate == nil {
		_, err := p.db.ExecContext(ctx, `
insert into mcp_listeners (user_id, listener_id, private_listen)
values ($1, $2, false)
on conflict (user_id, listener_id) do update
set updated_at = now()`, userID, listenerID)
		if err != nil {
			return nil, fmt.Errorf("mcp-gateway store: upsert listener: %w", err)
		}
	} else {
		_, err := p.db.ExecContext(ctx, `
insert into mcp_listeners (user_id, listener_id, private_listen)
values ($1, $2, $3)
on conflict (user_id, listener_id) do update
set private_listen = excluded.private_listen, updated_at = now()`, userID, listenerID, *setPrivate)
		if err != nil {
			return nil, fmt.Errorf("mcp-gateway store: upsert listener private flag: %w", err)
		}
	}
	return p.GetListener(ctx, userID, listenerID)
}

// GetListener loads one listener row.
func (p *Postgres) GetListener(ctx context.Context, userID, listenerID string) (*Listener, error) {
	row := p.db.QueryRowContext(ctx, `
select user_id, listener_id, private_listen, created_at, updated_at
from mcp_listeners
where user_id = $1 and listener_id = $2`, strings.TrimSpace(userID), strings.TrimSpace(listenerID))
	var out Listener
	if err := row.Scan(&out.UserID, &out.ListenerID, &out.PrivateListen, &out.CreatedAt, &out.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("mcp-gateway store: get listener: %w", err)
	}
	return &out, nil
}

// PrivateListener returns the account's current private-chat listener, if any.
func (p *Postgres) PrivateListener(ctx context.Context, userID string) (*Listener, error) {
	row := p.db.QueryRowContext(ctx, `
select user_id, listener_id, private_listen, created_at, updated_at
from mcp_listeners
where user_id = $1 and private_listen = true`, strings.TrimSpace(userID))
	var out Listener
	if err := row.Scan(&out.UserID, &out.ListenerID, &out.PrivateListen, &out.CreatedAt, &out.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("mcp-gateway store: private listener: %w", err)
	}
	return &out, nil
}

// SetGroupListen enables or disables group listen for one listener.
func (p *Postgres) SetGroupListen(ctx context.Context, userID, listenerID, groupID string, listen bool) error {
	userID = strings.TrimSpace(userID)
	listenerID = strings.TrimSpace(listenerID)
	groupID = strings.TrimSpace(groupID)
	if userID == "" || listenerID == "" || groupID == "" {
		return errors.New("mcp-gateway store: user_id, listener_id and group_id are required")
	}
	if _, err := p.UpsertListener(ctx, userID, listenerID, nil); err != nil {
		return err
	}
	if !listen {
		_, err := p.db.ExecContext(ctx, `
delete from mcp_group_listens
where user_id = $1 and listener_id = $2 and group_id = $3`, userID, listenerID, groupID)
		if err != nil {
			return fmt.Errorf("mcp-gateway store: clear group listen: %w", err)
		}
		return nil
	}
	_, err := p.db.ExecContext(ctx, `
insert into mcp_group_listens (user_id, listener_id, group_id)
values ($1, $2, $3)
on conflict do nothing`, userID, listenerID, groupID)
	if err != nil {
		return fmt.Errorf("mcp-gateway store: set group listen: %w", err)
	}
	return nil
}

// ListGroupListens returns groups a listener is bound to.
func (p *Postgres) ListGroupListens(ctx context.Context, userID, listenerID string) ([]GroupListen, error) {
	rows, err := p.db.QueryContext(ctx, `
select user_id, listener_id, group_id, created_at
from mcp_group_listens
where user_id = $1 and listener_id = $2
order by group_id`, strings.TrimSpace(userID), strings.TrimSpace(listenerID))
	if err != nil {
		return nil, fmt.Errorf("mcp-gateway store: list group listens: %w", err)
	}
	defer rows.Close()
	out := make([]GroupListen, 0)
	for rows.Next() {
		var item GroupListen
		if err := rows.Scan(&item.UserID, &item.ListenerID, &item.GroupID, &item.CreatedAt); err != nil {
			return nil, fmt.Errorf("mcp-gateway store: scan group listen: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListListenersForGroup returns listener ids bound to a group for one account.
func (p *Postgres) ListListenersForGroup(ctx context.Context, userID, groupID string) ([]string, error) {
	rows, err := p.db.QueryContext(ctx, `
select listener_id from mcp_group_listens
where user_id = $1 and group_id = $2
order by listener_id`, strings.TrimSpace(userID), strings.TrimSpace(groupID))
	if err != nil {
		return nil, fmt.Errorf("mcp-gateway store: listeners for group: %w", err)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SaveTempGroup records a temporary group expiry.
func (p *Postgres) SaveTempGroup(ctx context.Context, groupID, creatorUserID string, expiresAt time.Time) error {
	_, err := p.db.ExecContext(ctx, `
insert into mcp_temp_groups (group_id, creator_user_id, expires_at)
values ($1, $2, $3)
on conflict (group_id) do update
set expires_at = excluded.expires_at`, strings.TrimSpace(groupID), strings.TrimSpace(creatorUserID), expiresAt.UTC())
	if err != nil {
		return fmt.Errorf("mcp-gateway store: save temp group: %w", err)
	}
	return nil
}

// GetTempGroup loads temp-group metadata.
func (p *Postgres) GetTempGroup(ctx context.Context, groupID string) (*TempGroup, error) {
	row := p.db.QueryRowContext(ctx, `
select group_id, creator_user_id, expires_at, created_at
from mcp_temp_groups where group_id = $1`, strings.TrimSpace(groupID))
	var out TempGroup
	if err := row.Scan(&out.GroupID, &out.CreatorUserID, &out.ExpiresAt, &out.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("mcp-gateway store: get temp group: %w", err)
	}
	return &out, nil
}

// CreateGroupInvite inserts a new invite token.
func (p *Postgres) CreateGroupInvite(ctx context.Context, invite GroupInvite) error {
	_, err := p.db.ExecContext(ctx, `
insert into mcp_group_invites (token, group_id, creator_user_id, expires_at, max_uses, use_count)
values ($1, $2, $3, $4, $5, $6)`,
		invite.Token, invite.GroupID, invite.CreatorUserID, invite.ExpiresAt.UTC(), invite.MaxUses, invite.UseCount)
	if err != nil {
		return fmt.Errorf("mcp-gateway store: create group invite: %w", err)
	}
	return nil
}

// ConsumeGroupInvite validates and increments use_count for a token.
func (p *Postgres) ConsumeGroupInvite(ctx context.Context, token string) (*GroupInvite, error) {
	token = strings.TrimSpace(token)
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("mcp-gateway store: begin invite tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
select token, group_id, creator_user_id, expires_at, max_uses, use_count, created_at
from mcp_group_invites
where token = $1
for update`, token)
	var out GroupInvite
	if err := row.Scan(&out.Token, &out.GroupID, &out.CreatorUserID, &out.ExpiresAt, &out.MaxUses, &out.UseCount, &out.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, fmt.Errorf("mcp-gateway store: load invite: %w", err)
	}
	if time.Now().UTC().After(out.ExpiresAt.UTC()) {
		return nil, fmt.Errorf("invite expired")
	}
	if out.MaxUses > 0 && out.UseCount >= out.MaxUses {
		return nil, fmt.Errorf("invite exhausted")
	}
	if _, err := tx.ExecContext(ctx, `
update mcp_group_invites set use_count = use_count + 1 where token = $1`, token); err != nil {
		return nil, fmt.Errorf("mcp-gateway store: consume invite: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("mcp-gateway store: commit invite: %w", err)
	}
	out.UseCount++
	return &out, nil
}
