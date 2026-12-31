-- 048_mailbox_free_quota_three.sql — raise the default free mailbox quota
-- from 2 to 3 for existing Agents (issue #727).
--
-- Scope:
--   * mail.quota_subjects rows that froze the historical base quantity of 2
--     are upgraded to 3. Rows with any other base_quantity are left untouched.
--   * Agents that already own mailboxes but have no quota_subjects row (not
--     expected after 045) receive a row with the new default of 3.
--   * The base_quantity column default changes from 2 to 3. The service also
--     inserts the configured MAILBOX_FREE_QUOTA explicitly on first
--     claim/grant.
--   * Existing mailboxes, messages and quota grants are never modified or
--     deleted.
--
-- Grandfathering: base_quantity 2 was a generic (not per-suffix) allowance.
-- After 048 the service grants one free mailbox on each of agtsi.xyz,
-- agenticim.xyz and agtrsi.xyz (the base quota); agtim.io and additional
-- mailboxes on a suffix already used for free require purchased capacity.
-- Existing mailboxes on agtim.io or duplicate suffixes keep their addresses
-- and derived status while they fit the retained service capacity
-- (base_quantity + active grants); re-claiming an existing address stays
-- idempotent and never consumes capacity. Only new claims on agtim.io or an
-- already-used free suffix require purchased capacity.
--
-- Idempotency: the UPDATE filters base_quantity = 2 so re-running it changes
-- nothing once upgraded; the INSERT uses on conflict (agent_id) do nothing.
-- The migration runner applies the whole file in one transaction (psql -1).
--
-- Rollback (stop the mailbox service first; no data is deleted): the previous
-- service binary keeps working with base_quantity = 3 (it only reads the
-- stored value), so a code-only rollback needs no SQL. To restore the old
-- default explicitly:
--   alter table mail.quota_subjects alter column base_quantity set default 2;
-- Rows already upgraded to 3 cannot be distinguished from rows created after
-- 048 by value alone; if you must revert those rows, snapshot the affected
-- agent_id values before applying and update only those ids back to 2.
-- The public schema and other services' tables are unaffected.

alter table mail.quota_subjects
  alter column base_quantity set default 3;

update mail.quota_subjects
set base_quantity = 3, updated_at = now()
where base_quantity = 2;

insert into mail.quota_subjects (agent_id, base_quantity)
select distinct agent_id, 3 from mail.mailboxes
on conflict (agent_id) do nothing;

comment on column mail.quota_subjects.base_quantity is
  'Permanent free mailbox slots for this Agent (default 3): at most one free mailbox on each of agtsi.xyz, agenticim.xyz and agtrsi.xyz; agtim.io and additional same-suffix mailboxes require purchased capacity. Existing rows frozen at 2 were upgraded to 3 by 048.';
