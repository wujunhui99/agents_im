-- 051_mailbox_user_free_pool.sql — move free Agent Mail allocation from a
-- per-Agent allowance to a per-human-owner free pool (issue #740, option A).
--
-- Rule after this migration:
--   * A free human owns at most 3 Agent identities (enforced by identity P0,
--     migration 049) and gets at most 3 free mailboxes in total across those
--     owned Agents.
--   * Each owned Agent gets at most 1 free mailbox.
--   * Across the owner's owned Agents, at most 1 free mailbox per free suffix
--     (agtsi.xyz, agenticim.xyz, agtrsi.xyz). agtim.io is always paid-only.
--   * Extra mailboxes require purchased capacity (paid grants remain per
--     Agent and keep their existing validity/idempotency semantics).
--   * Ownerless/standalone Agents (no agent_owners row) keep the legacy
--     per-Agent rule: up to MAILBOX_FREE_QUOTA (default 3) free mailboxes,
--     one per free suffix.
--
-- Scope:
--   * mail.mailboxes gains is_free boolean not null default false. It records
--     whether an existing/new mailbox is allocated against the free pool
--     (true) or requires purchased capacity (false). It never stores capacity,
--     status or read-only state; those are still derived from quota_subjects
--     plus quota_grants exactly as before.
--   * Existing mailbox rows are backfilled deterministically: for each Agent,
--     the oldest mailbox on each free-eligible suffix (at most that Agent's
--     stored base_quantity) is marked free. Existing rows, their base_quantity
--     (including the old value 3 from 048) and their derived active/read-only
--     status are NOT modified, so grandfathered owned Agents with several free
--     mailboxes keep exactly the capacity and status they had before this
--     migration.
--   * mail.quota_subjects.base_quantity default changes from 3 to 1: newly
--     created owned Agents freeze one permanent free slot per Agent. The
--     service still explicitly writes the ownerless legacy value
--     (MAILBOX_FREE_QUOTA, default 3) for ownerless Agents, and existing rows
--     keep their stored value untouched.
--
-- Idempotency: the new column and its one-time backfill live inside a single
-- DO block that only runs when the column does not exist yet. Re-running the
-- file finds the column already present, skips the backfill, and changes
-- nothing (it never rewrites is_free on mailboxes created after 051). The
-- default change and comments are idempotent. The migration runner applies the
-- whole file in one transaction (psql -1).
--
-- Non-destructive: no mailbox, message, quota_subject or quota_grant row is
-- deleted or downgraded. Only the additive is_free flag is populated and the
-- base_quantity column default is lowered for future rows.
--
-- Rollback (stop the mailbox service first; no data is deleted):
--   alter table mail.quota_subjects alter column base_quantity set default 3;
--   drop index if exists mail.mailboxes_free_slots_idx;
--   alter table mail.mailboxes drop column if exists is_free;
-- Rolling back this file alone with an already-upgraded service is not safe
-- because the service reads/writes is_free. Keeping the column and only
-- rolling back the service binary is safe only for the old service, which
-- ignores is_free; however the old service would re-apply the #727 per-Agent
-- rule, so prefer forward-fix or restore the service version that enforces the
-- user-level pool. Existing mailboxes, subjects and grants are untouched by
-- either rollback.

do $$
begin
  if not exists (
    select 1
    from information_schema.columns
    where table_schema = 'mail'
      and table_name = 'mailboxes'
      and column_name = 'is_free'
  ) then
    alter table mail.mailboxes
      add column is_free boolean not null default false;

    -- Backfill one free mailbox per free-eligible suffix per Agent, capped by
    -- that Agent's stored (legacy) base_quantity. Oldest mailbox wins when an
    -- Agent has several mailboxes on the same suffix. agtim.io/agtim.xyz are
    -- never free. Existing rows' capacity/status are not touched.
    with eligible as (
      select
        m.id,
        m.agent_id,
        m.created_at,
        row_number() over (
          partition by m.agent_id, m.domain
          order by m.created_at asc, m.id asc
        ) as domain_rank
      from mail.mailboxes m
      where m.domain in ('agtsi.xyz', 'agenticim.xyz', 'agtrsi.xyz')
    ),
    first_per_suffix as (
      select id, agent_id, created_at
      from eligible
      where domain_rank = 1
    ),
    ranked as (
      select
        id,
        agent_id,
        row_number() over (
          partition by agent_id
          order by created_at asc, id asc
        ) as free_rank
      from first_per_suffix
    ),
    to_mark as (
      select r.id
      from ranked r
      left join mail.quota_subjects q on q.agent_id = r.agent_id
      where r.free_rank <= coalesce(q.base_quantity, 3)
    )
    update mail.mailboxes m
    set is_free = true
    from to_mark t
    where m.id = t.id;
  end if;
end;
$$;

create index if not exists mailboxes_free_slots_idx
  on mail.mailboxes (agent_id, domain)
  where is_free;

alter table mail.quota_subjects
  alter column base_quantity set default 1;

comment on column mail.mailboxes.is_free is
  'True when this mailbox was allocated against free capacity (one free mailbox per owned Agent, one per free suffix across the owner, max 3 free total; ownerless Agents use the legacy per-Agent rule). False when it required purchased capacity. Status/read-only is still derived from quota_subjects + active grants; existing rows were grandfathered by 051.';

comment on index mail.mailboxes_free_slots_idx is
  'Finds free mailboxes per Agent/suffix for the user-level free pool checks; paid mailboxes stay out of the index.';

comment on column mail.quota_subjects.base_quantity is
  'Permanent free mailbox slots for this Agent. Existing rows keep their stored (legacy/grandfathered) value (3 after 048); newly created owned Agents freeze 1 (one free mailbox per owned Agent), ownerless Agents freeze MAILBOX_FREE_QUOTA (default 3). Migration 051 lowers only the column default to 1.';

comment on table mail.mailboxes is
  'Claimed inbound mailboxes. An Agent may own several; address is globally unique; is_primary marks the permanent primary mailbox; is_free records free-pool allocation (051).';
