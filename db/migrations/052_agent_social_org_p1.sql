-- 052_agent_social_org_p1.sql — Agent P1 social/org/agent-card foundation
-- (issue #738).
--
-- Scope:
--   * agent_profiles.visibility: owner_only (default) or organization. The
--     owner opts an owned Agent into organization visibility; org auto-connect
--     and org agent directory only include agents with visibility='organization'.
--   * organizations.agent_directory_enabled / agent_auto_connect_enabled:
--     org admin policy flags. Both default false (safe opt-in).
--   * agent_social_audit: append-only audit rows for owner decisions on
--     cross-owner Agent friend requests and org admin policy updates.
--
-- Defaults are enforced by NOT NULL DEFAULT clauses and CHECK constraints.
-- Existing rows are untouched (visibility owner_only, both policy flags false).
--
-- Idempotency: add column if not exists; constraint DO blocks check
-- pg_constraint; create table/index if not exists; trigger created only when
-- absent. Re-running the migration is a no-op.
--
-- Rollback (roll back application code first):
--   drop table if exists agent_social_audit;
--   alter table organizations drop column if exists agent_auto_connect_enabled;
--   alter table organizations drop column if exists agent_directory_enabled;
--   alter table agent_profiles drop column if exists visibility;
-- No account, profile, agent, ownership or organization row is deleted.
alter table agent_profiles
  add column if not exists visibility text not null default 'owner_only';
do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'agent_profiles'::regclass
      and conname = 'agent_profiles_visibility_check'
  ) then
    alter table agent_profiles add constraint agent_profiles_visibility_check
      check (visibility in ('owner_only', 'organization'));
  end if;
end;
$$;
comment on column agent_profiles.visibility is
  'owner_only (default) or organization; owner controls org visibility of an owned Agent (issue #738).';
alter table organizations
  add column if not exists agent_directory_enabled boolean not null default false;
alter table organizations
  add column if not exists agent_auto_connect_enabled boolean not null default false;
comment on column organizations.agent_directory_enabled is
  'Organization admin policy: expose opted-in org-visible Agents to active org members (default false).';
comment on column organizations.agent_auto_connect_enabled is
  'Organization admin policy: derive automatic friendships for opted-in org-visible Agents of active members (default false).';
create table if not exists agent_social_audit (
  audit_id bigserial primary key,
  action text not null,
  actor_account_id text not null,
  subject_account_id text not null default '',
  org_id bigint,
  detail jsonb not null default '{}'::jsonb,
  created_at timestamptz not null default now(),
  constraint agent_social_audit_action_not_blank check (btrim(action) <> ''),
  constraint agent_social_audit_actor_not_blank check (btrim(actor_account_id) <> ''),
  constraint agent_social_audit_detail_object check (jsonb_typeof(detail) = 'object')
);
create index if not exists agent_social_audit_subject_created_idx
  on agent_social_audit (subject_account_id, created_at desc, audit_id desc);
create index if not exists agent_social_audit_org_created_idx
  on agent_social_audit (org_id, created_at desc, audit_id desc)
  where org_id is not null;
comment on table agent_social_audit is
  'Append-only audit of owner decisions on cross-owner Agent friend requests and org Agent policy writes (issue #738).';
create or replace function reject_agent_social_audit_mutation()
returns trigger
language plpgsql
as $$
begin
  raise exception 'agent social audit records are append-only';
end;
$$;
do $$
begin
  if not exists (select 1 from pg_trigger where tgname = 'agent_social_audit_append_only_trg') then
    create trigger agent_social_audit_append_only_trg
    before update or delete on agent_social_audit
    for each row execute function reject_agent_social_audit_mutation();
  end if;
end $$;
