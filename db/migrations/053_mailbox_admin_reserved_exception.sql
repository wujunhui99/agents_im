-- 053_mailbox_admin_reserved_exception.sql — allow the single operator-provisioned
-- admin mailbox address admin@agenticim.xyz (issue #743).
--
-- Migration 044 added mailboxes_prefix_not_reserved blocking every reserved
-- local part, including 'admin'. The admin console mailbox is intentionally
-- provisioned by the operator as exactly admin@agenticim.xyz (prefix=admin,
-- domain=agenticim.xyz). This migration narrows the CHECK constraint to allow
-- ONLY that exact prefix+domain pair (mailboxes_address_shape guarantees
-- address = prefix || '@' || domain) and keeps every other reserved
-- prefix/domain combination blocked.
--
-- This is a database constraint exception only: service-side reserved-prefix
-- validation and the global reserved-prefix policy are unchanged; the address
-- remains operator-provisioned and is not claimable through the normal flow.
--
-- Idempotency: drop constraint if exists followed by add constraint always
-- converges to the same definition; re-running the file is safe. The migration
-- runner applies the whole file in one transaction (psql -1).
--
-- Rollback (after deleting the operator-provisioned admin@agenticim.xyz row):
--   alter table mail.mailboxes drop constraint if exists mailboxes_prefix_not_reserved;
--   alter table mail.mailboxes add constraint mailboxes_prefix_not_reserved check (
--     prefix not in (
--       'admin', 'administrator', 'postmaster', 'abuse', 'noreply', 'no-reply',
--       'root', 'support', 'mailer-daemon', 'security', 'hostmaster', 'webmaster',
--       'www', 'mail', 'system', 'daemon'
--     )
--   );

alter table mail.mailboxes
  drop constraint if exists mailboxes_prefix_not_reserved;

alter table mail.mailboxes
  add constraint mailboxes_prefix_not_reserved check (
    prefix not in (
      'admin', 'administrator', 'postmaster', 'abuse', 'noreply', 'no-reply',
      'root', 'support', 'mailer-daemon', 'security', 'hostmaster', 'webmaster',
      'www', 'mail', 'system', 'daemon'
    )
    or (prefix = 'admin' and domain = 'agenticim.xyz')
  );

comment on constraint mailboxes_prefix_not_reserved on mail.mailboxes is
  'Reserved local parts are blocked except the exact operator-provisioned address admin@agenticim.xyz (issue #743); service validation and the global reserved-prefix policy stay unchanged.';
