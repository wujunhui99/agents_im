// Package store is the PostgreSQL adapter for the mailbox service. All SQL is
// parameterized and fully qualifies the dedicated mail schema, so the service
// never depends on search_path or shares tables with other bounded contexts.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

const (
	maxPoolConns = 10
	minPoolConns = 2
)

// PostgresStore implements service.Store with pgx v5.
type PostgresStore struct {
	pool *pgxpool.Pool
}

var _ service.Store = (*PostgresStore)(nil)

// NewPostgresStore opens a bounded connection pool and verifies connectivity.
// DSN parse errors are intentionally not wrapped: pgx can echo a malformed DSN,
// which may contain a password. The caller only sees a generic message.
func NewPostgresStore(ctx context.Context, dsn string) (*PostgresStore, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, errors.New("mailbox: DATABASE_URL is empty")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("mailbox: DATABASE_URL is not a valid PostgreSQL DSN")
	}
	cfg.MaxConns = maxPoolConns
	cfg.MinConns = minPoolConns
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 30 * time.Minute
	cfg.HealthCheckPeriod = time.Minute
	if cfg.ConnConfig.RuntimeParams["application_name"] == "" {
		cfg.ConnConfig.RuntimeParams["application_name"] = "mailbox"
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("mailbox: open postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("mailbox: ping postgres: %w", err)
	}
	return &PostgresStore{pool: pool}, nil
}

// Close releases all pooled connections.
func (s *PostgresStore) Close() {
	if s == nil || s.pool == nil {
		return
	}
	s.pool.Close()
}

// Ping checks database connectivity.
func (s *PostgresStore) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("mailbox: store is not configured")
	}
	return s.pool.Ping(ctx)
}

const mailboxColumns = `id, agent_id, address, prefix, domain, created_at`

func scanMailbox(row pgx.Row) (service.Mailbox, error) {
	var mailbox service.Mailbox
	err := row.Scan(
		&mailbox.ID,
		&mailbox.AgentID,
		&mailbox.Address,
		&mailbox.Prefix,
		&mailbox.Domain,
		&mailbox.CreatedAt,
	)
	return mailbox, err
}

// GetMailboxByAgent returns the single mailbox owned by agentID.
func (s *PostgresStore) GetMailboxByAgent(ctx context.Context, agentID string) (service.Mailbox, bool, error) {
	mailbox, err := scanMailbox(s.pool.QueryRow(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where agent_id = $1`, agentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("query mailbox by agent: %w", err)
	}
	return mailbox, true, nil
}

// InsertMailbox inserts a new mailbox. inserted=false means one of the unique
// constraints (agent_id or address) rejected the insert; the service resolves
// that race by reading the Agent's mailbox again.
func (s *PostgresStore) InsertMailbox(ctx context.Context, mailbox service.Mailbox) (service.Mailbox, bool, error) {
	created, err := scanMailbox(s.pool.QueryRow(ctx, `
insert into mail.mailboxes (agent_id, address, prefix, domain)
values ($1, $2, $3, $4)
on conflict do nothing
returning `+mailboxColumns, mailbox.AgentID, mailbox.Address, mailbox.Prefix, mailbox.Domain))
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Mailbox{}, false, nil
	}
	if err != nil {
		return service.Mailbox{}, false, fmt.Errorf("insert mailbox: %w", err)
	}
	return created, true, nil
}

// MailboxesByAddresses resolves already-normalized addresses to claimed
// mailboxes. Missing addresses are simply absent from the result map.
func (s *PostgresStore) MailboxesByAddresses(ctx context.Context, addresses []string) (map[string]service.Mailbox, error) {
	result := make(map[string]service.Mailbox, len(addresses))
	if len(addresses) == 0 {
		return result, nil
	}
	rows, err := s.pool.Query(ctx, `
select `+mailboxColumns+`
from mail.mailboxes
where address = any($1::text[])`, addresses)
	if err != nil {
		return nil, fmt.Errorf("query mailboxes by address: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		mailbox, err := scanMailbox(rows)
		if err != nil {
			return nil, fmt.Errorf("scan mailbox by address: %w", err)
		}
		result[mailbox.Address] = mailbox
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate mailboxes by address: %w", err)
	}
	return result, nil
}

// InsertInboundMessages stores the same raw MIME message once per mailbox in a
// single transaction. Each row gets its own id, mail_seq and read state.
func (s *PostgresStore) InsertInboundMessages(ctx context.Context, mailboxIDs []uuid.UUID, message service.InboundMessage) error {
	if len(mailboxIDs) == 0 {
		return nil
	}
	to := message.To
	if to == nil {
		to = []string{}
	}
	cc := message.Cc
	if cc == nil {
		cc = []string{}
	}
	headers := message.Headers
	if headers == nil {
		headers = map[string][]string{}
	}
	attachments := message.Attachments
	if attachments == nil {
		attachments = []service.Attachment{}
	}
	toJSON, err := json.Marshal(to)
	if err != nil {
		return fmt.Errorf("encode to addresses: %w", err)
	}
	ccJSON, err := json.Marshal(cc)
	if err != nil {
		return fmt.Errorf("encode cc addresses: %w", err)
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		return fmt.Errorf("encode headers: %w", err)
	}
	attachmentsJSON, err := json.Marshal(attachments)
	if err != nil {
		return fmt.Errorf("encode attachments: %w", err)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin inbound transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, mailboxID := range mailboxIDs {
		if _, err := tx.Exec(ctx, `
insert into mail.mail_messages (
  mailbox_id, direction, message_id_header, from_address, from_name,
  to_addresses, cc_addresses, subject, text_body, html_body, snippet,
  headers, attachments, raw_mime, raw_size_bytes
)
values (
  $1, 'inbound', nullif($2, ''), nullif($3, ''), nullif($4, ''),
  $5::jsonb, $6::jsonb, $7, $8, $9, $10,
  $11::jsonb, $12::jsonb, $13, $14
)`,
			mailboxID,
			message.MessageIDHeader,
			message.FromAddress,
			message.FromName,
			string(toJSON),
			string(ccJSON),
			message.Subject,
			message.TextBody,
			message.HTMLBody,
			message.Snippet,
			string(headersJSON),
			string(attachmentsJSON),
			message.Raw,
			len(message.Raw),
		); err != nil {
			return fmt.Errorf("insert inbound message: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit inbound transaction: %w", err)
	}
	return nil
}

// ListMessages returns at most limit newest-first rows and reports whether an
// older row exists. The caller resolves mailboxID from the authenticated Agent,
// so the WHERE clause cannot cross mailbox boundaries.
func (s *PostgresStore) ListMessages(ctx context.Context, mailboxID uuid.UUID, beforeSeq int64, limit int, unreadOnly bool) ([]service.InboxMessage, bool, error) {
	rows, err := s.pool.Query(ctx, `
select id, mail_seq,
       coalesce(from_address, ''), coalesce(from_name, ''),
       to_addresses, subject, snippet, received_at, read_at,
       jsonb_array_length(attachments) > 0
from mail.mail_messages
where mailbox_id = $1
  and ($2::bigint = 0 or mail_seq < $2::bigint)
  and ($3::boolean = false or read_at is null)
order by mail_seq desc
limit $4`, mailboxID, beforeSeq, unreadOnly, limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("query inbox: %w", err)
	}
	defer rows.Close()

	items := make([]service.InboxMessage, 0, limit)
	for rows.Next() {
		var item service.InboxMessage
		var toJSON []byte
		if err := rows.Scan(
			&item.ID,
			&item.Seq,
			&item.FromAddress,
			&item.FromName,
			&toJSON,
			&item.Subject,
			&item.Snippet,
			&item.ReceivedAt,
			&item.ReadAt,
			&item.HasAttachments,
		); err != nil {
			return nil, false, fmt.Errorf("scan inbox row: %w", err)
		}
		if err := json.Unmarshal(toJSON, &item.To); err != nil {
			return nil, false, fmt.Errorf("decode inbox to addresses: %w", err)
		}
		if item.To == nil {
			item.To = []string{}
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate inbox rows: %w", err)
	}
	if len(items) > limit {
		return items[:limit], true, nil
	}
	return items, false, nil
}

// MarkReadAndGet marks one message read and returns its full content. The
// mailbox_id predicate is the ownership check: an id from another mailbox is
// indistinguishable from an unknown id (found=false).
func (s *PostgresStore) MarkReadAndGet(ctx context.Context, mailboxID, messageID uuid.UUID) (service.Message, bool, error) {
	var message service.Message
	var toJSON, ccJSON, attachmentsJSON []byte
	err := s.pool.QueryRow(ctx, `
update mail.mail_messages
set read_at = coalesce(read_at, now())
where mailbox_id = $1 and id = $2
returning id, coalesce(from_address, ''), coalesce(from_name, ''),
          to_addresses, cc_addresses, subject, text_body, html_body,
          attachments, received_at, read_at`, mailboxID, messageID).Scan(
		&message.ID,
		&message.FromAddress,
		&message.FromName,
		&toJSON,
		&ccJSON,
		&message.Subject,
		&message.TextBody,
		&message.HTMLBody,
		&attachmentsJSON,
		&message.ReceivedAt,
		&message.ReadAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Message{}, false, nil
	}
	if err != nil {
		return service.Message{}, false, fmt.Errorf("mark message read: %w", err)
	}
	if err := json.Unmarshal(toJSON, &message.To); err != nil {
		return service.Message{}, false, fmt.Errorf("decode message to addresses: %w", err)
	}
	if err := json.Unmarshal(ccJSON, &message.Cc); err != nil {
		return service.Message{}, false, fmt.Errorf("decode message cc addresses: %w", err)
	}
	if err := json.Unmarshal(attachmentsJSON, &message.Attachments); err != nil {
		return service.Message{}, false, fmt.Errorf("decode message attachments: %w", err)
	}
	if message.To == nil {
		message.To = []string{}
	}
	if message.Cc == nil {
		message.Cc = []string{}
	}
	if message.Attachments == nil {
		message.Attachments = []service.Attachment{}
	}
	return message, true, nil
}
