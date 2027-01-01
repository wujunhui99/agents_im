-- 061_agent_single_active_client.sql — one active MCP client per owned Agent
-- (issue #875).
--
-- Background:
--   Before this migration, full MCP OAuth auto-provisioned or reused an owned
--   Agent per (human, DCR/CIMD client). The same Agent could therefore keep
--   several client bindings and several live OAuth sessions. Starting with
--   issue #875 the human explicitly selects the Agent during authorization,
--   and one Agent may have only one current active client binding. Any older
--   binding/consent/token/code for that Agent is revoked or replaced by the
--   new authorization transaction.
--
-- Scope:
--   * Additive constraint only: deduplicate legacy agent_client_bindings rows
--     per Agent (keep the newest binding by created_at, client_id, owner),
--     revoke tokens and authorization codes issued to the superseded
--     (Agent, client) pairs, and remove their consent rows.
--   * Create a unique index on agent_client_bindings.agent_account_id so the
--     database rejects a second active client for the same Agent.
--   * No account/profile/Agent/owner/client row is deleted; source='agent'
--     global client bindings on oauth_clients.account_id are untouched.
--
-- Idempotency:
--   * Ranked dedupe only finds rows with position > 1; unique index uses
--     if not exists. Re-running is a no-op.
--
-- Rollback (drop the index before running old binaries: old code can write
-- several bindings per Agent and would hit the unique index):
--   drop index if exists agent_client_bindings_agent_uniq;
-- Revoked tokens/codes and deleted legacy bindings are not restored by the
-- rollback; old sessions already invalidated must re-authorize.

-- 1. Invalidate OAuth tokens issued to bindings that lose to a newer binding
--    for the same Agent.
with ranked_bindings as (
  select owner_account_id, client_id, agent_account_id,
         row_number() over (
           partition by agent_account_id
           order by created_at desc, client_id desc, owner_account_id desc
         ) as position
  from agent_client_bindings
)
update oauth_tokens t
set revoked_at = now()
from ranked_bindings stale
where stale.position > 1
  and t.account_id = stale.agent_account_id
  and t.client_id = stale.client_id
  and t.revoked_at is null;

-- 2. Invalidate unredeemed authorization codes for the superseded pairs.
with ranked_bindings as (
  select owner_account_id, client_id, agent_account_id,
         row_number() over (
           partition by agent_account_id
           order by created_at desc, client_id desc, owner_account_id desc
         ) as position
  from agent_client_bindings
)
update oauth_authorization_codes c
set used_at = now()
from ranked_bindings stale
where stale.position > 1
  and c.account_id = stale.agent_account_id
  and c.client_id = stale.client_id
  and c.used_at is null;

-- 3. Remove consents for the superseded pairs.
with ranked_bindings as (
  select owner_account_id, client_id, agent_account_id,
         row_number() over (
           partition by agent_account_id
           order by created_at desc, client_id desc, owner_account_id desc
         ) as position
  from agent_client_bindings
)
delete from oauth_consents c
using ranked_bindings stale
where stale.position > 1
  and c.account_id = stale.agent_account_id
  and c.client_id = stale.client_id;

-- 4. Keep only the newest binding for each Agent.
with ranked_bindings as (
  select owner_account_id, client_id, agent_account_id,
         row_number() over (
           partition by agent_account_id
           order by created_at desc, client_id desc, owner_account_id desc
         ) as position
  from agent_client_bindings
)
delete from agent_client_bindings b
using ranked_bindings stale
where stale.position > 1
  and b.owner_account_id = stale.owner_account_id
  and b.client_id = stale.client_id;

create unique index if not exists agent_client_bindings_agent_uniq
  on agent_client_bindings (agent_account_id);

comment on index agent_client_bindings_agent_uniq is
  'Each Agent has at most one current active DCR/CIMD client binding; a new authorization replaces the old binding.';
