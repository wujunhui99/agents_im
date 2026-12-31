package model

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// ConversationSeqState 是单个会话的 seq 同步视图（threads + states + 末条消息 的 join 投影）。
type ConversationSeqState struct {
	ConversationID string
	MaxSeq         int64
	HasReadSeq     int64
	UnreadCount    int64
	MaxSeqTime     int64
	LastMessage    *Messages
}

func (s ConversationSeqState) Clone() ConversationSeqState {
	if s.LastMessage != nil {
		last := *s.LastMessage
		s.LastMessage = &last
	}
	return s
}

// conversationStateRow 映射 QuerySeqState 的 join 投影（非单表行）。
type conversationStateRow struct {
	ConversationID  string       `db:"conversation_id"`
	MaxSeq          int64        `db:"max_seq"`
	HasReadSeq      int64        `db:"has_read_seq"`
	VisibleStartSeq int64        `db:"visible_start_seq"`
	MaxSeqTime      sql.NullTime `db:"max_seq_time"`
	LastMessageID   string       `db:"last_message_id"`
	UpdatedAt       time.Time    `db:"updated_at"`
	// UnreadCount is the number of peer-authored messages above the read
	// watermark and inside the visibility window. It is computed by SQL so a
	// sender's own messages never count as unread.
	UnreadCount int64 `db:"unread_count"`
}

var _ UserConversationStatesModel = (*customUserConversationStatesModel)(nil)

type (
	// UserConversationStatesModel is an interface to be customized, add more methods here,
	// and implement the added methods in customUserConversationStatesModel.
	UserConversationStatesModel interface {
		userConversationStatesModel
		// WithSession 返回绑定到给定事务 session 的 model。
		WithSession(session sqlx.Session) UserConversationStatesModel
		// Transact 暴露事务入口，事务边界由 Logic 层控制。
		Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error

		// UpsertVisible 为可见成员建/补 user_conversation_states 行（首建写 visible_start_seq）。
		// Deprecated: 写路径改用 InsertStates + AdvanceReadSeq（首建 + 发送者推进）。
		UpsertVisible(ctx context.Context, userIDs []string, conversationID string, visibleStartSeq int64) error
		// UpsertSenderRead 把发送者的已读 seq 推进到刚写入的 seq（首建 visible_start=0）。
		// Deprecated: 写路径改用 InsertStates + AdvanceReadSeq（首建 + 发送者推进）。
		UpsertSenderRead(ctx context.Context, senderID, conversationID string, seq int64) error
		// InsertStates 用一条多行 INSERT ... ON CONFLICT DO NOTHING 为一批
		// (account_id, conversation_id) 建首批状态行（issue #704 P1 lazy-state）。
		// 已存在的行保持原样：不写新版本、不产生新 WAL。rows 必须按
		// (account_id, conversation_id) 去重。
		InsertStates(ctx context.Context, rows []StateInsert) error
		// AdvanceReadSeq 把已读水位推进到 max(last_read_seq, seq)。
		// 只更新已存在的行；greatest 使重复/乱序调用天然幂等，不会回退。
		//
		// Deprecated: 写路径（stateapply）不再调用它。send_message 不得推进
		// 发送者的已读水位（issue #704 MCP e2e B1）：未读只能由
		// mark_conversation_read 推进。保留该方法是给显式的高级调用方/测试使用。
		AdvanceReadSeq(ctx context.Context, userID, conversationID string, seq int64) error
		// RepairDirect 为单聊补建当前用户的可见状态行（visible_start 归零修复）。
		RepairDirect(ctx context.Context, userID, conversationID string) error
		// RepairAllDirect 为当前用户所有单聊会话补建可见状态行。
		RepairAllDirect(ctx context.Context, userID string) error
		// ListConversationIDs 返回用户有状态行的会话 id（按 updated_at 倒序）。
		ListConversationIDs(ctx context.Context, userID string) ([]string, error)
		// LockReadState FOR UPDATE 读取 (last_read_seq, visible_start_seq, max_seq)；不存在返回 ErrNotFound。
		LockReadState(ctx context.Context, userID, conversationID string) (ReadStateBounds, error)
		// AdvanceLastReadSeq 把 last_read_seq 推进到 greatest(current, seq, visible_start_seq)。
		AdvanceLastReadSeq(ctx context.Context, userID, conversationID string, seq int64) error
		// UserScopedBounds 读取用户视角的 (max_seq, visible_start_seq)；不存在返回 ErrNotFound。
		UserScopedBounds(ctx context.Context, userID, conversationID string) (ReadStateBounds, error)
		// QuerySeqState 返回单个会话的 seq 同步视图（join threads + states + last message）。
		// unread_count 由相关子查询统计「seq > last_read_seq 且 seq >= visible_start_seq
		// 且 sender_account_id != 当前用户」的消息数，因此本人消息不计入未读。
		QuerySeqState(ctx context.Context, userID, conversationID string) (ConversationSeqState, error)
		// QuerySeqStates 一次分组查询返回多个会话的 seq 同步视图，避免 N+1。
		// 入参为空的返回 nil；返回行只包含「线程 + 状态行都存在」的会话。
		QuerySeqStates(ctx context.Context, userID string, conversationIDs []string) ([]ConversationSeqState, error)
	}

	// StateInsert 是待首建的一条用户会话状态行（issue #704 P1 lazy-state）。
	//
	// 写路径只为「本批第一次出现」的 (account_id, conversation_id) 建行：
	//
	//   - last_read_seq 恒为 0（写路径不再推进任何人的已读水位，见 B1）；
	//   - visible_start_seq 取该用户在本批首次出现事件之前的最大 seq（群聊
	//     seq-1、单聊 0），也就是「该用户从哪条开始可见」：新成员不计入历史
	//     未读，但本批消息仍在可见边界之内。
	//
	// 已存在的行不会因为后续消息再被写一次（ON CONFLICT DO NOTHING），这是消除
	// 「每条消息 N 行状态更新」写放大的关键。
	StateInsert struct {
		UserID          string
		ConversationID  string
		VisibleStartSeq int64
	}

	// ReadStateBounds 聚合一次读取里需要的 seq 边界。
	ReadStateBounds struct {
		HasReadSeq      int64
		MaxSeq          int64
		VisibleStartSeq int64
	}

	customUserConversationStatesModel struct {
		*defaultUserConversationStatesModel
	}
)

// NewUserConversationStatesModel returns a model for the database table.
func NewUserConversationStatesModel(conn sqlx.SqlConn) UserConversationStatesModel {
	return &customUserConversationStatesModel{
		defaultUserConversationStatesModel: newUserConversationStatesModel(conn),
	}
}

func (m *customUserConversationStatesModel) WithSession(session sqlx.Session) UserConversationStatesModel {
	return NewUserConversationStatesModel(sqlx.NewSqlConnFromSession(session))
}

func (m *customUserConversationStatesModel) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return m.conn.TransactCtx(ctx, fn)
}

func (m *customUserConversationStatesModel) UpsertVisible(ctx context.Context, userIDs []string, conversationID string, visibleStartSeq int64) error {
	for _, userID := range userIDs {
		if _, err := m.conn.ExecCtx(ctx, `
insert into user_conversation_states (account_id, conversation_id, last_read_seq, visible_start_seq)
values ($1, $2, $3, $3)
on conflict (account_id, conversation_id) do update
set updated_at = now()
`, userID, conversationID, visibleStartSeq); err != nil {
			return err
		}
	}
	return nil
}

func (m *customUserConversationStatesModel) UpsertSenderRead(ctx context.Context, senderID, conversationID string, seq int64) error {
	_, err := m.conn.ExecCtx(ctx, `
insert into user_conversation_states (account_id, conversation_id, last_read_seq, visible_start_seq)
values ($1, $2, $3, 0)
on conflict (account_id, conversation_id) do update
set last_read_seq = greatest(user_conversation_states.last_read_seq, excluded.last_read_seq),
    updated_at = now()
`, senderID, conversationID, seq)
	return err
}

// insertStatesPrefix / insertStatesSuffix bracket the generated multi-row VALUES
// list. The statement never updates an existing row: a recipient's state row is
// written once (first message) and then left alone, which is what removes the
// per-message N-row write amplification.
const (
	insertStatesPrefix = `insert into user_conversation_states (account_id, conversation_id, last_read_seq, visible_start_seq) values `
	insertStatesSuffix = ` on conflict (account_id, conversation_id) do nothing`
)

// stateInsertChunkRows caps how many rows go into one INSERT statement. Every row
// carries 3 bind parameters, so 5000 rows = 15000 parameters, comfortably below
// Postgres' 65535 parameter limit even for batches that contain a very large
// group. A batch larger than this is split into several statements inside the
// same transaction (still O(rows/5000) round trips instead of O(rows)).
const stateInsertChunkRows = 5000

// buildInsertStatesQuery generates `($1,$2,0,$3), ($4,$5,0,$6), ...` for rowCount
// rows. Only the row count is interpolated, never caller data.
func buildInsertStatesQuery(rowCount int) string {
	var b strings.Builder
	b.Grow(len(insertStatesPrefix) + len(insertStatesSuffix) + rowCount*18)
	b.WriteString(insertStatesPrefix)
	for i := 0; i < rowCount; i++ {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "($%d, $%d, 0, $%d)", i*3+1, i*3+2, i*3+3)
	}
	b.WriteString(insertStatesSuffix)
	return b.String()
}

// advanceReadSeqQuery advances a sender's read pointer. greatest(...) makes the
// write monotonic, so replaying an old batch can never rewind it. Only an
// existing row is updated; the sender's row was created by InsertStates in the
// same transaction.
const advanceReadSeqQuery = `
update user_conversation_states
set last_read_seq = greatest(last_read_seq, $3),
    updated_at = now()
where account_id = $1 and conversation_id = $2
`

// stateInsertChunks splits rows into the statements InsertStates sends. Every
// statement stays at or below stateInsertChunkRows (and therefore the bind
// parameter cap); a batch of 200 rows is one chunk, a batch of 12000 rows is
// 5000 + 5000 + 2000 inside the SAME transaction.
func stateInsertChunks(rows []StateInsert) [][]StateInsert {
	if len(rows) == 0 {
		return nil
	}
	chunks := make([][]StateInsert, 0, (len(rows)+stateInsertChunkRows-1)/stateInsertChunkRows)
	for start := 0; start < len(rows); start += stateInsertChunkRows {
		end := start + stateInsertChunkRows
		if end > len(rows) {
			end = len(rows)
		}
		chunks = append(chunks, rows[start:end])
	}
	return chunks
}

// InsertStates writes the batch's first-insert state rows. Rows are chunked to
// stay under the bind-parameter limit; every statement is ON CONFLICT DO NOTHING,
// so an existing row costs no row version and no WAL.
func (m *customUserConversationStatesModel) InsertStates(ctx context.Context, rows []StateInsert) error {
	for _, chunk := range stateInsertChunks(rows) {
		args := make([]any, 0, len(chunk)*3)
		for _, row := range chunk {
			args = append(args, row.UserID, row.ConversationID, row.VisibleStartSeq)
		}
		if _, err := m.conn.ExecCtx(ctx, buildInsertStatesQuery(len(chunk)), args...); err != nil {
			return err
		}
	}
	return nil
}

// AdvanceReadSeq advances one sender's read pointer. updated_at is bumped so the
// sender's own conversation-list recency still reflects their sends; recipients'
// updated_at is intentionally not rewritten anymore.
func (m *customUserConversationStatesModel) AdvanceReadSeq(ctx context.Context, userID, conversationID string, seq int64) error {
	_, err := m.conn.ExecCtx(ctx, advanceReadSeqQuery, userID, conversationID, seq)
	return err
}

func (m *customUserConversationStatesModel) RepairDirect(ctx context.Context, userID, conversationID string) error {
	_, err := m.conn.ExecCtx(ctx, `
insert into user_conversation_states (account_id, conversation_id, last_read_seq, visible_start_seq)
select $1, t.conversation_id, 0, 0
from conversation_threads t
where t.conversation_id = $2
  and t.conversation_type = $3
  and (t.single_account_a = $1 or t.single_account_b = $1)
on conflict (account_id, conversation_id) do update
set visible_start_seq = 0,
    updated_at = case
      when user_conversation_states.visible_start_seq <> 0 then now()
      else user_conversation_states.updated_at
    end
where user_conversation_states.visible_start_seq <> 0
`, userID, conversationID, ConversationTypeSingle)
	return err
}

func (m *customUserConversationStatesModel) RepairAllDirect(ctx context.Context, userID string) error {
	_, err := m.conn.ExecCtx(ctx, `
insert into user_conversation_states (account_id, conversation_id, last_read_seq, visible_start_seq)
select $1, t.conversation_id, 0, 0
from conversation_threads t
where t.conversation_type = $2
  and (t.single_account_a = $1 or t.single_account_b = $1)
on conflict (account_id, conversation_id) do update
set visible_start_seq = 0,
    updated_at = case
      when user_conversation_states.visible_start_seq <> 0 then now()
      else user_conversation_states.updated_at
    end
where user_conversation_states.visible_start_seq <> 0
`, userID, ConversationTypeSingle)
	return err
}

func (m *customUserConversationStatesModel) ListConversationIDs(ctx context.Context, userID string) ([]string, error) {
	var ids []string
	if err := m.conn.QueryRowsCtx(ctx, &ids, `
select s.conversation_id
from user_conversation_states s
join conversation_threads t on t.conversation_id = s.conversation_id
where s.account_id = $1
order by coalesce(t.last_message_at, t.updated_at) desc, s.conversation_id asc
`, userID); err != nil {
		return nil, err
	}
	return ids, nil
}

func (m *customUserConversationStatesModel) LockReadState(ctx context.Context, userID, conversationID string) (ReadStateBounds, error) {
	var row struct {
		HasReadSeq      int64 `db:"last_read_seq"`
		VisibleStartSeq int64 `db:"visible_start_seq"`
		MaxSeq          int64 `db:"max_seq"`
	}
	if err := m.conn.QueryRowCtx(ctx, &row, `
select s.last_read_seq, s.visible_start_seq, t.max_seq
from user_conversation_states s
join conversation_threads t on t.conversation_id = s.conversation_id
where s.account_id = $1 and s.conversation_id = $2
for update
`, userID, conversationID); err != nil {
		return ReadStateBounds{}, err
	}
	return ReadStateBounds{HasReadSeq: row.HasReadSeq, MaxSeq: row.MaxSeq, VisibleStartSeq: row.VisibleStartSeq}, nil
}

func (m *customUserConversationStatesModel) AdvanceLastReadSeq(ctx context.Context, userID, conversationID string, seq int64) error {
	_, err := m.conn.ExecCtx(ctx, `
update user_conversation_states
set last_read_seq = greatest(last_read_seq, $3, visible_start_seq),
    updated_at = now()
where account_id = $1 and conversation_id = $2
`, userID, conversationID, seq)
	return err
}

func (m *customUserConversationStatesModel) UserScopedBounds(ctx context.Context, userID, conversationID string) (ReadStateBounds, error) {
	var row struct {
		MaxSeq          int64 `db:"max_seq"`
		VisibleStartSeq int64 `db:"visible_start_seq"`
	}
	if err := m.conn.QueryRowCtx(ctx, &row, `
select t.max_seq, s.visible_start_seq
from conversation_threads t
join user_conversation_states s on s.conversation_id = t.conversation_id
where s.account_id = $1 and t.conversation_id = $2
`, userID, conversationID); err != nil {
		return ReadStateBounds{}, err
	}
	return ReadStateBounds{MaxSeq: row.MaxSeq, VisibleStartSeq: row.VisibleStartSeq}, nil
}

func (m *customUserConversationStatesModel) QuerySeqState(ctx context.Context, userID, conversationID string) (ConversationSeqState, error) {
	var row conversationStateRow
	if err := m.conn.QueryRowCtx(ctx, &row, `
select t.conversation_id,
       t.max_seq,
       s.last_read_seq as has_read_seq,
       s.visible_start_seq,
       lm.client_send_time as max_seq_time,
       case when t.max_seq > s.visible_start_seq then coalesce(t.last_message_id, '') else '' end as last_message_id,
       s.updated_at,
       (select count(*)
          from messages m
         where m.conversation_id = t.conversation_id
           and m.seq > s.last_read_seq
           and m.seq >= s.visible_start_seq
           and m.sender_account_id <> s.account_id) as unread_count
from conversation_threads t
join user_conversation_states s on s.conversation_id = t.conversation_id
left join messages lm
       on lm.message_id = case when t.last_message_id ~ '^[0-9]+$' then t.last_message_id::bigint end
where s.account_id = $1 and t.conversation_id = $2
`, userID, conversationID); err != nil {
		return ConversationSeqState{}, err
	}

	state := ConversationSeqState{
		ConversationID: row.ConversationID,
		MaxSeq:         row.MaxSeq,
		HasReadSeq:     row.HasReadSeq,
		UnreadCount:    row.UnreadCount,
	}
	if row.MaxSeqTime.Valid {
		state.MaxSeqTime = row.MaxSeqTime.Time.UTC().UnixMilli()
	}
	if row.LastMessageID != "" {
		last, err := m.fetchMessageByID(ctx, row.LastMessageID)
		if err != nil {
			return ConversationSeqState{}, err
		}
		state.LastMessage = last
	}
	return state, nil
}

// QuerySeqStates is the batch form of QuerySeqState: one grouped query computes
// every requested conversation's state (including the peer-only unread count),
// so a reconnect sync does not issue O(conversations) state queries. The
// last-message previews are loaded in a second batched query.
func (m *customUserConversationStatesModel) QuerySeqStates(ctx context.Context, userID string, conversationIDs []string) ([]ConversationSeqState, error) {
	if len(conversationIDs) == 0 {
		return nil, nil
	}
	var rows []conversationStateRow
	if err := m.conn.QueryRowsCtx(ctx, &rows, `
select t.conversation_id,
       t.max_seq,
       s.last_read_seq as has_read_seq,
       s.visible_start_seq,
       lm.client_send_time as max_seq_time,
       case when t.max_seq > s.visible_start_seq then coalesce(t.last_message_id, '') else '' end as last_message_id,
       s.updated_at,
       coalesce(uc.unread_count, 0) as unread_count
from conversation_threads t
join user_conversation_states s on s.conversation_id = t.conversation_id
left join messages lm
       on lm.message_id = case when t.last_message_id ~ '^[0-9]+$' then t.last_message_id::bigint end
left join (
    select m.conversation_id, count(*) as unread_count
    from user_conversation_states us
    join messages m
      on m.conversation_id = us.conversation_id
     and m.seq > us.last_read_seq
     and m.seq >= us.visible_start_seq
     and m.sender_account_id <> us.account_id
    where us.account_id = $1 and us.conversation_id = any($2::text[])
    group by m.conversation_id
) uc on uc.conversation_id = t.conversation_id
where s.account_id = $1 and t.conversation_id = any($2::text[])
`, userID, conversationIDs); err != nil {
		return nil, err
	}

	states := make([]ConversationSeqState, 0, len(rows))
	lastMessageIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		state := ConversationSeqState{
			ConversationID: row.ConversationID,
			MaxSeq:         row.MaxSeq,
			HasReadSeq:     row.HasReadSeq,
			UnreadCount:    row.UnreadCount,
		}
		if row.MaxSeqTime.Valid {
			state.MaxSeqTime = row.MaxSeqTime.Time.UTC().UnixMilli()
		}
		if row.LastMessageID != "" {
			lastMessageIDs = append(lastMessageIDs, row.LastMessageID)
		}
		states = append(states, state)
	}
	if len(lastMessageIDs) == 0 {
		return states, nil
	}
	byID, err := m.fetchMessagesByIDs(ctx, lastMessageIDs)
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		if row.LastMessageID == "" {
			continue
		}
		id, err := strconv.ParseInt(row.LastMessageID, 10, 64)
		if err != nil {
			return nil, sqlx.ErrNotFound
		}
		last, ok := byID[strconv.FormatInt(id, 10)]
		if !ok {
			return nil, sqlx.ErrNotFound
		}
		states[i].LastMessage = last
	}
	return states, nil
}

// fetchMessagesByIDs batch-loads the conversation previews by primary key.
func (m *customUserConversationStatesModel) fetchMessagesByIDs(ctx context.Context, messageIDs []string) (map[string]*Messages, error) {
	ids := make([]int64, 0, len(messageIDs))
	for _, raw := range messageIDs {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return map[string]*Messages{}, nil
	}
	query := fmt.Sprintf(`select %s from messages where message_id = any($1::bigint[])`, messagesRows)
	var rows []Messages
	if err := m.conn.QueryRowsCtx(ctx, &rows, query, ids); err != nil {
		return nil, err
	}
	out := make(map[string]*Messages, len(rows))
	for i := range rows {
		out[strconv.FormatInt(rows[i].MessageId, 10)] = &rows[i]
	}
	return out, nil
}

func (m *customUserConversationStatesModel) fetchMessageByID(ctx context.Context, serverMsgID string) (*Messages, error) {
	query := fmt.Sprintf(`select %s from messages where message_id = $1 limit 1`, messagesRows)
	var resp Messages
	if err := m.conn.QueryRowCtx(ctx, &resp, query, serverMsgID); err != nil {
		return nil, err
	}
	return &resp, nil
}
