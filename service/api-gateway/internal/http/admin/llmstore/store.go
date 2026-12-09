// Package llmstore persists Admin-managed LLM provider metadata and aggregates
// token statistics from agent_runs.
//
// Security contract:
//   - no API key ever reaches this package: the caller writes the key to a
//     per-provider Kubernetes Secret and passes only secret_name/key_last4;
//   - every query is parameterized; the only interpolated fragment is a
//     whitelisted GROUP BY column.
package llmstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Provider is one llm_providers row. It contains no key material.
type Provider struct {
	ID          string
	DisplayName string
	BaseURL     string
	Model       string
	Enabled     bool
	IsDefault   bool
	SecretName  string
	KeyLast4    string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// StatsFilter scopes a token-statistics aggregation.
type StatsFilter struct {
	From    time.Time
	To      time.Time
	GroupBy string // provider | model | agent
	// Optional equality filters (empty = no filter).
	Provider string
	Model    string
	Agent    string
}

// StatsBucket is one aggregation row (or the totals row when GroupKey is empty
// and Totals is true). Credits is a decimal string with 4 fraction digits.
type StatsBucket struct {
	GroupKey         string
	Calls            int64
	Succeeded        int64
	Failed           int64
	Pending          int64
	PromptTokens     int64
	CompletionTokens int64
	CachedTokens     int64
	TotalTokens      int64
	Credits          string
}

// Stats is the full aggregation result.
type Stats struct {
	Buckets []StatsBucket
	Totals  StatsBucket
}

// Store is the PostgreSQL-backed llm store.
type Store struct {
	pool *pgxpool.Pool
}

// NewFromEnv opens the store from DATABASE_URL. The API gateway already receives
// the same DSN as the other services; an absent DSN leaves the admin LLM feature
// unavailable rather than failing gateway startup.
func NewFromEnv(ctx context.Context) (*Store, error) {
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("AGENTS_IM_DATABASE_URL"))
	}
	if dsn == "" {
		return nil, errors.New("llmstore: DATABASE_URL is not set")
	}
	return New(ctx, dsn)
}

// New opens a pool against dsn.
func New(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("llmstore: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("llmstore: ping: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases the pool.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// List returns every provider ordered by default first, then id.
func (s *Store) List(ctx context.Context) ([]Provider, error) {
	rows, err := s.pool.Query(ctx, providerSelect+`
order by is_default desc, updated_at desc, id asc
`)
	if err != nil {
		return nil, fmt.Errorf("llmstore: list providers: %w", err)
	}
	defer rows.Close()
	out := make([]Provider, 0)
	for rows.Next() {
		provider, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, provider)
	}
	return out, rows.Err()
}

const providerSelect = `
select id, display_name, base_url, model, enabled, is_default,
       secret_name, key_last4, created_at, updated_at
from llm_providers
`

// Get loads one provider.
func (s *Store) Get(ctx context.Context, id string) (Provider, bool, error) {
	row := s.pool.QueryRow(ctx, providerSelect+` where id = $1`, strings.TrimSpace(id))
	provider, err := scanProvider(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Provider{}, false, nil
	}
	if err != nil {
		return Provider{}, false, err
	}
	return provider, true, nil
}

// Save upserts a provider. When p.IsDefault is true every other provider is
// demoted in the same transaction, and a disabled provider can never be the
// default.
func (s *Store) Save(ctx context.Context, p Provider) (Provider, error) {
	if !p.Enabled {
		p.IsDefault = false
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Provider{}, fmt.Errorf("llmstore: begin save provider: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if p.IsDefault {
		if _, err := tx.Exec(ctx, `update llm_providers set is_default = false, updated_at = now() where is_default and id <> $1`, p.ID); err != nil {
			return Provider{}, fmt.Errorf("llmstore: clear default provider: %w", err)
		}
	}
	var saved Provider
	err = tx.QueryRow(ctx, `
insert into llm_providers (
  id, display_name, base_url, model, enabled, is_default, secret_name, key_last4
) values ($1, $2, $3, $4, $5, $6, $7, $8)
on conflict (id) do update set
  display_name = excluded.display_name,
  base_url = excluded.base_url,
  model = excluded.model,
  enabled = excluded.enabled,
  is_default = excluded.is_default,
  secret_name = excluded.secret_name,
  key_last4 = excluded.key_last4,
  updated_at = now()
returning id, display_name, base_url, model, enabled, is_default,
          secret_name, key_last4, created_at, updated_at
`, p.ID, p.DisplayName, p.BaseURL, p.Model, p.Enabled, p.IsDefault, p.SecretName, p.KeyLast4).Scan(
		&saved.ID, &saved.DisplayName, &saved.BaseURL, &saved.Model, &saved.Enabled, &saved.IsDefault,
		&saved.SecretName, &saved.KeyLast4, &saved.CreatedAt, &saved.UpdatedAt,
	)
	if err != nil {
		return Provider{}, fmt.Errorf("llmstore: save provider: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Provider{}, fmt.Errorf("llmstore: commit provider: %w", err)
	}
	return saved, nil
}

// SetInternalAgentsModel makes every internal Agent use the Admin-selected
// provider/model. The Eino engine reads the per-agent profile, so updating only
// the runtime ConfigMap leaves stale routing behind. Internal Agents are the
// only ones whose model is platform-managed; external Agents are untouched.
func (s *Store) SetInternalAgentsModel(ctx context.Context, provider, model string) error {
	if strings.TrimSpace(provider) == "" {
		provider = "mock"
	}
	if strings.TrimSpace(model) == "" {
		model = "mock-chat"
	}
	if _, err := s.pool.Exec(ctx, `
update agent_profiles
set model_provider = $1, model_name = $2, updated_at = now()
where agent_kind = 'internal'
`, strings.TrimSpace(provider), strings.TrimSpace(model)); err != nil {
		return fmt.Errorf("llmstore: update internal agent model: %w", err)
	}
	return nil
}

// Active returns the provider the runtime should apply: the enabled default, or
// (when no default is marked) the oldest enabled provider. nil means no enabled
// provider.
func (s *Store) Active(ctx context.Context) (*Provider, error) {
	row := s.pool.QueryRow(ctx, providerSelect+`
where enabled
order by is_default desc, updated_at asc, id asc
limit 1
`)
	provider, err := scanProvider(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &provider, nil
}

// Stats aggregates agent_runs in [From, To). GroupBy is whitelisted by the
// caller and validated here as a second line of defence.
func (s *Store) Stats(ctx context.Context, filter StatsFilter) (Stats, error) {
	groupExpr, err := groupExpression(filter.GroupBy)
	if err != nil {
		return Stats{}, err
	}
	rowsSQL := fmt.Sprintf(`
select %s as group_key,
       count(*)::bigint,
       count(*) filter (where status = 'succeeded')::bigint,
       count(*) filter (where status in ('failed', 'refunded'))::bigint,
       count(*) filter (where status in ('pending', 'running'))::bigint,
       coalesce(sum(prompt_tokens), 0)::bigint,
       coalesce(sum(completion_tokens), 0)::bigint,
       coalesce(sum(cached_tokens), 0)::bigint,
       coalesce(sum(prompt_tokens + completion_tokens), 0)::bigint,
       -- credit_charged is stored in 1/10000 credit units; Admin exposes credits.
       round(coalesce(sum(credit_charged), 0) / 10000.0, 4)::text
from agent_runs
where created_at >= $1 and created_at < $2
  and ($3 = '' or provider = $3)
  and ($4 = '' or model = $4)
  and ($5 = '' or agent_account_id = $5)
group by 1
order by 1 asc
`, groupExpr)
	rows, err := s.pool.Query(ctx, rowsSQL, filter.From, filter.To, strings.TrimSpace(filter.Provider), strings.TrimSpace(filter.Model), strings.TrimSpace(filter.Agent))
	if err != nil {
		return Stats{}, fmt.Errorf("llmstore: token stats: %w", err)
	}
	defer rows.Close()
	result := Stats{Buckets: make([]StatsBucket, 0)}
	for rows.Next() {
		bucket, err := scanBucket(rows)
		if err != nil {
			return Stats{}, err
		}
		result.Buckets = append(result.Buckets, bucket)
	}
	if err := rows.Err(); err != nil {
		return Stats{}, fmt.Errorf("llmstore: token stats rows: %w", err)
	}

	totalsSQL := `
select count(*)::bigint,
       count(*) filter (where status = 'succeeded')::bigint,
       count(*) filter (where status in ('failed', 'refunded'))::bigint,
       count(*) filter (where status in ('pending', 'running'))::bigint,
       coalesce(sum(prompt_tokens), 0)::bigint,
       coalesce(sum(completion_tokens), 0)::bigint,
       coalesce(sum(cached_tokens), 0)::bigint,
       coalesce(sum(prompt_tokens + completion_tokens), 0)::bigint,
       -- credit_charged is stored in 1/10000 credit units; Admin exposes credits.
       round(coalesce(sum(credit_charged), 0) / 10000.0, 4)::text
from agent_runs
where created_at >= $1 and created_at < $2
  and ($3 = '' or provider = $3)
  and ($4 = '' or model = $4)
  and ($5 = '' or agent_account_id = $5)
`
	totals := StatsBucket{}
	err = s.pool.QueryRow(ctx, totalsSQL, filter.From, filter.To, strings.TrimSpace(filter.Provider), strings.TrimSpace(filter.Model), strings.TrimSpace(filter.Agent)).Scan(
		&totals.Calls, &totals.Succeeded, &totals.Failed, &totals.Pending,
		&totals.PromptTokens, &totals.CompletionTokens, &totals.CachedTokens, &totals.TotalTokens, &totals.Credits,
	)
	if err != nil {
		return Stats{}, fmt.Errorf("llmstore: token stats totals: %w", err)
	}
	result.Totals = totals
	return result, nil
}

// groupExpression maps the public group_by value to a fixed, whitelisted column.
// It never interpolates user input.
func groupExpression(groupBy string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(groupBy)) {
	case "", "provider":
		return "provider", nil
	case "model":
		return "model", nil
	case "agent":
		return "agent_account_id", nil
	default:
		return "", fmt.Errorf("llmstore: unsupported group_by %q (want provider|model|agent)", groupBy)
	}
}

func scanProvider(row pgx.Row) (Provider, error) {
	var provider Provider
	err := row.Scan(
		&provider.ID, &provider.DisplayName, &provider.BaseURL, &provider.Model,
		&provider.Enabled, &provider.IsDefault, &provider.SecretName, &provider.KeyLast4,
		&provider.CreatedAt, &provider.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Provider{}, pgx.ErrNoRows
		}
		return Provider{}, fmt.Errorf("llmstore: scan provider: %w", err)
	}
	return provider, nil
}

func scanBucket(rows pgx.Rows) (StatsBucket, error) {
	var bucket StatsBucket
	err := rows.Scan(
		&bucket.GroupKey, &bucket.Calls, &bucket.Succeeded, &bucket.Failed, &bucket.Pending,
		&bucket.PromptTokens, &bucket.CompletionTokens, &bucket.CachedTokens, &bucket.TotalTokens, &bucket.Credits,
	)
	if err != nil {
		return StatsBucket{}, fmt.Errorf("llmstore: scan token stats: %w", err)
	}
	return bucket, nil
}
