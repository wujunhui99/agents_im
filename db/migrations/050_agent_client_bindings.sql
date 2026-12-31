-- 050_agent_client_bindings.sql — per-owner bindings for DCR/CIMD MCP clients
-- (issue #737 follow-up).
--
-- Background:
--   DCR/CIMD oauth_clients are shared identifiers: the same client_id (in
--   particular a CIMD metadata URL, or a shared DCR registration) can be
--   authorized by several humans. Binding those clients through the global
--   oauth_clients.account_id column would let a second human resolve and reuse
--   the first human's Agent (cross-account identity leak). Ownership P0 therefore
--   binds DCR/CIMD clients per (owner_account_id, client_id) in this table and
--   reserves oauth_clients.account_id for legacy source='agent' pre-provisioned
--   clients only.
--
-- Scope:
--   * Create agent_client_bindings(owner_account_id, client_id, agent_account_id,
--     created_at), PK (owner_account_id, client_id), FKs to accounts and
--     oauth_clients with ON DELETE CASCADE.
--   * Defense in depth for any unreleased row that wrote oauth_clients.account_id
--     on a DCR/CIMD client: copy the Agent's owner-scoped binding into the new
--     table, then clear that global column for source in ('dcr','cimd').
--     Legacy source='agent' rows keep oauth_clients.account_id untouched.
--   * Non-destructive: no account, Agent ownership, consent, token, credential
--     or source='agent' client row is modified or deleted.
--
-- Idempotency:
--   * create table / index if not exists; INSERT uses on conflict do nothing;
--     the cleanup UPDATE only touches remaining non-null DCR/CIMD account_id
--     rows (a no-op on re-run). The whole file runs in one transaction (psql -1).
--
-- Rollback (roll back application code first; old binaries ignore the table):
--   drop table if exists agent_client_bindings;
-- The source='agent' oauth_clients.account_id bindings are untouched by this
-- migration and rollback. Note the cleanup UPDATE cleared any accidental global
-- DCR/CIMD account_id; the preserved per-owner rows are dropped with the table,
-- so only roll back if that unreleased data is not needed.

create table if not exists agent_client_bindings (
  owner_account_id text not null references accounts(account_id) on delete cascade,
  client_id text not null references oauth_clients(client_id) on delete cascade,
  agent_account_id text not null references accounts(account_id) on delete cascade,
  created_at timestamptz not null default now(),
  primary key (owner_account_id, client_id)
);

create index if not exists agent_client_bindings_agent_idx
  on agent_client_bindings (agent_account_id);

comment on table agent_client_bindings is
  'Per-human-owner Agent binding for DCR/CIMD OAuth clients; oauth_clients.account_id remains reserved for legacy source=agent clients.';
comment on column agent_client_bindings.owner_account_id is
  'Internal account_id of the human owner; bindings are isolated per owner.';
comment on column agent_client_bindings.agent_account_id is
  'Owned Agent account bound to (owner, client); must be owned by owner_account_id in agent_owners.';

-- Defense in depth for any unreleased row that wrote oauth_clients.account_id
-- on a DCR/CIMD client: preserve the owner-scoped binding under the Agent's
-- owner, then clear the global column (reserved for source='agent').
insert into agent_client_bindings (owner_account_id, client_id, agent_account_id)
select o.owner_account_id, c.client_id, c.account_id
from oauth_clients c
join agent_owners o on o.agent_account_id = c.account_id
join accounts a on a.account_id = c.account_id and a.account_type = 2
where c.source in ('dcr', 'cimd')
  and c.account_id is not null
on conflict (owner_account_id, client_id) do nothing;

update oauth_clients
set account_id = null, updated_at = now()
where source in ('dcr', 'cimd')
  and account_id is not null;
