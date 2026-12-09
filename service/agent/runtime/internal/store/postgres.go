// Package postgres is the runtime persistence adapter. It reads the existing
// IM tables (accounts/profiles/messages/agent_profiles) and owns the two new
// runtime tables (agent_runs/agent_conversation_state from migration 041).
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/agent"
)

// Store implements agent's persistence port over PostgreSQL.
type Store struct {
	pool *pgxpool.Pool
}

// New opens the pool.
func New(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("agent-runtime store: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("agent-runtime store: ping: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases the pool.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Ping checks the database.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("agent-runtime store: not configured")
	}
	return s.pool.Ping(ctx)
}

// Agent loads the internal Agent profile.
func (s *Store) Agent(ctx context.Context, accountID string) (agent.AgentProfile, error) {
	var profile agent.AgentProfile
	err := s.pool.QueryRow(ctx, `
select a.account_id,
       coalesce(a.public_id, ''),
       coalesce(p.display_name, ''),
       coalesce(ap.description, ''),
       coalesce(ap.system_prompt, ''),
       coalesce(ap.model_provider, ''),
       coalesce(ap.model_name, ap.model, ''),
       coalesce(ap.status, 'active')
from accounts a
join profiles p on p.account_id = a.account_id
join agent_profiles ap on ap.account_id = a.account_id
where a.account_id = $1
  and a.account_type = 2
  and ap.agent_kind = 'internal'
`, accountID).Scan(
		&profile.AccountID, &profile.PublicID, &profile.DisplayName, &profile.Description,
		&profile.SystemPrompt, &profile.ModelProvider, &profile.ModelName, &profile.Status,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return agent.AgentProfile{}, fmt.Errorf("agent-runtime store: internal agent %q not found (run cmd/agent-seed and check agent_kind)", accountID)
	}
	if err != nil {
		return agent.AgentProfile{}, fmt.Errorf("agent-runtime store: load agent: %w", err)
	}
	return profile, nil
}

// PendingConversations returns conversations with inbound human messages newer
// than the persisted cursor, oldest activity first.
func (s *Store) PendingConversations(ctx context.Context, agentID string, limit int) ([]agent.PendingConversation, error) {
	if limit <= 0 {
		limit = 8
	}
	rows, err := s.pool.Query(ctx, `
select m.conversation_id,
       coalesce(s.last_seen_seq, 0) as last_seen_seq,
       max(m.seq) as max_seq
from messages m
left join agent_conversation_state s
  on s.agent_account_id = $1 and s.conversation_id = m.conversation_id
where m.receiver_account_id = $1
  and m.conversation_type = 1
  and m.sender_account_id <> $1
  and m.message_origin <> 2
  and m.message_state = 1
  and m.seq > coalesce(s.last_seen_seq, 0)
group by m.conversation_id, s.last_seen_seq
order by max(m.seq) asc
limit $2
`, agentID, limit)
	if err != nil {
		return nil, fmt.Errorf("agent-runtime store: pending conversations: %w", err)
	}
	defer rows.Close()
	out := make([]agent.PendingConversation, 0, limit)
	for rows.Next() {
		var pending agent.PendingConversation
		if err := rows.Scan(&pending.ConversationID, &pending.LastSeenSeq, &pending.MaxSeq); err != nil {
			return nil, fmt.Errorf("agent-runtime store: scan pending conversation: %w", err)
		}
		out = append(out, pending)
	}
	return out, rows.Err()
}

// MessagesAfter loads the inbound window (fromSeq, toSeq].
func (s *Store) MessagesAfter(ctx context.Context, conversationID string, fromSeq, toSeq int64) ([]agent.InboundMessage, error) {
	return s.queryMessages(ctx, `
select m.message_id::text,
       coalesce(m.public_id, ''),
       m.seq,
       m.sender_account_id,
       coalesce(a.public_id, ''),
       coalesce(a.account_type, 1),
       m.content_type,
       coalesce(m.content::text, ''),
       m.message_origin,
       m.created_at
from messages m
left join accounts a on a.account_id = m.sender_account_id
where m.conversation_id = $1
  and m.seq > $2
  and m.seq <= $3
  and m.message_state = 1
order by m.seq asc
`, conversationID, fromSeq, toSeq)
}

// RecentMessages loads at most limit messages with seq <= uptoSeq, oldest first.
func (s *Store) RecentMessages(ctx context.Context, conversationID string, uptoSeq int64, limit int) ([]agent.InboundMessage, error) {
	if limit <= 0 {
		limit = 24
	}
	messages, err := s.queryMessages(ctx, `
select m.message_id::text,
       coalesce(m.public_id, ''),
       m.seq,
       m.sender_account_id,
       coalesce(a.public_id, ''),
       coalesce(a.account_type, 1),
       m.content_type,
       coalesce(m.content::text, ''),
       m.message_origin,
       m.created_at
from messages m
left join accounts a on a.account_id = m.sender_account_id
where m.conversation_id = $1
  and m.seq <= $2
  and m.message_state = 1
order by m.seq desc
limit $3
`, conversationID, uptoSeq, limit)
	if err != nil {
		return nil, err
	}
	// Query is newest-first for the LIMIT; restore chronological order.
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
	return messages, nil
}

func (s *Store) queryMessages(ctx context.Context, query string, args ...any) ([]agent.InboundMessage, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("agent-runtime store: query messages: %w", err)
	}
	defer rows.Close()
	out := make([]agent.InboundMessage, 0)
	for rows.Next() {
		var (
			message     agent.InboundMessage
			contentJSON string
		)
		if err := rows.Scan(
			&message.InternalID, &message.PublicID, &message.Seq, &message.SenderID,
			&message.SenderPublicID, &message.SenderAccountType, &message.ContentType,
			&contentJSON, &message.Origin, &message.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("agent-runtime store: scan message: %w", err)
		}
		message.Text = decodeText(message.ContentType, contentJSON)
		out = append(out, message)
	}
	return out, rows.Err()
}

// decodeText extracts display text from the persisted jsonb body.
//
// Text messages are stored as {"text":"..."}; @-mentions are
// {"text":"...","atUserList":[...]}. Non-text messages become a placeholder so
// the model still sees that something was sent without leaking binary content.
func decodeText(contentType int64, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err == nil && strings.TrimSpace(body.Text) != "" {
		return body.Text
	}
	switch contentType {
	case 2:
		return "[image]"
	case 3:
		return "[file]"
	}
	return raw
}

// AdvanceState moves the inbox cursor forward (never backwards).
func (s *Store) AdvanceState(ctx context.Context, agentID, conversationID string, seq int64) error {
	if seq < 0 {
		seq = 0
	}
	_, err := s.pool.Exec(ctx, `
insert into agent_conversation_state (agent_account_id, conversation_id, last_seen_seq)
values ($1, $2, $3)
on conflict (agent_account_id, conversation_id) do update
set last_seen_seq = greatest(agent_conversation_state.last_seen_seq, excluded.last_seen_seq),
    updated_at = now()
`, agentID, conversationID, seq)
	if err != nil {
		return fmt.Errorf("agent-runtime store: advance state: %w", err)
	}
	return nil
}

// CreateRun inserts a run; false means the idempotency key already exists.
func (s *Store) CreateRun(ctx context.Context, run agent.Run) (bool, error) {
	var runID string
	err := s.pool.QueryRow(ctx, `
insert into agent_runs (
  run_id, agent_account_id, conversation_id, trigger_message_id,
  idempotency_key, status, model
) values ($1, $2, $3, $4, $5, $6, $7)
on conflict (idempotency_key) do nothing
returning run_id
`, run.RunID, run.AgentAccountID, run.ConversationID, run.TriggerMessageID,
		run.IdempotencyKey, agent.RunStatusPending, run.Model).Scan(&runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("agent-runtime store: create run: %w", err)
	}
	return true, nil
}

// GetRunByIdempotencyKey loads a run by its idempotency key.
func (s *Store) GetRunByIdempotencyKey(ctx context.Context, key string) (agent.Run, error) {
	var run agent.Run
	err := s.pool.QueryRow(ctx, `
select run_id, agent_account_id, conversation_id, trigger_message_id, idempotency_key,
       status, provider, model, prompt_tokens, completion_tokens, cached_tokens,
       credit_reserved, credit_charged, reply_message_id, error, created_at, updated_at
from agent_runs
where idempotency_key = $1
`, key).Scan(
		&run.RunID, &run.AgentAccountID, &run.ConversationID, &run.TriggerMessageID, &run.IdempotencyKey,
		&run.Status, &run.Provider, &run.Model, &run.PromptTokens, &run.CompletionTokens, &run.CachedTokens,
		&run.CreditReserved, &run.CreditCharged, &run.ReplyMessageID, &run.Error, &run.CreatedAt, &run.UpdatedAt,
	)
	if err != nil {
		return agent.Run{}, fmt.Errorf("agent-runtime store: load run: %w", err)
	}
	return run, nil
}

// MarkRunRunning records the attempted provider/model and reservation before
// the provider call, so failed calls are still attributable in token stats.
func (s *Store) MarkRunRunning(ctx context.Context, runID, provider, model string, reserved int64) error {
	_, err := s.pool.Exec(ctx, `
update agent_runs
set status = 'running',
    provider = $2,
    model = $3,
    credit_reserved = $4,
    started_at = coalesce(started_at, now()),
    updated_at = now()
where run_id = $1
`, runID, provider, model, reserved)
	if err != nil {
		return fmt.Errorf("agent-runtime store: mark run running: %w", err)
	}
	return nil
}

// MarkRunSucceeded records the serving provider, unified token usage (including
// cached prompt tokens), final charge and the reply id.
func (s *Store) MarkRunSucceeded(ctx context.Context, runID, provider string, promptTokens, completionTokens, cachedTokens int, charged int64, replyMessageID string) error {
	_, err := s.pool.Exec(ctx, `
update agent_runs
set status = 'succeeded',
    provider = $2,
    prompt_tokens = $3,
    completion_tokens = $4,
    cached_tokens = $5,
    credit_charged = $6,
    reply_message_id = $7,
    error = '',
    finished_at = now(),
    updated_at = now()
where run_id = $1
`, runID, provider, promptTokens, completionTokens, cachedTokens, charged, replyMessageID)
	if err != nil {
		return fmt.Errorf("agent-runtime store: mark run succeeded: %w", err)
	}
	return nil
}

// MarkRunFailed records a visible failure.
func (s *Store) MarkRunFailed(ctx context.Context, runID, errorText string) error {
	if len(errorText) > 2000 {
		errorText = errorText[:2000]
	}
	_, err := s.pool.Exec(ctx, `
update agent_runs
set status = 'failed',
    error = $2,
    finished_at = now(),
    updated_at = now()
where run_id = $1
`, runID, errorText)
	if err != nil {
		return fmt.Errorf("agent-runtime store: mark run failed: %w", err)
	}
	return nil
}

// StaleRuns returns pending/running runs older than the cutoff.
func (s *Store) StaleRuns(ctx context.Context, olderThan time.Time) ([]agent.Run, error) {
	rows, err := s.pool.Query(ctx, `
select run_id, agent_account_id, conversation_id, trigger_message_id, idempotency_key,
       status, provider, model, prompt_tokens, completion_tokens, cached_tokens,
       credit_reserved, credit_charged, reply_message_id, error, created_at, updated_at
from agent_runs
where status in ('pending', 'running') and updated_at < $1
order by created_at asc
limit 50
`, olderThan)
	if err != nil {
		return nil, fmt.Errorf("agent-runtime store: stale runs: %w", err)
	}
	defer rows.Close()
	out := make([]agent.Run, 0)
	for rows.Next() {
		var run agent.Run
		if err := rows.Scan(
			&run.RunID, &run.AgentAccountID, &run.ConversationID, &run.TriggerMessageID, &run.IdempotencyKey,
			&run.Status, &run.Provider, &run.Model, &run.PromptTokens, &run.CompletionTokens, &run.CachedTokens,
			&run.CreditReserved, &run.CreditCharged, &run.ReplyMessageID, &run.Error, &run.CreatedAt, &run.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

// CreditOwner resolves the message sender into a credit (owner_type, owner_id).
func (s *Store) CreditOwner(ctx context.Context, senderAccountID string) (string, string, error) {
	var accountType int64
	var publicID string
	err := s.pool.QueryRow(ctx, `
select account_type, coalesce(public_id, '') from accounts where account_id = $1
`, senderAccountID).Scan(&accountType, &publicID)
	if err != nil {
		return "", "", fmt.Errorf("agent-runtime store: load sender: %w", err)
	}
	if accountType == 2 {
		return "agent", publicID, nil
	}
	return "user", publicID, nil
}

// ResolveHumanTarget resolves one explicit human public/internal id for an
// Agent-initiated friend request. Agent targets are rejected: this endpoint must
// never create an Agent-to-Agent relationship.
func (s *Store) ResolveHumanTarget(ctx context.Context, ref string) (internalID, publicID string, err error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", "", fmt.Errorf("agent-runtime store: target is required")
	}
	err = s.pool.QueryRow(ctx, `
select account_id, coalesce(public_id, '')
from accounts
where (account_id = $1 or public_id = $1) and account_type <> 2
limit 1
`, ref).Scan(&internalID, &publicID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", fmt.Errorf("agent-runtime store: human target %q not found", ref)
	}
	if err != nil {
		return "", "", fmt.Errorf("agent-runtime store: resolve human target: %w", err)
	}
	return internalID, publicID, nil
}

// RunTriggerSender finds the account that triggered a stale run.
func (s *Store) RunTriggerSender(ctx context.Context, triggerMessageID string) (string, error) {
	var senderID string
	err := s.pool.QueryRow(ctx, `
select sender_account_id from messages where message_id = $1::bigint
`, triggerMessageID).Scan(&senderID)
	if err != nil {
		return "", fmt.Errorf("agent-runtime store: load trigger sender: %w", err)
	}
	return senderID, nil
}

// HasReplyForRun reports whether a reply was already persisted for the run; a
// stale recovery must not refund a run whose reply reached the IM pipeline.
func (s *Store) HasReplyForRun(ctx context.Context, runID string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
select exists(select 1 from messages where agent_run_id = $1)
`, runID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("agent-runtime store: check reply for run: %w", err)
	}
	return exists, nil
}
