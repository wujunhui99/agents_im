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
// This is deliberately a read-only projection of the four public_id columns
// added by migration 031; it never writes. The architecture follow-up is to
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
