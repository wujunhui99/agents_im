package model

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var _ MessagesModel = (*customMessagesModel)(nil)

// IdempotencyKey is the messages table's idempotency key:
// unique (sender_account_id, client_msg_id).
type IdempotencyKey struct {
	SenderID    string
	ClientMsgID string
}

type (
	// MessagesModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMessagesModel.
	MessagesModel interface {
		messagesModel
		// WithSession 返回绑定到给定事务 session 的 model，供 Logic 层在事务内复用。
		WithSession(session sqlx.Session) MessagesModel
		// Transact 暴露事务入口，事务边界由 Logic 层控制（Model 不自行编排业务事务）。
		Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error

		// FindBySenderClient 按 (sender_account_id, client_msg_id) 幂等键查消息；不存在返回 ErrNotFound。
		FindBySenderClient(ctx context.Context, senderID, clientMsgID string) (*Messages, error)
		// FindByIdempotencyKeys 一次 SQL 批量查幂等键对应的已存在消息（issue #704 P1 批量写）。
		// 命中返回 map；未命中的键不出现在 map 里。空入参返回空 map（不发 SQL）。
		FindByIdempotencyKeys(ctx context.Context, keys []IdempotencyKey) (map[IdempotencyKey]*Messages, error)
		// InsertReturning 插入一行 messages（content 走 ::jsonb）并返回插入后的完整行。
		// 调用方需先填好 int 枚举列、jsonb content、seq、payload_hash、client_send_time。
		InsertReturning(ctx context.Context, data *Messages) (*Messages, error)
		// InsertBatchReturning 一次多行插入 messages 并返回插入后的完整行（issue #704 P1）。
		// 一条 SQL：insert ... values (...),(...) returning ...。返回顺序不保证与入参一致，
		// 调用方按 message_id 对账。任一行失败整条语句失败（由外层事务整体回滚）。
		InsertBatchReturning(ctx context.Context, rows []*Messages) ([]*Messages, error)
		// GetMessagesInRange 按 seq 区间分页拉取，返回 (消息, isEnd, nextSeq)。
		GetMessagesInRange(ctx context.Context, conversationID string, fromSeq, toSeq, maxSeq int64, limit int, order string) ([]*Messages, bool, int64, error)
		// CountMessages 返回消息总数（admin dashboard 只读，#618）。
		CountMessages(ctx context.Context) (int64, error)
	}

	customMessagesModel struct {
		*defaultMessagesModel
	}
)

// NewMessagesModel returns a model for the database table.
func NewMessagesModel(conn sqlx.SqlConn) MessagesModel {
	return &customMessagesModel{
		defaultMessagesModel: newMessagesModel(conn),
	}
}

func (m *customMessagesModel) WithSession(session sqlx.Session) MessagesModel {
	return NewMessagesModel(sqlx.NewSqlConnFromSession(session))
}

func (m *customMessagesModel) CountMessages(ctx context.Context) (int64, error) {
	var count int64
	err := m.conn.QueryRowCtx(ctx, &count, fmt.Sprintf(`select count(*) from %s`, m.table))
	return count, err
}

func (m *customMessagesModel) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return m.conn.TransactCtx(ctx, fn)
}

func (m *customMessagesModel) FindBySenderClient(ctx context.Context, senderID, clientMsgID string) (*Messages, error) {
	query := fmt.Sprintf(`select %s from %s where sender_account_id = $1 and client_msg_id = $2 limit 1`, messagesRows, m.table)
	var resp Messages
	switch err := m.conn.QueryRowCtx(ctx, &resp, query, senderID, clientMsgID); err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customMessagesModel) InsertReturning(ctx context.Context, data *Messages) (*Messages, error) {
	if strings.TrimSpace(data.PublicId) == "" {
		publicID, err := publicid.New(publicid.KindMsg)
		if err != nil {
			return nil, err
		}
		data.PublicId = publicID
	}
	query := fmt.Sprintf(`insert into %s (
	  message_id, public_id, client_msg_id, sender_account_id, conversation_id, seq, conversation_type,
	  receiver_account_id, group_id, content_type, content, message_origin, agent_account_id,
	  trigger_message_id, agent_run_id, allow_recursive_trigger, payload_hash, client_send_time
)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb, $12, $13, $14, $15, $16, $17, $18)
returning %s`, m.table, messagesRows)
	var resp Messages
	if err := m.conn.QueryRowCtx(ctx, &resp, query,
		data.MessageId, data.PublicId, data.ClientMsgId, data.SenderAccountId, data.ConversationId, data.Seq, data.ConversationType,
		data.ReceiverAccountId, data.GroupId, data.ContentType, data.Content, data.MessageOrigin, data.AgentAccountId,
		data.TriggerMessageId, data.AgentRunId, data.AllowRecursiveTrigger, data.PayloadHash, data.ClientSendTime); err != nil {
		return nil, err
	}
	return &resp, nil
}

// InsertBatchReturning inserts every row in ONE statement so the caller's
// transaction commits the whole group commit atomically: any violating row fails
// the statement and the surrounding transaction rolls back the seq range too.
func (m *customMessagesModel) InsertBatchReturning(ctx context.Context, rows []*Messages) ([]*Messages, error) {
	if len(rows) == 0 {
		return nil, nil
	}

	values := make([]string, 0, len(rows))
	args := make([]any, 0, len(rows)*18)
	for i, row := range rows {
		if row == nil {
			return nil, fmt.Errorf("insert batch row %d is nil", i)
		}
		if strings.TrimSpace(row.PublicId) == "" {
			publicID, err := publicid.New(publicid.KindMsg)
			if err != nil {
				return nil, err
			}
			row.PublicId = publicID
		}
		clause, next := appendMessageValues(args, row, len(args)+1)
		values = append(values, clause)
		args = next
	}

	query := fmt.Sprintf(`insert into %s (
  message_id, public_id, client_msg_id, sender_account_id, conversation_id, seq, conversation_type,
  receiver_account_id, group_id, content_type, content, message_origin, agent_account_id,
  trigger_message_id, agent_run_id, allow_recursive_trigger, payload_hash, client_send_time
)
values %s
returning %s`, m.table, strings.Join(values, ", "), messagesRows)
	var inserted []*Messages
	if err := m.conn.QueryRowsCtx(ctx, &inserted, query, args...); err != nil {
		return nil, err
	}
	return inserted, nil
}

// appendMessageValues appends one `($n, ..., $n+17)` tuple plus its args.
// content is cast with ::jsonb so pgx sends the JSON text as jsonb, matching
// InsertReturning's wire shape.
func appendMessageValues(args []any, data *Messages, start int) (string, []any) {
	placeholders := make([]string, 0, 18)
	for i := 0; i < 18; i++ {
		placeholder := fmt.Sprintf("$%d", start+i)
		if i == 10 { // content
			placeholder += "::jsonb"
		}
		placeholders = append(placeholders, placeholder)
	}
	args = append(args,
		data.MessageId, data.PublicId, data.ClientMsgId, data.SenderAccountId, data.ConversationId, data.Seq, data.ConversationType,
		data.ReceiverAccountId, data.GroupId, data.ContentType, data.Content, data.MessageOrigin, data.AgentAccountId,
		data.TriggerMessageId, data.AgentRunId, data.AllowRecursiveTrigger, data.PayloadHash, data.ClientSendTime)
	return "(" + strings.Join(placeholders, ", ") + ")", args
}

// FindByIdempotencyKeys resolves the batch's already-committed messages in one
// SQL round trip, so a replay (or a duplicate inside the batch) never has to rely
// on a unique-violation retry.
func (m *customMessagesModel) FindByIdempotencyKeys(ctx context.Context, keys []IdempotencyKey) (map[IdempotencyKey]*Messages, error) {
	found := make(map[IdempotencyKey]*Messages, len(keys))
	if len(keys) == 0 {
		return found, nil
	}

	pairs := make([]string, 0, len(keys))
	args := make([]any, 0, len(keys)*2)
	for _, key := range keys {
		pairs = append(pairs, fmt.Sprintf("($%d, $%d)", len(args)+1, len(args)+2))
		args = append(args, key.SenderID, key.ClientMsgID)
	}
	query := fmt.Sprintf(`select %s from %s
where (sender_account_id, client_msg_id) in (%s)`, messagesRows, m.table, strings.Join(pairs, ", "))
	var rows []*Messages
	if err := m.conn.QueryRowsCtx(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	for _, row := range rows {
		found[IdempotencyKey{SenderID: row.SenderAccountId, ClientMsgID: row.ClientMsgId}] = row
	}
	return found, nil
}

func (m *customMessagesModel) GetMessagesInRange(ctx context.Context, conversationID string, fromSeq, toSeq, maxSeq int64, limit int, order string) ([]*Messages, bool, int64, error) {
	if toSeq <= 0 || toSeq > maxSeq {
		toSeq = maxSeq
	}
	if fromSeq > toSeq || maxSeq == 0 {
		return []*Messages{}, true, fromSeq, nil
	}
	if order != OrderAsc && order != OrderDesc {
		order = OrderAsc
	}

	query := fmt.Sprintf(`select %s from %s
where conversation_id = $1 and seq >= $2 and seq <= $3
order by seq %s
limit $4`, messagesRows, m.table, order)
	var rows []*Messages
	if err := m.conn.QueryRowsCtx(ctx, &rows, query, conversationID, fromSeq, toSeq, limit+1); err != nil {
		return nil, false, 0, err
	}

	isEnd := true
	if len(rows) > limit {
		isEnd = false
		rows = rows[:limit]
	}

	nextSeq := fromSeq
	if len(rows) > 0 {
		if order == OrderDesc {
			nextSeq = rows[len(rows)-1].Seq - 1
		} else {
			nextSeq = rows[len(rows)-1].Seq + 1
		}
	}
	return rows, isEnd, nextSeq, nil
}

// MessageSendTime 把 (client_send_time, server_received_at) 折叠成毫秒时间戳，
// 复刻旧实现的 coalesce(client_send_time, server_received_at) 语义。
func MessageSendTime(m *Messages) int64 {
	if m == nil {
		return 0
	}
	if m.ClientSendTime.Valid {
		return m.ClientSendTime.Time.UTC().UnixMilli()
	}
	return m.ServerReceivedAt.UTC().UnixMilli()
}

// DecodeMessageContent 还原存库 jsonb 为对外 content 字符串。text 存成 {"text":...}
// 需拆包成纯文本；image/file/at 等结构化 content 原样透传（at 需保留 atUserList 供前端
// 渲染 @ 高亮，不能被 {"text":...} 拆包逻辑吃掉）。
func DecodeMessageContent(contentType int64, content string) string {
	if contentType != ContentTypeTextValue {
		return content
	}
	var textBody struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(content), &textBody); err == nil && textBody.Text != "" {
		return textBody.Text
	}
	return content
}

// EncodeMessageContent 把入站 content 规范成存库 jsonb（text 包成 {"text":...}，其余透传原 JSON）。
func EncodeMessageContent(contentType, content string) (string, error) {
	if contentType == ContentTypeText {
		encoded, err := json.Marshal(struct {
			Text string `json:"text"`
		}{Text: content})
		if err != nil {
			return "", err
		}
		return string(encoded), nil
	}
	var raw json.RawMessage
	if err := json.Unmarshal([]byte(content), &raw); err != nil {
		return "", err
	}
	return string(raw), nil
}
