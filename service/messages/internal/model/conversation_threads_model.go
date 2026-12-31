package model

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var _ ConversationThreadsModel = (*customConversationThreadsModel)(nil)

type (
	// ConversationThreadsModel is an interface to be customized, add more methods here,
	// and implement the added methods in customConversationThreadsModel.
	ConversationThreadsModel interface {
		conversationThreadsModel
		// WithSession 返回绑定到给定事务 session 的 model。
		WithSession(session sqlx.Session) ConversationThreadsModel
		// Transact 暴露事务入口，事务边界由 Logic 层控制。
		Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error

		// EnsureConversation 幂等创建会话行（ON CONFLICT DO NOTHING）。号段预分配
		// 路径把它与 ReserveSeqRange 分开：行只在该会话第一次领号段时创建，之后
		// 每批只跑一条 update。AllocateSeqRange 也复用它。
		EnsureConversation(ctx context.Context, conversationID string, params UpsertConversationParams) error
		// AllocateSeqRange 确保会话行存在（ON CONFLICT DO NOTHING），并在同一语句内把
		// max_seq 推进 count 后返回**新的 max_seq**（issue #704 P1：一次锁分配一个
		// seq 区间，配合 InsertBatchReturning 的多行插入）。调用方拿到的区间是
		// [返回值 - count + 1, 返回值]，按提交顺序分给本批消息。
		//
		// 必须在写消息的同一事务内调用：`update ... set max_seq = max_seq + $2
		// returning max_seq` 持有行锁，并发事务在 READ COMMITTED 下串行重读最新值，
		// 因此同一会话的 seq 严格单调、无空洞；事务回滚会一并回滚整段自增，失败的
		// 批次不消耗 seq。count=1 即旧的逐条分配语义。
		//
		// 它同时推进 max_seq：未开启号段（SegmentSize=0）时这是唯一的分配路径，
		// max_seq 始终等于最后已写 seq。开启号段后写路径改用 EnsureConversation +
		// ReserveSeqRange + AdvanceMaxSeq，不再走这里。
		AllocateSeqRange(ctx context.Context, conversationID string, params UpsertConversationParams, count int) (lastSeq int64, err error)
		// ReserveSeqRange 领取一段 seq 并返回**预留上界** reserved_seq（issue #704
		// 读路径修复）。SQL 语义为
		//
		//	update conversation_threads
		//	set reserved_seq = greatest(reserved_seq, max_seq) + $2
		//	where conversation_id = $1 returning reserved_seq
		//
		// 调用方拿到的区间是 [返回值 - count + 1, 返回值]。它**不推进 max_seq**：
		// max_seq 只由 AdvanceMaxSeq 在消息真正写入后推进，所以读路径
		// （unreadCount / lastMessage / markRead）看到的仍是最大已写 seq。
		// greatest(reserved_seq, max_seq) 保证**每次预留后** reserved_seq >= max_seq：
		// 回滚到旧版本后 max_seq 会继续推进而 reserved_seq 不变（暂时落后），再次
		// 开启号段时这条语句会自愈，不需要修数据。
		//
		// 必须在写消息的同一事务内调用：行锁使并发分配串行、区间不重叠，事务回滚
		// 也一并回滚这次预留（未提交的号段不会泄漏成永久空洞）。会话行须已存在
		// （先 EnsureConversation）；不存在时返回 ErrNotFound。
		ReserveSeqRange(ctx context.Context, conversationID string, count int) (upper int64, err error)
		// AdvanceMaxSeq 把 max_seq 推进到本批最大已写 seq：`max_seq = greatest(max_seq,
		// $2)`。必须在写消息的同一事务内、多行 insert 之后调用，这样 max_seq 反映的
		// 永远是已提交（或本事务内即将提交）的消息，而不是已预留的号段上界。
		// greatest 让乱序调用（例如不同副本的号段交错提交）不会把水位回退。
		AdvanceMaxSeq(ctx context.Context, conversationID string, seq int64) error
		// UpdateAfterMessage 用 seq 守卫推进 last_message_id / last_message_at（幂等）。
		// 仅当该消息仍是会话末条（max_seq = seq）时才写，因此乱序/重复执行都不会把
		// 预览回退到旧消息；它已从关键路径移入管道异步执行（issue #704 P1）。
		// max_seq 现在是「最大已写 seq」，所以号段开启时本批末条仍能命中；若已被
		// 更晚的批次推进，则本事件是旧消息，跳过是正确的（最后一批的末条会覆盖）。
		UpdateAfterMessage(ctx context.Context, conversationID, serverMsgID string, seq int64, sendTime time.Time) error
		// GetMaxSeq 读取会话 max_seq；会话不存在返回 ErrNotFound。
		GetMaxSeq(ctx context.Context, conversationID string) (int64, error)
		// CountConversations 返回会话总数（admin dashboard 只读，#618）。
		CountConversations(ctx context.Context) (int64, error)
		// ListRecentConversations 按最近活跃倒序返回会话概要（admin dashboard 只读，#618）。
		// 末条消息由调用方按 last_message_id 补全（保持本 model 不跨表）。
		ListRecentConversations(ctx context.Context, limit int) ([]RecentConversation, error)
	}

	// RecentConversation 是 admin dashboard 最近会话列表的投影行（#618）。
	RecentConversation struct {
		ConversationID string `db:"conversation_id"`
		MaxSeq         int64  `db:"max_seq"`
		LastMessageID  string `db:"last_message_id"`
	}

	// UpsertConversationParams 描述会话的不变属性（用于首次创建行）。
	UpsertConversationParams struct {
		ChatType    string
		SingleUserA string
		SingleUserB string
		GroupID     string
	}

	customConversationThreadsModel struct {
		*defaultConversationThreadsModel
	}
)

// NewConversationThreadsModel returns a model for the database table.
func NewConversationThreadsModel(conn sqlx.SqlConn) ConversationThreadsModel {
	return &customConversationThreadsModel{
		defaultConversationThreadsModel: newConversationThreadsModel(conn),
	}
}

func (m *customConversationThreadsModel) WithSession(session sqlx.Session) ConversationThreadsModel {
	return NewConversationThreadsModel(sqlx.NewSqlConnFromSession(session))
}

func (m *customConversationThreadsModel) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return m.conn.TransactCtx(ctx, fn)
}

func (m *customConversationThreadsModel) EnsureConversation(ctx context.Context, conversationID string, params UpsertConversationParams) error {
	conversationType, err := ConversationTypeValue(params.ChatType)
	if err != nil {
		return err
	}
	switch params.ChatType {
	case ChatTypeSingle:
		userA, userB := orderedSingleUsers(params.SingleUserA, params.SingleUserB)
		_, err = m.conn.ExecCtx(ctx, `
insert into conversation_threads (conversation_id, conversation_type, single_account_a, single_account_b)
values ($1, $2, $3, $4)
on conflict (conversation_id) do nothing
`, conversationID, conversationType, userA, userB)
		return err
	case ChatTypeGroup:
		_, err = m.conn.ExecCtx(ctx, `
insert into conversation_threads (conversation_id, conversation_type, group_id)
values ($1, $2, $3)
on conflict (conversation_id) do nothing
`, conversationID, conversationType, params.GroupID)
		return err
	default:
		return apperror.InvalidArgument("chat_type must be single or group")
	}
}

func (m *customConversationThreadsModel) AllocateSeqRange(ctx context.Context, conversationID string, params UpsertConversationParams, count int) (int64, error) {
	if count <= 0 {
		return 0, apperror.InvalidArgument("seq allocation count must be positive")
	}
	if err := m.EnsureConversation(ctx, conversationID, params); err != nil {
		return 0, err
	}

	// 一条语句同时完成行锁、区间分配与推进：并发 UPDATE 在行锁上串行，各自读到
	// 上一个已提交的 max_seq，因此分配出的区间连续且不重复。返回新的 max_seq，
	// 本批的区间是 [maxSeq-count+1, maxSeq]。
	var maxSeq int64
	if err := m.conn.QueryRowCtx(ctx, &maxSeq, `
update conversation_threads
set max_seq = max_seq + $2,
    updated_at = now()
where conversation_id = $1
returning max_seq
`, conversationID, count); err != nil {
		return 0, err
	}
	return maxSeq, nil
}

func (m *customConversationThreadsModel) ReserveSeqRange(ctx context.Context, conversationID string, count int) (int64, error) {
	if count <= 0 {
		return 0, apperror.InvalidArgument("seq reservation count must be positive")
	}
	// greatest(reserved_seq, max_seq) 保证不变量 reserved_seq >= max_seq：新列刚
	// 回填、或旧版本只推进过 max_seq 时，预留水位从这里接上而不会落后。
	// 这条 UPDATE 持有会话行锁，是同会话唯一的串行点；它只推进 reserved_seq，
	// max_seq 留给 AdvanceMaxSeq 在消息写入后推进。
	var reserved int64
	if err := m.conn.QueryRowCtx(ctx, &reserved, `
update conversation_threads
set reserved_seq = greatest(reserved_seq, max_seq) + $2,
    updated_at = now()
where conversation_id = $1
returning reserved_seq
`, conversationID, count); err != nil {
		return 0, err
	}
	return reserved, nil
}

func (m *customConversationThreadsModel) AdvanceMaxSeq(ctx context.Context, conversationID string, seq int64) error {
	if seq < 0 {
		return apperror.InvalidArgument("max_seq cannot be negative")
	}
	_, err := m.conn.ExecCtx(ctx, `
update conversation_threads
set max_seq = greatest(max_seq, $2),
    updated_at = now()
where conversation_id = $1
`, conversationID, seq)
	return err
}

func (m *customConversationThreadsModel) UpdateAfterMessage(ctx context.Context, conversationID, serverMsgID string, seq int64, sendTime time.Time) error {
	// max_seq 是「最大已写 seq」：未开启号段时由 AllocateSeqRange 推进，开启时由
	// 写批次在同一个事务里调用 AdvanceMaxSeq 推进（不再是被预留的号段上界）。因此
	// max_seq = $2 守卫仍然只让真正末条命中；重复/乱序执行都收敛到同一结果，
	// 号段开启后本批末条也能正常更新 last_message_id / last_message_at。
	_, err := m.conn.ExecCtx(ctx, `
update conversation_threads
set last_message_id = $3,
    last_message_at = $4,
    updated_at = now()
where conversation_id = $1 and max_seq = $2
`, conversationID, seq, serverMsgID, sendTime)
	return err
}

func (m *customConversationThreadsModel) GetMaxSeq(ctx context.Context, conversationID string) (int64, error) {
	var maxSeq int64
	err := m.conn.QueryRowCtx(ctx, &maxSeq, `select max_seq from conversation_threads where conversation_id = $1`, conversationID)
	return maxSeq, err
}

func (m *customConversationThreadsModel) CountConversations(ctx context.Context) (int64, error) {
	var count int64
	err := m.conn.QueryRowCtx(ctx, &count, `select count(*) from conversation_threads`)
	return count, err
}

func (m *customConversationThreadsModel) ListRecentConversations(ctx context.Context, limit int) ([]RecentConversation, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	var rows []RecentConversation
	err := m.conn.QueryRowsCtx(ctx, &rows, `
select conversation_id,
       max_seq,
       coalesce(last_message_id, '') as last_message_id
from conversation_threads
order by coalesce(last_message_at, updated_at) desc, conversation_id asc
limit $1
`, limit)
	if err != nil {
		return nil, err
	}
	return rows, nil
}
