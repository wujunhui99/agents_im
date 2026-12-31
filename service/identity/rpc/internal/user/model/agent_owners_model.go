package model

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// OwnedAgentProfile is the read model of one Agent identity joined with its
// explicit human owner (agent_owners), public/agent profile fields and the
// issue #738 editable Agent Card fields.
type OwnedAgentProfile struct {
	AccountID     string
	PublicID      string
	DisplayName   string
	Name          string
	Email         string
	Description   string
	Capabilities  []string
	Model         string
	AvatarMediaID string
	AvatarURL     string
	Visibility    string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	OwnerID       string
	OwnerPublicID string
}

// AgentCardPatch is a partial Agent Card update. Nil fields stay unchanged.
type AgentCardPatch struct {
	DisplayName   *string
	Description   *string
	Capabilities  *[]string
	Model         *string
	AvatarMediaID *int64
	AvatarURL     *string
	Visibility    *string
	Email         *string
}

// AgentOwnerRecord resolves one Agent account and, when owned, its human owner.
type AgentOwnerRecord struct {
	AgentAccountID string
	AgentPublicID  string
	OwnerAccountID string
	OwnerPublicID  string
}

// AgentOwnersModel is the data layer for the explicit human -> Agent ownership
// relation (agent_owners, migration 049) and the editable Agent Card fields.
type AgentOwnersModel interface {
	WithSession(session sqlx.Session) AgentOwnersModel

	// FindOwnerAccount resolves a human account reference (internal id or hum_).
	FindOwnerAccount(ctx context.Context, ref string) (accountID, publicID string, err error)
	// FindAgentOwner resolves an Agent account reference (internal id or agt_)
	// and returns its owner (empty owner fields when ownerless).
	FindAgentOwner(ctx context.Context, ref string) (*AgentOwnerRecord, error)
	// FindAgentProfile reads one Agent profile without requiring an owner.
	FindAgentProfile(ctx context.Context, ref string) (*OwnedAgentProfile, error)
	// GetAgentCards reads raw cards for a batch of Agent references (internal
	// or agt_ public ids). Missing/non-agent refs are skipped.
	GetAgentCards(ctx context.Context, refs []string) ([]*OwnedAgentProfile, error)
	// ListOwnedAgents lists every Agent owned by ownerAccountID.
	ListOwnedAgents(ctx context.Context, ownerAccountID string) ([]*OwnedAgentProfile, error)
	// CountOwnedAgents counts the Agent identities owned by ownerAccountID.
	CountOwnedAgents(ctx context.Context, ownerAccountID string) (int, error)
	// ActivePaidAgentSeats returns the owner's active paid Agent seats at now
	// (agent_owner_entitlements, migration 055). Missing rows contribute zero.
	ActivePaidAgentSeats(ctx context.Context, ownerAccountID string, now time.Time) (int, error)
	// FindOwnedAgent resolves one Agent owned by ownerAccountID.
	FindOwnedAgent(ctx context.Context, ownerAccountID, agentRef string) (*OwnedAgentProfile, error)
	// RenameOwnedAgent updates display_name/name of an Agent owned by owner.
	RenameOwnedAgent(ctx context.Context, ownerAccountID, agentAccountID, displayName string) error
	// UpdateAgentCard applies a partial card update to one Agent. When
	// ownerAccountID is non-empty the Agent must be owned by that human;
	// empty means self-service (already resolved by the caller).
	UpdateAgentCard(ctx context.Context, agentAccountID, ownerAccountID string, patch AgentCardPatch) error
}

type customAgentOwnersModel struct {
	conn sqlx.SqlConn
}

// NewAgentOwnersModel returns the ownership model over conn.
func NewAgentOwnersModel(conn sqlx.SqlConn) AgentOwnersModel {
	return &customAgentOwnersModel{conn: conn}
}

func (m *customAgentOwnersModel) WithSession(session sqlx.Session) AgentOwnersModel {
	return &customAgentOwnersModel{conn: sqlx.NewSqlConnFromSession(session)}
}

func (m *customAgentOwnersModel) FindOwnerAccount(ctx context.Context, ref string) (string, string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", "", ErrNotFound
	}
	var row struct {
		AccountID string `db:"account_id"`
		PublicID  string `db:"public_id"`
	}
	err := m.conn.QueryRowCtx(ctx, &row, `
select account_id, public_id
from accounts
where (account_id = $1 or public_id = $1) and account_type <> 2
limit 1`, ref)
	if err != nil {
		if err == sqlx.ErrNotFound {
			return "", "", ErrNotFound
		}
		return "", "", err
	}
	return row.AccountID, row.PublicID, nil
}

func (m *customAgentOwnersModel) FindAgentOwner(ctx context.Context, ref string) (*AgentOwnerRecord, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, ErrNotFound
	}
	var row struct {
		AgentAccountID string `db:"agent_account_id"`
		AgentPublicID  string `db:"agent_public_id"`
		OwnerAccountID string `db:"owner_account_id"`
		OwnerPublicID  string `db:"owner_public_id"`
	}
	err := m.conn.QueryRowCtx(ctx, &row, `
select a.account_id as agent_account_id,
       a.public_id as agent_public_id,
       coalesce(o.owner_account_id, '') as owner_account_id,
       coalesce(h.public_id, '') as owner_public_id
from accounts a
left join agent_owners o on o.agent_account_id = a.account_id
left join accounts h on h.account_id = o.owner_account_id and h.account_type <> 2
where (a.account_id = $1 or a.public_id = $1) and a.account_type = 2
limit 1`, ref)
	if err != nil {
		if err == sqlx.ErrNotFound {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &AgentOwnerRecord{
		AgentAccountID: row.AgentAccountID,
		AgentPublicID:  row.AgentPublicID,
		OwnerAccountID: row.OwnerAccountID,
		OwnerPublicID:  row.OwnerPublicID,
	}, nil
}

const ownedAgentSelect = `
select a.account_id, a.public_id, coalesce(a.email_normalized, '') as email_normalized,
       coalesce(p.display_name, '') as display_name,
       coalesce(p.name, '') as name,
       coalesce(ap.description, '') as description,
       coalesce(ap.capabilities::text, '[]') as capabilities,
       coalesce(ap.model, '') as model,
       coalesce(p.avatar_media_id::text, '0') as avatar_media_id,
       coalesce(p.avatar_url, '') as avatar_url,
       coalesce(ap.visibility, 'owner_only') as visibility,
       a.created_at, coalesce(p.updated_at, a.updated_at) as updated_at,
       coalesce(o.owner_account_id, '') as owner_account_id, coalesce(h.public_id, '') as owner_public_id
from accounts a
left join agent_owners o on o.agent_account_id = a.account_id
left join accounts h on h.account_id = o.owner_account_id and h.account_type <> 2
left join profiles p on p.account_id = a.account_id
left join agent_profiles ap on ap.account_id = a.account_id
`

type ownedAgentRow struct {
	AccountID     string    `db:"account_id"`
	PublicID      string    `db:"public_id"`
	Email         string    `db:"email_normalized"`
	DisplayName   string    `db:"display_name"`
	Name          string    `db:"name"`
	Description   string    `db:"description"`
	Capabilities  string    `db:"capabilities"`
	Model         string    `db:"model"`
	AvatarMediaID string    `db:"avatar_media_id"`
	AvatarURL     string    `db:"avatar_url"`
	Visibility    string    `db:"visibility"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
	OwnerID       string    `db:"owner_account_id"`
	OwnerPublicID string    `db:"owner_public_id"`
}

func (r ownedAgentRow) toProfile() (*OwnedAgentProfile, error) {
	profile := &OwnedAgentProfile{
		AccountID:     r.AccountID,
		PublicID:      r.PublicID,
		DisplayName:   r.DisplayName,
		Name:          r.Name,
		Email:         r.Email,
		Description:   r.Description,
		Model:         r.Model,
		AvatarMediaID: r.AvatarMediaID,
		AvatarURL:     r.AvatarURL,
		Visibility:    r.Visibility,
		CreatedAt:     r.CreatedAt,
		UpdatedAt:     r.UpdatedAt,
		OwnerID:       r.OwnerID,
		OwnerPublicID: r.OwnerPublicID,
	}
	if profile.AvatarMediaID == "0" {
		profile.AvatarMediaID = ""
	}
	if profile.Visibility == "" {
		profile.Visibility = "owner_only"
	}
	if strings.TrimSpace(r.Capabilities) != "" {
		if err := json.Unmarshal([]byte(r.Capabilities), &profile.Capabilities); err != nil {
			return nil, err
		}
	}
	if profile.Capabilities == nil {
		profile.Capabilities = []string{}
	}
	if profile.DisplayName == "" {
		profile.DisplayName = profile.Name
	}
	return profile, nil
}

func (m *customAgentOwnersModel) ListOwnedAgents(ctx context.Context, ownerAccountID string) ([]*OwnedAgentProfile, error) {
	ownerAccountID = strings.TrimSpace(ownerAccountID)
	if ownerAccountID == "" {
		return nil, nil
	}
	var flat []ownedAgentRow
	if err := m.conn.QueryRowsCtx(ctx, &flat, ownedAgentSelect+`
where a.account_type = 2 and o.owner_account_id = $1
order by o.created_at asc, a.account_id asc`, ownerAccountID); err != nil {
		return nil, err
	}
	out := make([]*OwnedAgentProfile, 0, len(flat))
	for _, row := range flat {
		profile, err := row.toProfile()
		if err != nil {
			return nil, err
		}
		out = append(out, profile)
	}
	return out, nil
}

func (m *customAgentOwnersModel) FindAgentProfile(ctx context.Context, ref string) (*OwnedAgentProfile, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, ErrNotFound
	}
	var flat []ownedAgentRow
	if err := m.conn.QueryRowsCtx(ctx, &flat, ownedAgentSelect+`
where (a.account_id = $1 or a.public_id = $1) and a.account_type = 2
limit 1`, ref); err != nil {
		return nil, err
	}
	if len(flat) == 0 {
		return nil, ErrNotFound
	}
	return flat[0].toProfile()
}

func (m *customAgentOwnersModel) GetAgentCards(ctx context.Context, refs []string) ([]*OwnedAgentProfile, error) {
	normalized := make([]string, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		if _, ok := seen[ref]; ok {
			continue
		}
		seen[ref] = struct{}{}
		normalized = append(normalized, ref)
	}
	if len(normalized) == 0 {
		return nil, nil
	}
	var flat []ownedAgentRow
	if err := m.conn.QueryRowsCtx(ctx, &flat, ownedAgentSelect+`
where a.account_type = 2
  and (a.account_id = any($1::text[]) or a.public_id = any($1::text[]))
order by a.account_id asc`, normalized); err != nil {
		return nil, err
	}
	out := make([]*OwnedAgentProfile, 0, len(flat))
	for _, row := range flat {
		profile, err := row.toProfile()
		if err != nil {
			return nil, err
		}
		out = append(out, profile)
	}
	return out, nil
}

func (m *customAgentOwnersModel) CountOwnedAgents(ctx context.Context, ownerAccountID string) (int, error) {
	ownerAccountID = strings.TrimSpace(ownerAccountID)
	if ownerAccountID == "" {
		return 0, nil
	}
	var count int
	if err := m.conn.QueryRowCtx(ctx, &count, `
select count(*)
from agent_owners o
join accounts a on a.account_id = o.agent_account_id and a.account_type = 2
where o.owner_account_id = $1`, ownerAccountID); err != nil {
		return 0, err
	}
	return count, nil
}

func (m *customAgentOwnersModel) ActivePaidAgentSeats(ctx context.Context, ownerAccountID string, now time.Time) (int, error) {
	ownerAccountID = strings.TrimSpace(ownerAccountID)
	if ownerAccountID == "" {
		return 0, nil
	}
	var seats int
	if err := m.conn.QueryRowCtx(ctx, &seats, `
select coalesce((
  select agent_seats from agent_owner_entitlements
  where owner_account_id = $1 and status = 'active' and starts_at <= $2 and expires_at > $2
), 0)`, ownerAccountID, now); err != nil {
		return 0, err
	}
	return seats, nil
}

func (m *customAgentOwnersModel) FindOwnedAgent(ctx context.Context, ownerAccountID, agentRef string) (*OwnedAgentProfile, error) {
	ownerAccountID = strings.TrimSpace(ownerAccountID)
	agentRef = strings.TrimSpace(agentRef)
	if ownerAccountID == "" || agentRef == "" {
		return nil, ErrNotFound
	}
	var flat []ownedAgentRow
	if err := m.conn.QueryRowsCtx(ctx, &flat, ownedAgentSelect+`
where a.account_type = 2
  and o.owner_account_id = $1
  and (a.account_id = $2 or a.public_id = $2)
limit 1`, ownerAccountID, agentRef); err != nil {
		return nil, err
	}
	if len(flat) == 0 {
		return nil, ErrNotFound
	}
	return flat[0].toProfile()
}

func (m *customAgentOwnersModel) RenameOwnedAgent(ctx context.Context, ownerAccountID, agentAccountID, displayName string) error {
	res, err := m.conn.ExecCtx(ctx, `
update profiles p
set display_name = $3, name = $3, updated_at = now()
where p.account_id = $2
  and exists (
    select 1 from agent_owners o
    join accounts a on a.account_id = o.agent_account_id and a.account_type = 2
    where o.owner_account_id = $1 and o.agent_account_id = $2
  )`, ownerAccountID, agentAccountID, displayName)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateAgentCard applies a partial card update atomically across profiles and
// agent_profiles. ownerAccountID scopes the write to an owned Agent; empty
// means the Agent is editing itself (caller already resolved the Agent ref).
func (m *customAgentOwnersModel) UpdateAgentCard(ctx context.Context, agentAccountID, ownerAccountID string, patch AgentCardPatch) error {
	agentAccountID = strings.TrimSpace(agentAccountID)
	ownerAccountID = strings.TrimSpace(ownerAccountID)
	if agentAccountID == "" {
		return ErrNotFound
	}
	return m.conn.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		conn := sqlx.NewSqlConnFromSession(session)
		var accountID string
		err := conn.QueryRowCtx(ctx, &accountID, `
select a.account_id
from accounts a
left join agent_owners o on o.agent_account_id = a.account_id
where (a.account_id = $1 or a.public_id = $1)
  and a.account_type = 2
  and ($2 = '' or o.owner_account_id = $2)
limit 1`, agentAccountID, ownerAccountID)
		switch err {
		case nil:
		case sqlx.ErrNotFound:
			return ErrNotFound
		default:
			return err
		}

		setters := make([]string, 0, 5)
		args := make([]any, 0, 6)
		add := func(column string, value any) {
			args = append(args, value)
			setters = append(setters, fmt.Sprintf("%s = $%d", column, len(args)))
		}
		if patch.DisplayName != nil {
			add("display_name", *patch.DisplayName)
			add("name", *patch.DisplayName)
		}
		if patch.AvatarMediaID != nil {
			add("avatar_media_id", *patch.AvatarMediaID)
		}
		if patch.AvatarURL != nil {
			add("avatar_url", *patch.AvatarURL)
		}
		if len(setters) > 0 {
			args = append(args, accountID)
			query := fmt.Sprintf("update profiles set %s, updated_at = now() where account_id = $%d returning account_id",
				strings.Join(setters, ", "), len(args))
			var returned string
			err := conn.QueryRowCtx(ctx, &returned, query, args...)
			switch err {
			case nil:
			case sqlx.ErrNotFound:
				return ErrNotFound
			default:
				return err
			}
		}

		if patch.Email != nil {
			res, err := conn.ExecCtx(ctx, `
update accounts
set email_normalized = $2, email_verified_at = null, updated_at = now()
where account_id = $1 and account_type = 2
  and coalesce(email_normalized, '') = ''`, accountID, *patch.Email)
			if err != nil {
				return err
			}
			affected, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if affected == 0 {
				return ErrEmailAlreadySet
			}
		}

		if patch.Description == nil && patch.Capabilities == nil && patch.Model == nil && patch.Visibility == nil {
			return nil
		}
		var (
			description  any
			capabilities any
			model        any
			visibility   any
		)
		if patch.Description != nil {
			description = *patch.Description
		}
		if patch.Capabilities != nil {
			encoded, err := json.Marshal(nonNilStrings(*patch.Capabilities))
			if err != nil {
				return err
			}
			capabilities = string(encoded)
		}
		if patch.Model != nil {
			model = *patch.Model
		}
		if patch.Visibility != nil {
			visibility = *patch.Visibility
		}
		_, err = conn.ExecCtx(ctx, `
insert into agent_profiles (account_id, description, capabilities, model, visibility)
values ($1, coalesce($2::text, ''), coalesce($3::jsonb, '[]'::jsonb), coalesce($4::text, ''), coalesce($5::text, 'owner_only'))
on conflict (account_id) do update
set description = case when $2::text is not null then $2::text else agent_profiles.description end,
    capabilities = case when $3::jsonb is not null then $3::jsonb else agent_profiles.capabilities end,
    model = case when $4::text is not null then $4::text else agent_profiles.model end,
    visibility = case when $5::text is not null then $5::text else agent_profiles.visibility end,
    updated_at = now()`, accountID, description, capabilities, model, visibility)
		return err
	})
}
