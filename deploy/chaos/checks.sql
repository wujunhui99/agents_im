-- Consistency checks for the chaos drill. Run against the DRILL database only:
--
--   kubectl -n agents-im-chaos port-forward svc/chaos-postgres 25432:5432 &
--   PGPASSWORD=... psql "postgres://agents_im@127.0.0.1:25432/agents_im?sslmode=disable" \
--     -v ON_ERROR_STOP=1 -f deploy/chaos/checks.sql
--
-- Expected result: ZERO rows. Any row is a consistency violation and must be
-- copied into the drill report before rollback.
--
-- Invariants checked:
--   1. conversation_threads.max_seq == max(messages.seq) (0 when empty)
--   2. per-conversation seq is contiguous (no gaps; the drill runs with
--      WriteBatch.SegmentSize=0, so reserved-seq holes are not expected)
--   3. last_read_seq never exceeds max_seq and is never negative
--   4. conversation_threads.last_message_id points at the max-seq message
--   5. no orphan messages (message without a conversation thread)
--   6. no duplicate (sender, client_msg_id); the unique constraint should make
--      this impossible, but the check makes a regression explicit
--   7. every message has a user_conversation_states row for its sender
with
thread_max as (
  select t.conversation_id,
         t.max_seq,
         coalesce(max(m.seq), 0) as actual_max
  from conversation_threads t
  left join messages m on m.conversation_id = t.conversation_id
  group by t.conversation_id, t.max_seq
),
gaps as (
  select conversation_id,
         min(seq) as min_seq,
         max(seq) as max_seq,
         count(*) as row_count
  from messages
  group by conversation_id
  having count(*) <> (max(seq) - min(seq) + 1)
),
unread as (
  select s.account_id,
         s.conversation_id,
         s.last_read_seq,
         t.max_seq
  from user_conversation_states s
  join conversation_threads t on t.conversation_id = s.conversation_id
  where s.last_read_seq < 0 or s.last_read_seq > t.max_seq
),
last_message as (
  select t.conversation_id,
         t.last_message_id,
         coalesce((
           select m.message_id
           from messages m
           where m.conversation_id = t.conversation_id
           order by m.seq desc
           limit 1
         ), '') as actual_last_message_id
  from conversation_threads t
),
orphans as (
  select m.conversation_id, count(*) as orphan_count
  from messages m
  left join conversation_threads t on t.conversation_id = m.conversation_id
  where t.conversation_id is null
  group by m.conversation_id
),
duplicates as (
  select sender_account_id, client_msg_id, count(*) as row_count
  from messages
  group by sender_account_id, client_msg_id
  having count(*) > 1
),
missing_sender_state as (
  select m.sender_account_id, m.conversation_id, count(*) as message_count
  from messages m
  left join user_conversation_states s
    on s.account_id = m.sender_account_id
   and s.conversation_id = m.conversation_id
  where s.account_id is null
  group by m.sender_account_id, m.conversation_id
)
select 'thread_max_seq_mismatch' as check_name,
       conversation_id as subject,
       ('thread_max_seq=' || max_seq || ' messages_max_seq=' || actual_max) as detail
from thread_max
where max_seq <> actual_max

union all

select 'seq_gap',
       conversation_id,
       ('rows=' || row_count || ' range=' || min_seq || '..' || max_seq)
from gaps

union all

select 'unread_out_of_range',
       conversation_id,
       ('account=' || account_id || ' last_read_seq=' || last_read_seq || ' max_seq=' || max_seq)
from unread

union all

select 'last_message_id_mismatch',
       conversation_id,
       ('thread_last_message_id=' || last_message_id || ' actual=' || actual_last_message_id)
from last_message
where last_message_id <> actual_last_message_id

union all

select 'orphan_messages',
       conversation_id,
       ('count=' || orphan_count)
from orphans

union all

select 'duplicate_client_msg_id',
       sender_account_id,
       ('client_msg_id=' || client_msg_id || ' count=' || row_count)
from duplicates

union all

select 'missing_sender_state',
       conversation_id,
       ('sender=' || sender_account_id || ' messages=' || message_count)
from missing_sender_state

order by check_name, subject;
