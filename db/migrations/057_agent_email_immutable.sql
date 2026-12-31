-- 057_agent_email_immutable.sql — Agent identity email is optional and set-once.
--
-- Agent identities are owned through agent_owners (migration 049), not matched
-- by email. MCP-provisioned Agents start with accounts.email_normalized = ''.
-- A human owner (or the Agent itself) may set the email once; after that the
-- database rejects any change or clear. This trigger protects every write path
-- without changing existing account rows.
--
-- Idempotent: create or replace the function; drop/create the trigger.

create or replace function agents_im_agent_email_immutable()
returns trigger
language plpgsql
as $$
begin
  if old.account_type = 2
     and coalesce(old.email_normalized, '') <> ''
     and new.email_normalized is distinct from old.email_normalized then
    raise exception 'agent email is already set and cannot be changed'
      using errcode = '23514';
  end if;
  return new;
end;
$$;

comment on function agents_im_agent_email_immutable() is
  'Reject changing or clearing an Agent email after it has been set (issue #777).';

drop trigger if exists accounts_agent_email_immutable_trg on accounts;
create trigger accounts_agent_email_immutable_trg
before update of email_normalized on accounts
for each row execute function agents_im_agent_email_immutable();

-- Compatibility backfill: preserve existing same-email human/Agent pairs by
-- recording explicit ownership once. Runtime lookups from #777 onward never
-- match by email; this only keeps pre-existing paired users working after the
-- switch to ownership. New Agents are still created only by MCP OAuth consent.
insert into agent_owners (agent_account_id, owner_account_id, created_at)
select a.account_id, h.account_id, a.created_at
from accounts a
join accounts h on h.account_type <> 2
  and a.account_type = 2
  and coalesce(a.email_normalized, '') <> ''
  and lower(a.email_normalized) = lower(h.email_normalized)
where not exists (
  select 1 from agent_owners o where o.agent_account_id = a.account_id
)
on conflict (agent_account_id) do nothing;

-- Rollback (after rolling back application code):
-- drop trigger if exists accounts_agent_email_immutable_trg on accounts;
-- drop function if exists agents_im_agent_email_immutable();
-- The additive ownership backfill rows are intentionally kept; old binaries
-- ignore agent_owners and no account/Agent row is modified or deleted.
