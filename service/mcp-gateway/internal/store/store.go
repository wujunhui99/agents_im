// Package store owns the two Postgres reads/writes the stateless MCP gateway
// needs: the tools/call audit table and access-token revocation lookups.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// ToolCallRecord is one mcp_tool_calls row.
type ToolCallRecord struct {
	AccountID  string
	ClientID   string
	Tool       string
	Scope      string
	ArgsDigest string
	Status     string
	ErrorCode  string
	DurationMS int64
	TraceID    string
}

// Audit statuses (mirrors the migration CHECK constraint).
const (
	StatusOK          = "ok"
	StatusError       = "error"
	StatusDenied      = "denied"
	StatusRateLimited = "rate_limited"
)

// Postgres implements auth.RevocationChecker plus the audit recorder.
type Postgres struct {
	db *sql.DB
}

// NewPostgres opens the gateway store.
func NewPostgres(dsn string) (*Postgres, error) {
	if dsn == "" {
		return nil, errors.New("mcp-gateway store: DataSource is required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("mcp-gateway store: open postgres: %w", err)
	}
	return &Postgres{db: db}, nil
}

// Close releases the database handle.
func (p *Postgres) Close() error {
	if p == nil || p.db == nil {
		return nil
	}
	return p.db.Close()
}

// Ping checks database connectivity for the readiness probe.
func (p *Postgres) Ping(ctx context.Context) error {
	return p.db.PingContext(ctx)
}

// RecordToolCall inserts one audit row. Callers log (and keep serving) on error:
// a failed audit write must not lose the Agent's message.
func (p *Postgres) RecordToolCall(ctx context.Context, record ToolCallRecord) error {
	_, err := p.db.ExecContext(ctx, `
insert into mcp_tool_calls
  (account_id, client_id, tool, scope, args_digest, status, error_code, duration_ms, trace_id)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		record.AccountID, record.ClientID, record.Tool, record.Scope, record.ArgsDigest,
		record.Status, record.ErrorCode, record.DurationMS, record.TraceID)
	if err != nil {
		return fmt.Errorf("mcp-gateway store: record tool call: %w", err)
	}
	return nil
}

// IsAccessTokenActive reports whether the token hash is a live access token
// whose owned Agent is not suspended by an account subscription downgrade.
func (p *Postgres) IsAccessTokenActive(ctx context.Context, tokenHash string) (bool, error) {
	var active bool
	if err := p.db.QueryRowContext(ctx, `
select exists (
  select 1 from oauth_tokens
  where token_hash = $1 and token_type = 'access' and revoked_at is null and expires_at > now()
    and not exists (
      select 1 from agent_owners o
      where o.agent_account_id = oauth_tokens.account_id and o.suspended_at is not null
    )
)`, tokenHash).Scan(&active); err != nil {
		return false, fmt.Errorf("mcp-gateway store: check token revocation: %w", err)
	}
	return active, nil
}
