-- 044_mailbox.sql — independent mailbox service (service/mailbox).
--
-- Scope: one claimed mailbox per Agent and inbound messages only. This MVP has
-- no outbound/send path, no IMAP, no attachments in object storage and no
-- cross-service foreign keys: mail.mailboxes.agent_id is an opaque public Agent
-- id (agt_...), deliberately not an FK into identity-owned tables.
--
-- Isolation: all objects live in the dedicated "mail" schema. The service uses
-- fully qualified names (mail.mailboxes, mail.mail_messages) and never relies on
-- search_path. This keeps the tables out of the public schema shared by the
-- monolith and other services.
--
-- Idempotency: every DDL statement below is CREATE ... IF NOT EXISTS, so this
-- file can be re-run safely. The migration runner applies the whole file in one
-- transaction (psql -1); any failure rolls the entire migration back.
--
-- Rollback (stop the mailbox service first; only removes objects added here):
--   drop schema if exists mail cascade;
-- The public schema and other services' tables are unaffected.

create schema if not exists mail;

comment on schema mail is
  'Agents IM mailbox bounded context (service/mailbox): claimed mailboxes and inbound mime messages.';

-- ---------------------------------------------------------------------------
-- mail.mailboxes — one mailbox per Agent, one address globally.
-- ---------------------------------------------------------------------------
create table if not exists mail.mailboxes (
  id uuid primary key default gen_random_uuid(),
  agent_id text not null,
  address text not null,
  prefix text not null,
  domain text not null,
  created_at timestamptz not null default now(),
  constraint mailboxes_agent_id_unique unique (agent_id),
  constraint mailboxes_address_unique unique (address),
  constraint mailboxes_agent_id_shape check (
    agent_id ~ '^agt_[A-Za-z0-9_-]{1,64}$'
  ),
  constraint mailboxes_prefix_shape check (
    char_length(prefix) between 3 and 32
    and prefix ~ '^[a-z0-9][a-z0-9._-]*[a-z0-9]$'
    and strpos(prefix, '..') = 0
  ),
  constraint mailboxes_prefix_not_reserved check (
    prefix not in (
      'admin', 'administrator', 'postmaster', 'abuse', 'noreply', 'no-reply',
      'root', 'support', 'mailer-daemon', 'security', 'hostmaster', 'webmaster',
      'www', 'mail', 'system', 'daemon'
    )
  ),
  -- Lowercase-only addresses plus a unique constraint provide a global,
  -- case-insensitive uniqueness guarantee without requiring the citext extension.
  constraint mailboxes_address_lower check (address = lower(address)),
  constraint mailboxes_domain_lower check (domain = lower(domain)),
  constraint mailboxes_address_shape check (address = prefix || '@' || domain)
);

comment on table mail.mailboxes is
  'One claimed inbound mailbox per Agent (agent_id unique) and one owner per address (address unique).';
comment on column mail.mailboxes.agent_id is
  'Opaque public Agent id (agt_...). No FK: identity-owned storage is outside this bounded context.';
comment on column mail.mailboxes.address is
  'Lowercase prefix@domain; globally unique.';
comment on column mail.mailboxes.prefix is
  'Lowercase local part, 3-32 chars; reserved and punctuation rules enforced here and in the service.';
comment on column mail.mailboxes.domain is
  'Mailbox domain at claim time (MAILBOX_DOMAIN, default agtim.xyz).';

-- ---------------------------------------------------------------------------
-- mail.mail_messages — inbound mail only for this MVP; stored once per
-- recipient mailbox. Mailboxes and messages are the only tables this service
-- reads or writes.
-- ---------------------------------------------------------------------------
create table if not exists mail.mail_messages (
  id uuid primary key default gen_random_uuid(),
  mailbox_id uuid not null references mail.mailboxes(id) on delete cascade,
  mail_seq bigserial unique,
  direction text not null default 'inbound',
  message_id_header text,
  from_address text,
  from_name text,
  to_addresses jsonb not null default '[]'::jsonb,
  cc_addresses jsonb not null default '[]'::jsonb,
  subject text not null default '',
  text_body text not null default '',
  html_body text not null default '',
  snippet text not null default '',
  headers jsonb not null default '{}'::jsonb,
  attachments jsonb not null default '[]'::jsonb,
  raw_mime bytea,
  raw_size_bytes integer not null default 0,
  received_at timestamptz not null default now(),
  read_at timestamptz,
  created_at timestamptz not null default now(),
  constraint mail_messages_direction_valid check (direction in ('inbound', 'outbound')),
  constraint mail_messages_raw_size_nonnegative check (raw_size_bytes >= 0),
  constraint mail_messages_to_array check (jsonb_typeof(to_addresses) = 'array'),
  constraint mail_messages_cc_array check (jsonb_typeof(cc_addresses) = 'array'),
  constraint mail_messages_headers_object check (jsonb_typeof(headers) = 'object'),
  constraint mail_messages_attachments_array check (jsonb_typeof(attachments) = 'array')
);

comment on table mail.mail_messages is
  'Inbound messages stored per recipient mailbox; raw_mime keeps the original bytes and attachments are metadata only.';
comment on column mail.mail_messages.mail_seq is
  'Monotonic inbox cursor position. API cursors encode seq:<mail_seq> and page with mail_seq < cursor.';
comment on column mail.mail_messages.direction is
  'inbound for all rows created by the current service; outbound is reserved for a future send path.';
comment on column mail.mail_messages.read_at is
  'Null until the owner reads the message through GET /internal/messages/{id}; read_at is set once.';
comment on column mail.mail_messages.raw_mime is
  'Original RFC 822 bytes exactly as received by the signed webhook. The service limits the request body to MAILBOX_MAX_RAW_BYTES.';
comment on column mail.mail_messages.attachments is
  'JSON array of {filename, content_type, size} metadata only; attachment bytes remain inside raw_mime.';

create index if not exists mail_messages_mailbox_seq_idx
  on mail.mail_messages (mailbox_id, mail_seq desc);

create index if not exists mail_messages_mailbox_read_idx
  on mail.mail_messages (mailbox_id, read_at);
