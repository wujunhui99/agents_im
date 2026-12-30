-- 047_mailbox_organizations.sql — optional single owning organization per
-- mailbox (issue #716).
--
-- Scope:
--   * mail.mailboxes gains a nullable org_id (public org_... id). A mailbox is
--     either owner-only (org_id is null) or assigned to exactly one owning
--     organization. Re-assigning changes that one organization; there is no
--     multi-org sharing table.
--   * Organization membership and owner checks are owned by the organizations
--     domain and enforced by the BFF (api-gateway mail / mcp-gateway). The mail
--     schema remains a leaf: there is no cross-service foreign key, only an
--     opaque public id with a shape check and a partial index for org listing.
--
-- Isolation: all objects live in the dedicated "mail" schema.
--
-- Idempotency: every statement below is guarded by IF NOT EXISTS / a
-- pg_constraint existence check, so re-running the file is safe. The migration
-- runner applies the whole file in one transaction; any failure rolls the
-- entire migration back.
--
-- Rollback (after application code stops reading/writing org_id):
--   drop index if exists mailboxes_org_id_idx;
--   alter table mail.mailboxes drop constraint if exists mailboxes_org_id_shape;
--   alter table mail.mailboxes drop column if exists org_id;
-- No mailbox or message data is deleted by the rollback; existing assignments
-- are lost, so export them first if they must be retained.

alter table mail.mailboxes
  add column if not exists org_id varchar(32);

do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'mail.mailboxes'::regclass
      and conname = 'mailboxes_org_id_shape'
  ) then
    alter table mail.mailboxes add constraint mailboxes_org_id_shape
      check (org_id is null or org_id ~ '^org_[0-9A-Za-z]{22}$');
  end if;
end;
$$;

create index if not exists mailboxes_org_id_idx
  on mail.mailboxes (org_id, created_at, id)
  where org_id is not null;

comment on column mail.mailboxes.org_id is
  'Optional owning organization public id (org_...). At most one organization per mailbox; null = owner-only. Membership/owner authorization is enforced by the BFF; no cross-service FK.';

comment on index mail.mailboxes_org_id_idx is
  'Lists shared mailboxes for one organization in retention order; owner-only mailboxes (org_id null) stay out of the index.';
