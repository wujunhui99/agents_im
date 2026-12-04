package redisstore

import "github.com/redis/go-redis/v9"

// The scripts below are the only writers of the seq/message/idempotency state.
// They are written for a standalone Redis (all keys of one conversation are
// passed explicitly; no Redis Cluster cross-slot EVAL).

// appendScript appends one message atomically.
//
// KEYS: 1 seq, 2 conv hash, 3 convs zset, 4 msg hash, 5 msg seqs zset,
//
//	6 idempotency key, 7 message-id index hash, 8 global message counter.
//
// ARGV: 1 chat_type, 2 single_user_a, 3 single_user_b, 4 group_id,
//
//	5 message_id, 6 payload_hash, 7 message JSON (seq still 0),
//	8 send_time millis, 9 now millis, 10 conversation_id.
//
// Returns {status, message JSON}: 0 fresh, 1 deduplicated, 2 conflict,
// 3 a broken message-id index (server-side defect).
var appendScript = redis.NewScript(`
local existing = redis.call('GET', KEYS[6])
if existing then
  local eid = string.match(existing, '^([^|]+)')
  local ehash = string.match(existing, '|(.+)$')
  if ehash and ehash ~= ARGV[6] then return {2, ''} end
  local ejson = ''
  local loc = redis.call('HGET', KEYS[7], eid)
  if loc then
    local sep = string.char(31)
    local pos = string.find(loc, sep, 1, true)
    if pos and string.sub(loc, 1, pos - 1) == ARGV[10] then
      local eseq = string.sub(loc, pos + 1)
      ejson = redis.call('HGET', KEYS[4], eseq) or ''
    end
  end
  if ejson == '' then return {3, ''} end
  return {1, ejson}
end

if redis.call('HEXISTS', KEYS[2], 'chat_type') == 0 then
  redis.call('HSET', KEYS[2],
    'chat_type', ARGV[1],
    'single_user_a', ARGV[2],
    'single_user_b', ARGV[3],
    'group_id', ARGV[4],
    'created_at', ARGV[9],
    'updated_at', ARGV[9])
end

local cur = tonumber(redis.call('GET', KEYS[1]) or '0')
local max = tonumber(redis.call('HGET', KEYS[2], 'max_seq') or '0')
if cur < max then cur = max end
local seq = cur + 1
redis.call('SET', KEYS[1], seq)

local written = string.gsub(ARGV[7], '"seq":0', '"seq":' .. seq, 1)
redis.call('HSET', KEYS[4], seq, written)
redis.call('ZADD', KEYS[5], seq, seq)

local sep = string.char(31)
redis.call('HSET', KEYS[7], ARGV[5], ARGV[10] .. sep .. seq)
redis.call('SET', KEYS[6], ARGV[5] .. '|' .. ARGV[6])
redis.call('HSET', KEYS[2],
  'max_seq', seq,
  'last_message_id', ARGV[5],
  'last_message_at', ARGV[8],
  'updated_at', ARGV[9])
redis.call('ZADD', KEYS[3], ARGV[8], ARGV[10])
redis.call('INCR', KEYS[8])
return {0, written}
`)

// appendBatchScript appends one conversation's ordered messages atomically:
// idempotency resolution for the whole batch happens before any write, so a
// conflict leaves nothing behind, and fresh messages receive one contiguous seq
// range in input order (duplicates in the batch share their leader's row).
//
// KEYS: 1 seq, 2 conv hash, 3 convs zset, 4 msg hash, 5 msg seqs zset,
//
//	6 message-id index hash, 7 global message counter, 7+i idem key of message i.
//
// ARGV: 1 chat_type, 2 single_user_a, 3 single_user_b, 4 group_id, 5 count,
//
//	6 now millis, 7 conversation_id, then per message i:
//	7+(i-1)*4+1 message_id, +2 payload_hash, +3 message JSON, +4 send millis.
//
// Returns a flat {status, JSON} list in input order (0 fresh, 1 dedup, 2/3
// conflict/broken index followed by the offending index).
var appendBatchScript = redis.NewScript(`
local n = tonumber(ARGV[5])
local convID = ARGV[7]
local now = ARGV[6]
local sep = string.char(31)

if redis.call('HEXISTS', KEYS[2], 'chat_type') == 0 then
  redis.call('HSET', KEYS[2],
    'chat_type', ARGV[1],
    'single_user_a', ARGV[2],
    'single_user_b', ARGV[3],
    'group_id', ARGV[4],
    'created_at', now,
    'updated_at', now)
end

local keyToEntry = {}
local entries = {}
local selfEntry = {}
local status = {}
local dedupeJSON = {}
local leaderEntry = {}

for i = 1, n do
  local base = 7 + (i - 1) * 4
  local id = ARGV[base + 1]
  local hash = ARGV[base + 2]
  local json = ARGV[base + 3]
  local send = ARGV[base + 4]
  local idemKey = KEYS[7 + i]
  local existing = redis.call('GET', idemKey)
  if existing then
    local eid = string.match(existing, '^([^|]+)')
    local ehash = string.match(existing, '|(.+)$')
    if ehash and ehash ~= hash then return {2, i} end
    local ejson = ''
    local loc = redis.call('HGET', KEYS[6], eid)
    if loc then
      local pos = string.find(loc, sep, 1, true)
      if pos and string.sub(loc, 1, pos - 1) == convID then
        local eseq = string.sub(loc, pos + 1)
        ejson = redis.call('HGET', KEYS[4], eseq) or ''
      end
    end
    if ejson == '' then return {3, i} end
    status[i] = 1
    dedupeJSON[i] = ejson
  elseif keyToEntry[idemKey] then
    local entry = keyToEntry[idemKey]
    if entry.hash ~= hash then return {2, i} end
    status[i] = 1
    leaderEntry[i] = entry
  else
    local entry = {id = id, hash = hash, json = json, send = send, index = i, final = ''}
    keyToEntry[idemKey] = entry
    entries[#entries + 1] = entry
    selfEntry[i] = entry
    status[i] = 0
  end
end

local seq = tonumber(redis.call('GET', KEYS[1]) or '0')
local max = tonumber(redis.call('HGET', KEYS[2], 'max_seq') or '0')
if seq < max then seq = max end

local lastID = ''
local lastSend = now
for _, entry in ipairs(entries) do
  seq = seq + 1
  local written = string.gsub(entry.json, '"seq":0', '"seq":' .. seq, 1)
  entry.final = written
  redis.call('HSET', KEYS[4], seq, written)
  redis.call('ZADD', KEYS[5], seq, seq)
  redis.call('HSET', KEYS[6], entry.id, convID .. sep .. seq)
  redis.call('SET', KEYS[7 + entry.index], entry.id .. '|' .. entry.hash)
  redis.call('INCR', KEYS[7])
  lastID = entry.id
  lastSend = entry.send
end

if #entries > 0 then
  redis.call('SET', KEYS[1], seq)
  redis.call('HSET', KEYS[2],
    'max_seq', seq,
    'last_message_id', lastID,
    'last_message_at', lastSend,
    'updated_at', now)
  redis.call('ZADD', KEYS[3], lastSend, convID)
end

local out = {}
for i = 1, n do
  local payload = dedupeJSON[i]
  if status[i] == 0 then
    payload = selfEntry[i].final
  elseif payload == nil then
    payload = leaderEntry[i].final
  end
  out[#out + 1] = status[i]
  out[#out + 1] = payload
end
return out
`)

// ensureStateScript creates a missing state row with the given visibility
// boundary and registers it in the user's state set. An existing row is left
// untouched (first insert wins, replay-safe).
//
// KEYS: 1 state hash, 2 user state set.
// ARGV: 1 visible_start_seq, 2 now millis, 3 conversation_id.
var ensureStateScript = redis.NewScript(`
if redis.call('HEXISTS', KEYS[1], 'visible_start_seq') == 0 then
  redis.call('HSET', KEYS[1],
    'last_read_seq', 0,
    'visible_start_seq', ARGV[1],
    'updated_at', ARGV[2])
  redis.call('SADD', KEYS[2], ARGV[3])
end
return 1
`)

// repairStateScript is the single-chat visibility repair: create a missing row
// with visible_start_seq = 0, or reset an existing non-zero boundary to 0.
//
// KEYS: 1 state hash, 2 user state set.
// ARGV: 1 now millis, 2 conversation_id.
var repairStateScript = redis.NewScript(`
if redis.call('HEXISTS', KEYS[1], 'visible_start_seq') == 0 then
  redis.call('HSET', KEYS[1],
    'last_read_seq', 0,
    'visible_start_seq', 0,
    'updated_at', ARGV[1])
  redis.call('SADD', KEYS[2], ARGV[2])
else
  local visible = tonumber(redis.call('HGET', KEYS[1], 'visible_start_seq') or '0')
  if visible ~= 0 then
    redis.call('HSET', KEYS[1], 'visible_start_seq', 0, 'updated_at', ARGV[1])
  end
end
return 1
`)

// advanceStateScript moves the read watermark forward monotonically, clamped to
// the visibility boundary. A missing state row is a no-op (the mark-read use
// case materialises it first).
//
// KEYS: 1 state hash.
// ARGV: 1 requested seq, 2 now millis.
var advanceStateScript = redis.NewScript(`
if redis.call('HEXISTS', KEYS[1], 'visible_start_seq') == 0 then return 0 end
local cur = tonumber(redis.call('HGET', KEYS[1], 'last_read_seq') or '0')
local visible = tonumber(redis.call('HGET', KEYS[1], 'visible_start_seq') or '0')
local target = tonumber(ARGV[1])
if target < visible then target = visible end
if target > cur then cur = target end
redis.call('HSET', KEYS[1], 'last_read_seq', cur, 'updated_at', ARGV[2])
return cur
`)
