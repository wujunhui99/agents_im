// Package publicidpg is the transitional read model that lets a service map an
// external public_id back to its internal key (and the other way around).
//
// Why a shared package: the deployment shares one PostgreSQL database across
// the identity/social/messages/media services, and issue #704's 180-day
// compatibility window requires every RPC to accept both the new public id and
// the legacy numeric id. The owning service resolves its own table directly; a
// service that needs a *foreign* entity (messages rendering sender/receiver,
// groups rendering member accounts, ...) uses this directory instead of copying
// a query per call site.
//
// This is deliberately a read-only projection of the public_id columns added by
// migrations 031 (accounts/groups/messages/media) and 033 (organizations); it
// never writes. The architecture follow-up is to
// replace it with a public-id lookup RPC once every domain exposes one, at which
// point this package can be retired without changing call sites' semantics.
package publicidpg

import (
	"context"
	"errors"
	"strings"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// ErrNotFound is the sentinel returned by the single-entity resolvers when the
// reference does not exist. It aliases sqlx.ErrNotFound so callers outside this
// package do not need to import the storage driver.
var ErrNotFound = sqlx.ErrNotFound

// Resolved is one entity reference in both representations.
type Resolved struct {
	// Internal is the value stored in the owning table (decimal snowflake).
	Internal string
	// Public is the external <prefix>_<22 base62> id.
	Public string
}

// Directory answers internal<->public id lookups against the shared database.
type Directory struct {
	conn sqlx.SqlConn
}

// New builds a Directory over conn. A nil conn is a wiring error: every method
// fails loudly instead of silently returning an empty mapping.
func New(conn sqlx.SqlConn) *Directory {
	return &Directory{conn: conn}
}

func (d *Directory) ready() error {
	if d == nil || d.conn == nil {
		return errors.New("publicid directory is not configured")
	}
	return nil
}

// Account resolves one account reference (public or legacy numeric) to both
// forms. A missing account returns sqlx.ErrNotFound.
func (d *Directory) Account(ctx context.Context, ref string) (Resolved, error) {
	if err := d.ready(); err != nil {
		return Resolved{}, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Resolved{}, sqlx.ErrNotFound
	}
	var row struct {
		Internal string `db:"internal"`
		Public   string `db:"public"`
	}
	err := d.conn.QueryRowCtx(ctx, &row,
		`select account_id as internal, public_id as public from "accounts" where account_id = $1 or public_id = $1 limit 1`, ref)
	if err != nil {
		return Resolved{}, err
	}
	return Resolved{Internal: row.Internal, Public: row.Public}, nil
}

// Accounts resolves a mixed batch of account references. Unknown refs are
// silently skipped (callers compare counts); an empty input returns an empty
// slice without a query.
func (d *Directory) Accounts(ctx context.Context, refs []string) ([]Resolved, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	refs = normalizeRefs(refs)
	if len(refs) == 0 {
		return nil, nil
	}
	var rows []struct {
		Internal string `db:"internal"`
		Public   string `db:"public"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows,
		`select account_id as internal, public_id as public from "accounts" where account_id = any($1::text[]) or public_id = any($1::text[])`, refs); err != nil {
		return nil, err
	}
	out := make([]Resolved, 0, len(rows))
	for _, row := range rows {
		out = append(out, Resolved{Internal: row.Internal, Public: row.Public})
	}
	return out, nil
}

// AccountPublicIDs maps internal account ids to their public ids. Unknown ids
// are absent from the returned map.
func (d *Directory) AccountPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	internalIDs = normalizeRefs(internalIDs)
	if len(internalIDs) == 0 {
		return map[string]string{}, nil
	}
	var rows []struct {
		Internal string `db:"internal"`
		Public   string `db:"public"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows,
		`select account_id as internal, public_id as public from "accounts" where account_id = any($1::text[])`, internalIDs); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Internal] = row.Public
	}
	return out, nil
}

// AccountKinds maps internal account ids to their logical kind ("human" or
// "agent"). Organization member lists use it to show that humans and agents are
// peers; unknown ids are absent from the returned map.
func (d *Directory) AccountKinds(ctx context.Context, internalIDs []string) (map[string]string, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	internalIDs = normalizeRefs(internalIDs)
	if len(internalIDs) == 0 {
		return map[string]string{}, nil
	}
	var rows []struct {
		Internal string `db:"internal"`
		Kind     string `db:"kind"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows,
		`select account_id as internal,
		        case when account_type = 2 then 'agent' else 'human' end as kind
		 from "accounts" where account_id = any($1::text[])`, internalIDs); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Internal] = row.Kind
	}
	return out, nil
}

// Organization resolves one organization reference (org_ public id or legacy
// numeric org_id) to both forms.
func (d *Directory) Organization(ctx context.Context, ref string) (Resolved, error) {
	if err := d.ready(); err != nil {
		return Resolved{}, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Resolved{}, sqlx.ErrNotFound
	}
	var row struct {
		Internal string `db:"internal"`
		Public   string `db:"public"`
	}
	err := d.conn.QueryRowCtx(ctx, &row,
		`select org_id::text as internal, public_id as public from "organizations" where org_id::text = $1 or public_id = $1 limit 1`, ref)
	if err != nil {
		return Resolved{}, err
	}
	return Resolved{Internal: row.Internal, Public: row.Public}, nil
}

// OrganizationMember reports whether accountInternal is an active member of
// organization orgInternal. It is the authorization check for org-owned groups.
func (d *Directory) OrganizationMember(ctx context.Context, orgInternal, accountInternal string) (bool, error) {
	if err := d.ready(); err != nil {
		return false, err
	}
	orgInternal = strings.TrimSpace(orgInternal)
	accountInternal = strings.TrimSpace(accountInternal)
	if orgInternal == "" || accountInternal == "" {
		return false, nil
	}
	var count int64
	if err := d.conn.QueryRowCtx(ctx, &count,
		`select count(*) from "organization_members"
		 where org_id::text = $1 and account_id = $2 and status = 1`, orgInternal, accountInternal); err != nil {
		return false, err
	}
	return count > 0, nil
}

// OrganizationPublicIDs maps internal organization ids (decimal) to their
// public ids.
func (d *Directory) OrganizationPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	internalIDs = normalizeRefs(internalIDs)
	if len(internalIDs) == 0 {
		return map[string]string{}, nil
	}
	var rows []struct {
		Internal string `db:"internal"`
		Public   string `db:"public"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows,
		`select org_id::text as internal, public_id as public from "organizations" where org_id::text = any($1::text[])`, internalIDs); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Internal] = row.Public
	}
	return out, nil
}

// Group resolves one group reference (public or legacy numeric) to both forms.
func (d *Directory) Group(ctx context.Context, ref string) (Resolved, error) {
	if err := d.ready(); err != nil {
		return Resolved{}, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Resolved{}, sqlx.ErrNotFound
	}
	var row struct {
		Internal string `db:"internal"`
		Public   string `db:"public"`
	}
	err := d.conn.QueryRowCtx(ctx, &row,
		`select group_id as internal, public_id as public from "groups" where group_id = $1 or public_id = $1 limit 1`, ref)
	if err != nil {
		return Resolved{}, err
	}
	return Resolved{Internal: row.Internal, Public: row.Public}, nil
}

// GroupPublicIDs maps internal group ids to their public ids.
func (d *Directory) GroupPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	internalIDs = normalizeRefs(internalIDs)
	if len(internalIDs) == 0 {
		return map[string]string{}, nil
	}
	var rows []struct {
		Internal string `db:"internal"`
		Public   string `db:"public"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows,
		`select group_id as internal, public_id as public from "groups" where group_id = any($1::text[])`, internalIDs); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Internal] = row.Public
	}
	return out, nil
}

// Media resolves one media reference (public or legacy numeric) to both forms.
func (d *Directory) Media(ctx context.Context, ref string) (Resolved, error) {
	if err := d.ready(); err != nil {
		return Resolved{}, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Resolved{}, sqlx.ErrNotFound
	}
	var row struct {
		Internal string `db:"internal"`
		Public   string `db:"public"`
	}
	err := d.conn.QueryRowCtx(ctx, &row,
		`select media_id::text as internal, public_id as public from "media_objects" where media_id::text = $1 or public_id = $1 limit 1`, ref)
	if err != nil {
		return Resolved{}, err
	}
	return Resolved{Internal: row.Internal, Public: row.Public}, nil
}

// MediaPublicIDs maps internal media ids to their public ids.
func (d *Directory) MediaPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	internalIDs = normalizeRefs(internalIDs)
	if len(internalIDs) == 0 {
		return map[string]string{}, nil
	}
	var rows []struct {
		Internal string `db:"internal"`
		Public   string `db:"public"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows,
		`select media_id::text as internal, public_id as public from "media_objects" where media_id::text = any($1::text[])`, internalIDs); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Internal] = row.Public
	}
	return out, nil
}

// Message resolves one message reference (public server_msg_id or legacy
// numeric message_id) to both forms.
func (d *Directory) Message(ctx context.Context, ref string) (Resolved, error) {
	if err := d.ready(); err != nil {
		return Resolved{}, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Resolved{}, sqlx.ErrNotFound
	}
	var row struct {
		Internal string `db:"internal"`
		Public   string `db:"public"`
	}
	err := d.conn.QueryRowCtx(ctx, &row,
		`select message_id::text as internal, public_id as public from "messages" where message_id::text = $1 or public_id = $1 limit 1`, ref)
	if err != nil {
		return Resolved{}, err
	}
	return Resolved{Internal: row.Internal, Public: row.Public}, nil
}

// MessagePublicIDs maps internal message ids (decimal) to their public ids.
func (d *Directory) MessagePublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	internalIDs = normalizeRefs(internalIDs)
	if len(internalIDs) == 0 {
		return map[string]string{}, nil
	}
	var rows []struct {
		Internal string `db:"internal"`
		Public   string `db:"public"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows,
		`select message_id::text as internal, public_id as public from "messages" where message_id::text = any($1::text[])`, internalIDs); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Internal] = row.Public
	}
	return out, nil
}

// AgentsShareOwner reports whether refA and refB resolve to two distinct Agent
// accounts with the same explicit human owner (agent_owners, migration 049).
// Same-owner Agents are automatically contacts/friends (issue #737).
func (d *Directory) AgentsShareOwner(ctx context.Context, refA, refB string) (bool, error) {
	if err := d.ready(); err != nil {
		return false, err
	}
	refA = strings.TrimSpace(refA)
	refB = strings.TrimSpace(refB)
	if refA == "" || refB == "" {
		return false, nil
	}
	var shared bool
	if err := d.conn.QueryRowCtx(ctx, &shared, `
select exists (
  select 1
  from "accounts" a
  join "agent_owners" oa on oa.agent_account_id = a.account_id
  join "accounts" b on (b.account_id = $2 or b.public_id = $2) and b.account_type = 2
  join "agent_owners" ob on ob.agent_account_id = b.account_id
  where (a.account_id = $1 or a.public_id = $1)
    and a.account_type = 2
    and a.account_id <> b.account_id
    and oa.owner_account_id = ob.owner_account_id
)`, refA, refB); err != nil {
		return false, err
	}
	return shared, nil
}

// OwnedSiblingAgents returns the internal account ids of every other Agent
// owned by the same human as ref (empty when ref is not an owned Agent).
func (d *Directory) OwnedSiblingAgents(ctx context.Context, ref string) ([]string, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, nil
	}
	var rows []struct {
		Internal string `db:"internal"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows, `
with me as (
  select o.owner_account_id, a.account_id
  from "accounts" a
  join "agent_owners" o on o.agent_account_id = a.account_id
  where (a.account_id = $1 or a.public_id = $1) and a.account_type = 2
  limit 1
)
select o.agent_account_id as internal
from "agent_owners" o
join "accounts" a on a.account_id = o.agent_account_id and a.account_type = 2
join me on me.owner_account_id = o.owner_account_id
where o.agent_account_id <> me.account_id
order by o.created_at asc, o.agent_account_id asc`, ref); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.Internal)
	}
	return out, nil
}

// TrimmedPublicIDs drops empty values and duplicates, preserving order. It is
// useful for callers collecting ids from a page of rows before one lookup.
func TrimmedPublicIDs(values []string) []string {
	return normalizeRefs(values)
}

func normalizeRefs(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}
