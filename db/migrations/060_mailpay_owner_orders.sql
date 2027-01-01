-- 060_mailpay_owner_orders.sql — target mailpay orders at the human mailbox owner.
--
-- Outcome:
--   * mailpay.orders.owner_account_id is the public human account id (hum_...)
--     that owns the purchased mailbox capacity. New orders populate it;
--     agent_id remains for backward compatibility and legacy agent-targeted
--     orders.
--   * Existing orders whose agent_id maps through public.accounts.public_id ->
--     public.agent_owners.owner_account_id -> public.accounts.public_id of the
--     explicit human owner are backfilled with that public hum_... id. Orders
--     for orphan/ownerless agents keep owner_account_id = '' and their legacy
--     agent_id, and remain fulfillable through the legacy grant path.
--   * mailpay_orders_agent_not_empty is replaced by
--     mailpay_orders_target_not_empty, requiring agent_id <> '' OR
--     owner_account_id <> ''. buyer_account_id is kept unchanged.
--   * No rows are deleted. Every statement is idempotent / guarded so this
--     file can be re-run safely (the migration runner applies it in one
--     transaction; any failure rolls the whole migration back).
--
-- Rollback (stop mailpay first; this migration only adds a column, index and
-- constraints, and backfills the new column):
--   alter table mailpay.orders drop constraint if exists mailpay_orders_target_not_empty;
--   alter table mailpay.orders drop constraint if exists mailpay_orders_owner_shape;
--   drop index if exists mailpay_orders_owner_account_idx;
--   alter table mailpay.orders add constraint mailpay_orders_agent_not_empty check (agent_id <> '');
--   alter table mailpay.orders drop column if exists owner_account_id;
-- If owner-only rows (agent_id = '') were inserted after this migration, keep
-- agent_id non-empty / archive them before re-adding the legacy constraint, or
-- restore from a pre-migration backup. buyer_account_id and all order rows are
-- untouched by rollback except the dropped owner_account_id values.

alter table mailpay.orders
  add column if not exists owner_account_id text not null default '';

comment on column mailpay.orders.owner_account_id is
  'Public human owner account id (hum_...) that receives the granted extra mailbox seats. Empty for legacy/unresolved agent-targeted orders, which fulfill through agent_id.';

-- Backfill existing orders only when the order agent has an explicit human
-- owner in agent_owners. The API expects the public hum_... id, so join the
-- human owner's accounts row and store accounts.public_id.
update mailpay.orders o
set owner_account_id = human.public_id
from accounts agent
join agent_owners ao on ao.agent_account_id = agent.account_id
join accounts human on human.account_id = ao.owner_account_id and human.account_type <> 2
where o.owner_account_id = ''
  and o.agent_id <> ''
  and agent.public_id = o.agent_id
  and agent.account_type = 2
  and human.public_id <> '';

create index if not exists mailpay_orders_owner_account_idx
  on mailpay.orders (owner_account_id);

-- Replace the legacy agent-only target check with an owner-or-legacy-agent
-- check. Drop/add are guarded so re-runs are safe.
alter table mailpay.orders drop constraint if exists mailpay_orders_agent_not_empty;

do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conname = 'mailpay_orders_target_not_empty'
      and conrelid = 'mailpay.orders'::regclass
  ) then
    alter table mailpay.orders add constraint mailpay_orders_target_not_empty check (
      agent_id <> '' or owner_account_id <> ''
    );
  end if;
  if not exists (
    select 1 from pg_constraint
    where conname = 'mailpay_orders_owner_shape'
      and conrelid = 'mailpay.orders'::regclass
  ) then
    alter table mailpay.orders add constraint mailpay_orders_owner_shape check (
      owner_account_id = '' or owner_account_id ~ '^hum_[A-Za-z0-9_-]{1,64}$'
    );
  end if;
end $$;
