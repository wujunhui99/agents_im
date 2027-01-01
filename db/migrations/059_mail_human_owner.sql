-- 059_mail_human_owner.sql — make human accounts own Agent Mail mailboxes.
--
-- Outcome:
--   * mail.mailboxes / mail.quota_subjects / mail.quota_grants are keyed by
--     the internal public.accounts.account_id of the mailbox owner. For an
--     Agent with a human owner that is the human account; ownerless legacy
--     Agents keep their own internal account id; an orphan agent public id
--     that is still referenced by mail data is mapped through
--     mail.owner_aliases (explicit owner -> same-email human -> organization
--     human owner/creator -> otherwise kept as-is).
--   * mail.owner_aliases is the durable legacy agent-id -> owner map used by
--     pending mailpay orders / legacy agent tokens after the cutover.
--   * Existing quota rows are merged per resulting owner: the owner base
--     quantity is the sum of the migrated Agent base quantities (minimum 3
--     for a human owner), so grandfathered capacity is not reduced. Grants
--     are re-keyed row-by-row (all statuses preserved, including expired and
--     revoked; idempotency keys and order-line uniqueness are unchanged).
--   * Existing mailboxes, messages, addresses, org assignments, free flags
--     and mailpay orders are not deleted. Provider metadata for pending
--     orders may still carry the old agt_ id; it resolves through
--     owner_aliases at grant time.
--
-- Non-goals: no outbound mail, no change to Agents IM messaging/social
-- identity, no change to owner-plan entitlement keys (already internal human
-- account ids).
--
-- Rollback: this migration renames columns and merges quota subjects. Keep a
-- pre-migration database backup for rollback; do not run DELETE/DROP against
-- mail data. owner_aliases and the internal-owner key are forward-compatible
-- with the previous service only after restoring the old columns from backup.

create table if not exists mail.owner_aliases (
  subject_id text primary key,
  owner_account_id text not null,
  reason text not null default '',
  created_at timestamptz not null default now(),
  constraint owner_aliases_subject_shape check (
    subject_id ~ '^(agt|hum)_[A-Za-z0-9_-]{1,64}$' or subject_id ~ '^[0-9]+$'
  ),
  constraint owner_aliases_owner_not_empty check (length(btrim(owner_account_id)) > 0)
);

comment on table mail.owner_aliases is
  'Legacy public/internal agent ids mapped to the canonical mailbox owner account_id. Durable so old pending mailpay grants and legacy agent tokens resolve after mailbox ownership moved to human accounts.';

-- Explicit agent_owners -> human owner (public and internal agent ids).
insert into mail.owner_aliases (subject_id, owner_account_id, reason)
select distinct src.subject_id, src.owner_account_id, src.reason
from (
  select a.public_id as subject_id, o.owner_account_id as owner_account_id, 'agent_owners' as reason
  from accounts a
  join agent_owners o on o.agent_account_id = a.account_id
  where a.account_type = 2
  union all
  select a.account_id::text, o.owner_account_id, 'agent_owners_internal'
  from accounts a
  join agent_owners o on o.agent_account_id = a.account_id
  where a.account_type = 2
) src
on conflict (subject_id) do update
  set owner_account_id = excluded.owner_account_id, reason = excluded.reason;

-- Ownerless legacy Agents keep their own internal account id as owner.
insert into mail.owner_aliases (subject_id, owner_account_id, reason)
select a.public_id, a.account_id::text, 'ownerless_agent'
from accounts a
where a.account_type = 2
  and not exists (select 1 from agent_owners o where o.agent_account_id = a.account_id)
  and not exists (select 1 from mail.owner_aliases x where x.subject_id = a.public_id)
on conflict (subject_id) do nothing;

insert into mail.owner_aliases (subject_id, owner_account_id, reason)
select a.account_id::text, a.account_id::text, 'ownerless_agent_internal'
from accounts a
where a.account_type = 2
  and not exists (select 1 from agent_owners o where o.agent_account_id = a.account_id)
  and not exists (select 1 from mail.owner_aliases x where x.subject_id = a.account_id::text)
on conflict (subject_id) do nothing;

-- Same-email legacy pairing fallback for Agents that still have no owner row.
insert into mail.owner_aliases (subject_id, owner_account_id, reason)
select a.public_id, h.account_id::text, 'same_email_human'
from accounts a
join accounts h on h.account_type <> 2 and h.email_normalized = a.email_normalized
where a.account_type = 2
  and a.email_normalized <> ''
  and not exists (select 1 from mail.owner_aliases x where x.subject_id = a.public_id)
on conflict (subject_id) do nothing;

-- Orphan/ownerless agent ids that still own mailboxes in an active
-- organization: use that organization's active human owner when unambiguous.
do $$
begin
  if exists (
    select 1 from information_schema.columns
    where table_schema = 'mail' and table_name = 'mailboxes' and column_name = 'agent_id'
  ) then
    execute $sql$
      with org_human as (
        select o.public_id as org_public_id, min(h.account_id::text) as owner_account_id
        from organizations o
        join organization_members om on om.org_id = o.org_id and om.role = 1 and om.status = 1
        join accounts h on h.account_id = om.account_id and h.account_type <> 2
        where o.status = 1
        group by o.public_id
        having count(distinct h.account_id) = 1
      ),
      mailbox_agents as (
        select distinct m.agent_id, m.org_id
        from mail.mailboxes m
        where m.org_id is not null
      )
      insert into mail.owner_aliases (subject_id, owner_account_id, reason)
      select ma.agent_id, oh.owner_account_id, 'mailbox_org_owner'
      from mailbox_agents ma
      join org_human oh on oh.org_public_id = ma.org_id
      where not exists (select 1 from mail.owner_aliases x where x.subject_id = ma.agent_id)
      on conflict (subject_id) do nothing
    $sql$;
  end if;
end $$;

-- Second fallback: organization creator when the org has no active role=1
-- human member row (for example legacy organizations).
do $$
begin
  if exists (
    select 1 from information_schema.columns
    where table_schema = 'mail' and table_name = 'mailboxes' and column_name = 'agent_id'
  ) then
    execute $sql$
      with org_creator as (
        select o.public_id as org_public_id, h.account_id::text as owner_account_id
        from organizations o
        join accounts h on h.account_id = o.created_by and h.account_type <> 2
        where o.status = 1
      )
      insert into mail.owner_aliases (subject_id, owner_account_id, reason)
      select distinct m.agent_id, oc.owner_account_id, 'mailbox_org_creator'
      from mail.mailboxes m
      join org_creator oc on oc.org_public_id = m.org_id
      where m.org_id is not null
        and not exists (select 1 from mail.owner_aliases x where x.subject_id = m.agent_id)
      on conflict (subject_id) do nothing
    $sql$;
  end if;
end $$;

-- Rename the ownership columns in place (guarded for safe re-runs).
do $$
begin
  if exists (
    select 1 from information_schema.columns
    where table_schema = 'mail' and table_name = 'mailboxes' and column_name = 'agent_id'
  ) and not exists (
    select 1 from information_schema.columns
    where table_schema = 'mail' and table_name = 'mailboxes' and column_name = 'owner_account_id'
  ) then
    alter table mail.mailboxes rename column agent_id to owner_account_id;
  end if;
  if exists (
    select 1 from information_schema.columns
    where table_schema = 'mail' and table_name = 'quota_subjects' and column_name = 'agent_id'
  ) and not exists (
    select 1 from information_schema.columns
    where table_schema = 'mail' and table_name = 'quota_subjects' and column_name = 'owner_account_id'
  ) then
    alter table mail.quota_subjects rename column agent_id to owner_account_id;
  end if;
  if exists (
    select 1 from information_schema.columns
    where table_schema = 'mail' and table_name = 'quota_grants' and column_name = 'agent_id'
  ) and not exists (
    select 1 from information_schema.columns
    where table_schema = 'mail' and table_name = 'quota_grants' and column_name = 'owner_account_id'
  ) then
    alter table mail.quota_grants rename column agent_id to owner_account_id;
  end if;
end $$;

-- Re-key mailboxes and grants through the durable owner map.
-- Drop the legacy agt_-only shape checks before writing human/internal owner
-- keys; the replacement constraints are added after the backfill.
alter table mail.mailboxes drop constraint if exists mailboxes_agent_id_shape;
alter table mail.quota_subjects drop constraint if exists quota_subjects_agent_id_shape;
alter table mail.quota_grants drop constraint if exists quota_grants_agent_id_shape;

-- The old unique primary index is per Agent. Re-keying can bring several
-- Agent-primary mailboxes under one human owner, so drop it before the update
-- and recreate it as one primary per owner after collapsing duplicates.
drop index if exists mail.mailboxes_primary_per_agent_unique;
drop index if exists mail.mailboxes_primary_per_owner_unique;

update mail.mailboxes m
set owner_account_id = x.owner_account_id
from mail.owner_aliases x
where x.subject_id = m.owner_account_id
  and m.owner_account_id <> x.owner_account_id;

-- Keep the oldest primary mailbox per owner; other previously-primary Agent
-- mailboxes stay intact and deliverable but lose the primary flag.
with ranked as (
  select id,
         row_number() over (
           partition by owner_account_id
           order by created_at asc, id asc
         ) as primary_rank
  from mail.mailboxes
  where is_primary
)
update mail.mailboxes m
set is_primary = false
from ranked r
where m.id = r.id and r.primary_rank > 1;

create unique index if not exists mailboxes_primary_per_owner_unique
  on mail.mailboxes (owner_account_id) where is_primary;

update mail.quota_grants g
set owner_account_id = x.owner_account_id
from mail.owner_aliases x
where x.subject_id = g.owner_account_id
  and g.owner_account_id <> x.owner_account_id;

-- Merge per-Agent quota subjects into one row per owner. Human owners keep at
-- least the 3-mailbox free pool; grandfathered sums above 3 are preserved.
drop table if exists pg_temp.mail_quota_owner_map;
create temporary table mail_quota_owner_map as
select mapped.owner_account_id,
       case when bool_or(coalesce(h.account_type <> 2, false))
            then greatest(3, sum(mapped.base_quantity))
            else max(mapped.base_quantity)
       end as base_quantity,
       min(mapped.created_at) as created_at,
       max(mapped.updated_at) as updated_at
from (
  select coalesce(x.owner_account_id, q.owner_account_id) as owner_account_id,
         q.base_quantity, q.created_at, q.updated_at
  from mail.quota_subjects q
  left join mail.owner_aliases x on x.subject_id = q.owner_account_id
) mapped
left join accounts h on h.account_id::text = mapped.owner_account_id
group by mapped.owner_account_id;

delete from mail.quota_subjects;
insert into mail.quota_subjects (owner_account_id, base_quantity, created_at, updated_at)
select owner_account_id, base_quantity, created_at, updated_at
from mail_quota_owner_map;

drop table if exists pg_temp.mail_quota_owner_map;

-- Shape constraints: owner keys are internal numeric account ids, with
-- public hum_/agt_ accepted only for unmatched legacy rows.

do $$
begin
  if not exists (select 1 from pg_constraint where conname = 'mailboxes_owner_account_id_shape') then
    alter table mail.mailboxes add constraint mailboxes_owner_account_id_shape check (
      owner_account_id ~ '^(hum|agt)_[A-Za-z0-9_-]{1,64}$' or owner_account_id ~ '^[0-9]+$'
    );
  end if;
  if not exists (select 1 from pg_constraint where conname = 'quota_subjects_owner_account_id_shape') then
    alter table mail.quota_subjects add constraint quota_subjects_owner_account_id_shape check (
      owner_account_id ~ '^(hum|agt)_[A-Za-z0-9_-]{1,64}$' or owner_account_id ~ '^[0-9]+$'
    );
  end if;
  if not exists (select 1 from pg_constraint where conname = 'quota_grants_owner_account_id_shape') then
    alter table mail.quota_grants add constraint quota_grants_owner_account_id_shape check (
      owner_account_id ~ '^(hum|agt)_[A-Za-z0-9_-]{1,64}$' or owner_account_id ~ '^[0-9]+$'
    );
  end if;
end $$;

alter table mail.quota_subjects
  alter column base_quantity set default 3;

-- Rename long-lived indexes for the owner semantics (best effort; guarded).
do $$
begin
  if exists (select 1 from pg_class where relname = 'mailboxes_agent_order_idx')
     and not exists (select 1 from pg_class where relname = 'mailboxes_owner_order_idx') then
    alter index mail.mailboxes_agent_order_idx rename to mailboxes_owner_order_idx;
  end if;
  if exists (select 1 from pg_class where relname = 'mailboxes_free_slots_idx')
     and not exists (select 1 from pg_class where relname = 'mailboxes_free_slots_owner_idx') then
    alter index mail.mailboxes_free_slots_idx rename to mailboxes_free_slots_owner_idx;
  end if;
  if exists (select 1 from pg_class where relname = 'quota_grants_agent_period_idx')
     and not exists (select 1 from pg_class where relname = 'quota_grants_owner_period_idx') then
    alter index mail.quota_grants_agent_period_idx rename to quota_grants_owner_period_idx;
  end if;
  if exists (select 1 from pg_class where relname = 'quota_grants_agent_created_idx')
     and not exists (select 1 from pg_class where relname = 'quota_grants_owner_created_idx') then
    alter index mail.quota_grants_agent_created_idx rename to quota_grants_owner_created_idx;
  end if;
end $$;

comment on column mail.mailboxes.owner_account_id is
  'Canonical mailbox owner: internal public.accounts.account_id of the human owner (or of the legacy ownerless Agent), with public hum_/agt_ only for unmatched legacy rows. No cross-schema FK.';
comment on column mail.quota_subjects.owner_account_id is
  'Mailbox-quota owner account_id. Human owners get at least the 3-mailbox free pool; grandfathered base quantities are preserved in base_quantity.';
comment on column mail.quota_grants.owner_account_id is
  'Mailbox-quota owner account_id. Grants are re-keyed from owned Agents to their human owner at migration; legacy Agent grants remain agent-keyed.';
comment on table mail.mailboxes is
  'Claimed inbound mailboxes owned by human accounts (or legacy ownerless Agents); address is globally unique; is_primary marks the permanent primary mailbox.';
