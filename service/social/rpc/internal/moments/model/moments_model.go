package model

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var _ MomentsModel = (*customMomentsModel)(nil)

// MomentsModel 是「朋友动态」的数据访问接口：动态/图片/点赞/评论四张表。
// 接口暴露出来是为了让 logic 单测注入 fake（不碰真实数据库），生产实现见
// customMomentsModel。事务边界由 logic 控制（需要多表原子写时用 Transact）。
type MomentsModel interface {
	// WithSession 返回绑定到给定事务 session 的 model。
	WithSession(session sqlx.Session) MomentsModel
	// Transact 暴露事务入口。
	Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error

	// CreateMoment 插入一条动态及其图片（同一事务），返回落库后的动态行。
	CreateMoment(ctx context.Context, authorID, content string, visibility int64, mediaIDs []int64) (*Moment, error)
	// ListFeed 按 (created_at, id) 倒序返回 viewer 可见的动态：
	// 本人全部 + 好友的 public/friends 动态。friendIDs 由 logic 从 friendships 关系取得。
	ListFeed(ctx context.Context, viewerID string, friendIDs []string, cursor *FeedCursor, limit int) ([]*Moment, error)
	// FindByPublicID 按 public_id 读取未删除的动态。
	FindByPublicID(ctx context.Context, publicID string) (*Moment, error)
	// FindByID 按内部 id 读取未删除的动态。
	FindByID(ctx context.Context, id int64) (*Moment, error)
	// SoftDelete 软删一条动态（只影响未删除行），返回是否真的删到了。
	SoftDelete(ctx context.Context, id int64) (bool, error)

	// ListMedia 批量读取动态图片，按 (moment_id, position) 升序。
	ListMedia(ctx context.Context, momentIDs []int64) ([]*MomentMedia, error)
	// ListComments 批量读取动态评论，按 (moment_id, created_at, id) 升序；
	// perMoment 限制每条动态返回的评论数（<=0 用默认 50）。
	ListComments(ctx context.Context, momentIDs []int64, perMoment int) ([]*MomentComment, error)
	// LikeCounts 批量返回动态点赞数。
	LikeCounts(ctx context.Context, momentIDs []int64) (map[int64]int32, error)
	// LikedBy 批量返回 viewer 点赞过的动态集合。
	LikedBy(ctx context.Context, momentIDs []int64, viewerID string) (map[int64]bool, error)
	// CommentCounts 批量返回动态评论数。
	CommentCounts(ctx context.Context, momentIDs []int64) (map[int64]int32, error)

	// Like 幂等点赞，返回点赞后的总数。
	Like(ctx context.Context, momentID int64, accountID string) (int32, error)
	// Unlike 幂等取消点赞，返回取消后的总数。
	Unlike(ctx context.Context, momentID int64, accountID string) (int32, error)

	// CreateComment 插入一条评论并返回该动态最新评论总数。
	CreateComment(ctx context.Context, momentID int64, authorID, content string) (*MomentComment, int32, error)
}

type customMomentsModel struct {
	conn sqlx.SqlConn
}

// NewMomentsModel returns a model for the moments tables.
func NewMomentsModel(conn sqlx.SqlConn) MomentsModel {
	return &customMomentsModel{conn: conn}
}

func (m *customMomentsModel) WithSession(session sqlx.Session) MomentsModel {
	return m.withSession(session)
}

// withSession 返回具体类型，供内部事务复用 insert/count 等未导出方法。
func (m *customMomentsModel) withSession(session sqlx.Session) *customMomentsModel {
	return &customMomentsModel{conn: sqlx.NewSqlConnFromSession(session)}
}

func (m *customMomentsModel) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return m.conn.TransactCtx(ctx, fn)
}

const momentRows = `id, public_id, author_id, content, visibility, created_at, updated_at, deleted_at`

func (m *customMomentsModel) CreateMoment(ctx context.Context, authorID, content string, visibility int64, mediaIDs []int64) (*Moment, error) {
	var created *Moment
	err := m.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		tx := m.withSession(session)
		row, err := tx.insertMoment(ctx, authorID, content, visibility)
		if err != nil {
			return err
		}
		if err := tx.insertMedia(ctx, row.Id, mediaIDs); err != nil {
			return err
		}
		created = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

func (m *customMomentsModel) insertMoment(ctx context.Context, authorID, content string, visibility int64) (*Moment, error) {
	query := fmt.Sprintf(`insert into moments (author_id, content, visibility)
values ($1, $2, $3)
returning %s`, momentRows)
	var row Moment
	if err := m.conn.QueryRowCtx(ctx, &row, query, authorID, content, visibility); err != nil {
		return nil, err
	}
	return &row, nil
}

func (m *customMomentsModel) insertMedia(ctx context.Context, momentID int64, mediaIDs []int64) error {
	if len(mediaIDs) == 0 {
		return nil
	}
	values := make([]string, 0, len(mediaIDs))
	args := make([]any, 0, len(mediaIDs)*3)
	for position, mediaID := range mediaIDs {
		base := len(args)
		values = append(values, fmt.Sprintf("($%d, $%d, $%d)", base+1, base+2, base+3))
		args = append(args, momentID, mediaID, position)
	}
	query := "insert into moment_media (moment_id, media_id, position) values " + strings.Join(values, ", ")
	_, err := m.conn.ExecCtx(ctx, query, args...)
	return err
}

func (m *customMomentsModel) ListFeed(ctx context.Context, viewerID string, friendIDs []string, cursor *FeedCursor, limit int) ([]*Moment, error) {
	args := []any{viewerID}
	conditions := []string{"deleted_at is null"}
	authorClause := "author_id = $1"
	if len(friendIDs) > 0 {
		placeholders := make([]string, 0, len(friendIDs))
		for _, friendID := range friendIDs {
			args = append(args, friendID)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
		}
		authorClause = fmt.Sprintf("(author_id = $1 or (visibility in (1, 2) and author_id in (%s)))", strings.Join(placeholders, ", "))
	}
	conditions = append(conditions, authorClause)
	where := strings.Join(conditions, " and ")
	if cursor != nil {
		args = append(args, cursor.CreatedAt, cursor.Id)
		where += fmt.Sprintf(" and (created_at, id) < ($%d, $%d)", len(args)-1, len(args))
	}
	args = append(args, limit)
	query := fmt.Sprintf(`select %s from moments where %s order by created_at desc, id desc limit $%d`,
		momentRows, where, len(args))
	var rows []*Moment
	if err := m.conn.QueryRowsCtx(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	return rows, nil
}

func (m *customMomentsModel) FindByPublicID(ctx context.Context, publicID string) (*Moment, error) {
	query := fmt.Sprintf("select %s from moments where public_id = $1 and deleted_at is null limit 1", momentRows)
	var row Moment
	err := m.conn.QueryRowCtx(ctx, &row, query, publicID)
	switch err {
	case nil:
		return &row, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customMomentsModel) FindByID(ctx context.Context, id int64) (*Moment, error) {
	query := fmt.Sprintf("select %s from moments where id = $1 and deleted_at is null limit 1", momentRows)
	var row Moment
	err := m.conn.QueryRowCtx(ctx, &row, query, id)
	switch err {
	case nil:
		return &row, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customMomentsModel) SoftDelete(ctx context.Context, id int64) (bool, error) {
	query := "update moments set deleted_at = now(), updated_at = now() where id = $1 and deleted_at is null"
	result, err := m.conn.ExecCtx(ctx, query, id)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

func (m *customMomentsModel) ListMedia(ctx context.Context, momentIDs []int64) ([]*MomentMedia, error) {
	if len(momentIDs) == 0 {
		return nil, nil
	}
	query := fmt.Sprintf("select moment_id, media_id, position from moment_media where moment_id in (%s) order by moment_id asc, position asc",
		intPlaceholders(len(momentIDs)))
	var rows []*MomentMedia
	if err := m.conn.QueryRowsCtx(ctx, &rows, query, intArgs(momentIDs)...); err != nil {
		return nil, err
	}
	return rows, nil
}

func (m *customMomentsModel) ListComments(ctx context.Context, momentIDs []int64, perMoment int) ([]*MomentComment, error) {
	if len(momentIDs) == 0 {
		return nil, nil
	}
	if perMoment <= 0 || perMoment > 50 {
		perMoment = 50
	}
	args := intArgs(momentIDs)
	args = append(args, perMoment)
	query := fmt.Sprintf(`select id, public_id, moment_id, author_id, content, created_at, deleted_at from (
  select id, public_id, moment_id, author_id, content, created_at, deleted_at,
         row_number() over (partition by moment_id order by created_at asc, id asc) as rn
  from moment_comments
  where deleted_at is null and moment_id in (%s)
) ranked where rn <= $%d order by moment_id asc, created_at asc, id asc`, intPlaceholders(len(momentIDs)), len(args))
	var rows []*MomentComment
	if err := m.conn.QueryRowsCtx(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	return rows, nil
}

func (m *customMomentsModel) LikeCounts(ctx context.Context, momentIDs []int64) (map[int64]int32, error) {
	return m.countByMoment(ctx, "moment_likes", "", momentIDs)
}

func (m *customMomentsModel) CommentCounts(ctx context.Context, momentIDs []int64) (map[int64]int32, error) {
	return m.countByMoment(ctx, "moment_comments", "deleted_at is null and ", momentIDs)
}

// countByMoment 统计每条的关联行数；extraWhere 是附加过滤（含结尾的 and）。
func (m *customMomentsModel) countByMoment(ctx context.Context, table, extraWhere string, momentIDs []int64) (map[int64]int32, error) {
	out := make(map[int64]int32, len(momentIDs))
	if len(momentIDs) == 0 {
		return out, nil
	}
	query := fmt.Sprintf("select moment_id, count(*) as total from %s where %smoment_id in (%s) group by moment_id",
		table, extraWhere, intPlaceholders(len(momentIDs)))
	var rows []struct {
		MomentId int64 `db:"moment_id"`
		Total    int32 `db:"total"`
	}
	if err := m.conn.QueryRowsCtx(ctx, &rows, query, intArgs(momentIDs)...); err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.MomentId] = row.Total
	}
	return out, nil
}

func (m *customMomentsModel) LikedBy(ctx context.Context, momentIDs []int64, viewerID string) (map[int64]bool, error) {
	out := make(map[int64]bool, len(momentIDs))
	if len(momentIDs) == 0 || viewerID == "" {
		return out, nil
	}
	args := intArgs(momentIDs)
	args = append(args, viewerID)
	query := fmt.Sprintf("select moment_id from moment_likes where moment_id in (%s) and account_id = $%d",
		intPlaceholders(len(momentIDs)), len(args))
	var rows []struct {
		MomentId int64 `db:"moment_id"`
	}
	if err := m.conn.QueryRowsCtx(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.MomentId] = true
	}
	return out, nil
}

func (m *customMomentsModel) Like(ctx context.Context, momentID int64, accountID string) (int32, error) {
	var total int32
	err := m.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		tx := m.withSession(session)
		if _, err := tx.conn.ExecCtx(ctx, `insert into moment_likes (moment_id, account_id) values ($1, $2)
on conflict (moment_id, account_id) do nothing`, momentID, accountID); err != nil {
			return err
		}
		counts, err := tx.LikeCounts(ctx, []int64{momentID})
		if err != nil {
			return err
		}
		total = counts[momentID]
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

func (m *customMomentsModel) Unlike(ctx context.Context, momentID int64, accountID string) (int32, error) {
	var total int32
	err := m.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		tx := m.withSession(session)
		if _, err := tx.conn.ExecCtx(ctx, "delete from moment_likes where moment_id = $1 and account_id = $2", momentID, accountID); err != nil {
			return err
		}
		counts, err := tx.LikeCounts(ctx, []int64{momentID})
		if err != nil {
			return err
		}
		total = counts[momentID]
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

func (m *customMomentsModel) CreateComment(ctx context.Context, momentID int64, authorID, content string) (*MomentComment, int32, error) {
	var created *MomentComment
	var total int32
	err := m.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		tx := m.withSession(session)
		var row MomentComment
		query := `insert into moment_comments (moment_id, author_id, content)
values ($1, $2, $3)
returning id, public_id, moment_id, author_id, content, created_at, deleted_at`
		if err := tx.conn.QueryRowCtx(ctx, &row, query, momentID, authorID, content); err != nil {
			return err
		}
		counts, err := tx.CommentCounts(ctx, []int64{momentID})
		if err != nil {
			return err
		}
		created = &row
		total = counts[momentID]
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return created, total, nil
}

func intPlaceholders(n int) string {
	parts := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		parts = append(parts, "$"+strconv.Itoa(i))
	}
	return strings.Join(parts, ", ")
}

func intArgs(ids []int64) []any {
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	return args
}
