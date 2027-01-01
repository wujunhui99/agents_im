package model

import (
	"context"
	"database/sql"
	"strings"
	"time"

	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var _ AccountsModel = (*customAccountsModel)(nil)

// AccountProfile 是 accounts ⋈ profiles 的组合读模型（一条 join 取回身份+资料）。
// birth_date 经 coalesce 取成字符串（NULL 取空串），避免 date 类型在传输层来回转换。
type AccountProfile struct {
	AccountID        string       `db:"account_id"`
	PublicID         string       `db:"public_id"`
	AccountType      int64        `db:"account_type"`
	EmailNormalized  string       `db:"email_normalized"`
	EmailVerifiedAt  sql.NullTime `db:"email_verified_at"`
	AccountCreatedAt time.Time    `db:"account_created_at"`
	AccountUpdatedAt time.Time    `db:"account_updated_at"`
	DisplayName      string       `db:"display_name"`
	Name             string       `db:"name"`
	Gender           int64        `db:"gender"`
	BirthDate        string       `db:"birth_date"`
	Region           string       `db:"region"`
	AvatarMediaID    int64        `db:"avatar_media_id"`
	AvatarPublicID   string       `db:"avatar_public_id"`
	AvatarURL        string       `db:"avatar_url"`
	ProfileCreatedAt time.Time    `db:"profile_created_at"`
	ProfileUpdatedAt time.Time    `db:"profile_updated_at"`
}

// DailyNewHumanAccounts 是后台看板按自然日聚合的新增 human 账号数。
type DailyNewHumanAccounts struct {
	Date         string `db:"date"`
	AccountCount int64  `db:"account_count"`
}

type (
	// AccountsModel is an interface to be customized, add more methods here,
	// and implement the added methods in customAccountsModel.
	AccountsModel interface {
		accountsModel
		// WithSession 返回绑定到给定事务 session 的 model，供 Logic 层在事务内复用。
		WithSession(session sqlx.Session) AccountsModel
		// Transact 暴露事务入口，事务边界由 Logic 层控制（Model 不自行编排业务事务）。
		Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error

		// InsertAccount 只写 email 时代的账号列；identifier 已废弃，写入 NULL，
		// 不把 identifier 带回业务代码。
		InsertAccount(ctx context.Context, data *Accounts) (sql.Result, error)
		// FindAccountProfileByID 按 account_id 取回 account⋈profile；不存在返回 ErrNotFound。
		FindAccountProfileByID(ctx context.Context, accountID string) (*AccountProfile, error)
		// FindAccountProfileByEmail 按规范化邮箱取回人类账号（admin/user/test）的
		// account⋈profile；同邮箱的 Agent 不会被返回。旧 API 兼容路径使用。
		FindAccountProfileByEmail(ctx context.Context, email string) (*AccountProfile, error)
		// FindAccountProfileByEmailAndKind 按规范化邮箱 + 逻辑分类（human/agent）
		// 取回 account⋈profile；不存在返回 ErrNotFound。同一邮箱可以同时有
		// 1 个人类 + 1 个 Agent，因此类型是查询的必要维度。
		FindAccountProfileByEmailAndKind(ctx context.Context, email string, kind sharemodel.AccountKind) (*AccountProfile, error)
		// ListAccountProfilesByIDs 批量取 account⋈profile（去重，WHERE account_id IN (...)）；
		// 不存在的 id 静默跳过，返回找到的子集（不保证顺序）。
		ListAccountProfilesByIDs(ctx context.Context, accountIDs []string) ([]*AccountProfile, error)
		// ListAccountProfilesByType 按 account_type 取 account⋈profile（account_id 升序）。
		ListAccountProfilesByType(ctx context.Context, accountType int64) ([]*AccountProfile, error)
		// ExistsByEmail 报告规范化邮箱是否已被任一账号（human/agent）占用。
		// 旧 API 兼容路径使用；人类注册是否可用由 auth 域的 EmailExists（human）
		// 单独判断，不依赖此方法。
		ExistsByEmail(ctx context.Context, email string) (bool, error)
		// ExistsByEmailAndKind 报告同一逻辑分类内该邮箱是否已被占用。
		ExistsByEmailAndKind(ctx context.Context, email string, kind sharemodel.AccountKind) (bool, error)
		// SetEmailVerified 把 (email, kind) 对应账号标记为邮箱已验证并返回最新资料；
		// 已验证时是幂等 no-op。账号不存在返回 ErrNotFound。
		SetEmailVerified(ctx context.Context, email string, kind sharemodel.AccountKind, verifiedAt time.Time) (*AccountProfile, error)
		// SearchAccountProfiles 按 query 模糊搜 account⋈profile（account_id/email_normalized/
		// display_name/name LIKE，大小写不敏感）；query 空则返回最近创建的 limit 条。
		// accountType 非 nil 时按 accounts.account_type 精确筛选，nil 表示不按类型筛选。管理后台用。
		SearchAccountProfiles(ctx context.Context, query string, accountType *int64, limit int) ([]*AccountProfile, error)
		// CountAccounts 统计账号总数。
		CountAccounts(ctx context.Context) (int64, error)
		// CountHumanAccounts 统计 human 账号总数（admin/user/test；不含 agent）。
		CountHumanAccounts(ctx context.Context) (int64, error)
		// ListDailyNewHumanAccounts 按 Asia/Shanghai 自然日统计最近 days 天
		// （含今天）新增的 human 账号；返回连续日期（含零值），按日期升序。
		ListDailyNewHumanAccounts(ctx context.Context, days int) ([]DailyNewHumanAccounts, error)
	}

	customAccountsModel struct {
		*defaultAccountsModel
	}
)

const accountProfileSelectPrefix = `
select
  a.account_id, a.public_id, a.account_type, a.email_normalized, a.email_verified_at,
  a.created_at as account_created_at, a.updated_at as account_updated_at,
  p.display_name, p.name, p.gender, coalesce(p.birth_date::text, '') as birth_date, p.region, p.avatar_media_id,
  coalesce(m.public_id, '') as avatar_public_id, p.avatar_url,
  p.created_at as profile_created_at, p.updated_at as profile_updated_at
from accounts a
join profiles p on p.account_id = a.account_id
left join media_objects m on m.media_id = p.avatar_media_id
`

// NewAccountsModel returns a model for the database table.
func NewAccountsModel(conn sqlx.SqlConn) AccountsModel {
	return &customAccountsModel{
		defaultAccountsModel: newAccountsModel(conn),
	}
}

func (m *customAccountsModel) WithSession(session sqlx.Session) AccountsModel {
	return NewAccountsModel(sqlx.NewSqlConnFromSession(session))
}

func (m *customAccountsModel) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return m.conn.TransactCtx(ctx, fn)
}

func (m *customAccountsModel) InsertAccount(ctx context.Context, data *Accounts) (sql.Result, error) {
	return m.conn.ExecCtx(ctx, `
insert into accounts (account_id, public_id, account_type, email_normalized, email_verified_at)
values ($1, $2, $3, $4, $5)`,
		data.AccountId, data.PublicId, data.AccountType, data.EmailNormalized, data.EmailVerifiedAt)
}

func (m *customAccountsModel) FindAccountProfileByID(ctx context.Context, accountID string) (*AccountProfile, error) {
	var resp AccountProfile
	err := m.conn.QueryRowCtx(ctx, &resp, accountProfileSelectPrefix+"where a.account_id = $1 or a.public_id = $1", accountID)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customAccountsModel) FindAccountProfileByEmail(ctx context.Context, email string) (*AccountProfile, error) {
	var resp AccountProfile
	err := m.conn.QueryRowCtx(ctx, &resp, accountProfileSelectPrefix+"where a.email_normalized = $1 and a.account_type <> $2", email, AccountTypeAgent)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

// accountKindPredicate is the SQL twin of sharemodel.AccountKindForDB:
// only account_type=agent is an agent; every other value is human.
const accountKindPredicate = `((a.account_type = $2) = $3)`

func (m *customAccountsModel) FindAccountProfileByEmailAndKind(ctx context.Context, email string, kind sharemodel.AccountKind) (*AccountProfile, error) {
	var resp AccountProfile
	err := m.conn.QueryRowCtx(ctx, &resp,
		accountProfileSelectPrefix+"where a.email_normalized = $1 and "+accountKindPredicate,
		email, AccountTypeAgent, kind == sharemodel.AccountKindAgent)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customAccountsModel) ListAccountProfilesByIDs(ctx context.Context, accountIDs []string) ([]*AccountProfile, error) {
	seen := make(map[string]struct{}, len(accountIDs))
	refs := make([]string, 0, len(accountIDs))
	for _, id := range accountIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		refs = append(refs, id)
	}
	if len(refs) == 0 {
		return nil, nil
	}

	query := accountProfileSelectPrefix + "where a.account_id = any($1::text[]) or a.public_id = any($1::text[])"
	var resp []*AccountProfile
	if err := m.conn.QueryRowsCtx(ctx, &resp, query, refs); err != nil {
		return nil, err
	}
	return resp, nil
}

func (m *customAccountsModel) ListAccountProfilesByType(ctx context.Context, accountType int64) ([]*AccountProfile, error) {
	var resp []*AccountProfile
	query := accountProfileSelectPrefix + "where a.account_type = $1 order by a.account_id asc"
	if err := m.conn.QueryRowsCtx(ctx, &resp, query, accountType); err != nil {
		return nil, err
	}
	return resp, nil
}

func (m *customAccountsModel) ExistsByEmail(ctx context.Context, email string) (bool, error) {
	var exists bool
	err := m.conn.QueryRowCtx(ctx, &exists,
		"select exists(select 1 from accounts where email_normalized = $1 and email_normalized <> '')",
		email)
	return exists, err
}

func (m *customAccountsModel) ExistsByEmailAndKind(ctx context.Context, email string, kind sharemodel.AccountKind) (bool, error) {
	var exists bool
	err := m.conn.QueryRowCtx(ctx, &exists,
		"select exists(select 1 from accounts a where a.email_normalized = $1 and "+accountKindPredicate+")",
		email, AccountTypeAgent, kind == sharemodel.AccountKindAgent)
	return exists, err
}

func (m *customAccountsModel) SetEmailVerified(ctx context.Context, email string, kind sharemodel.AccountKind, verifiedAt time.Time) (*AccountProfile, error) {
	// 条件更新只为未验证账号写值；已验证时 0 行受影响，随后按同一键读取，
	// 因此重复调用是幂等的。
	if _, err := m.conn.ExecCtx(ctx, `
update accounts a
set email_verified_at = coalesce(a.email_verified_at, $4), updated_at = now()
where a.email_normalized = $1 and `+accountKindPredicate+` and a.email_verified_at is null`,
		email, AccountTypeAgent, kind == sharemodel.AccountKindAgent, verifiedAt.UTC()); err != nil {
		return nil, err
	}
	return m.FindAccountProfileByEmailAndKind(ctx, email, kind)
}

// SearchAccountProfiles 复刻旧管理后台 SearchAccounts 的行为（identifier 改为 email），
// 并支持按 granular account_type 精确筛选。
func (m *customAccountsModel) SearchAccountProfiles(ctx context.Context, query string, accountType *int64, limit int) ([]*AccountProfile, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	like := "%" + query + "%"
	sql := accountProfileSelectPrefix + `where ($1 = ''
   or lower(a.account_id) like $2
   or lower(a.public_id) like $2
   or lower(a.email_normalized) like $2
   or lower(p.display_name) like $2
   or lower(p.name) like $2)`
	args := []any{query, like, limit}
	if accountType != nil {
		sql += `
   and a.account_type = $4`
		args = append(args, *accountType)
	}
	sql += `
order by a.created_at desc, a.account_id asc
limit $3`
	var resp []*AccountProfile
	if err := m.conn.QueryRowsCtx(ctx, &resp, sql, args...); err != nil {
		return nil, err
	}
	return resp, nil
}

func (m *customAccountsModel) CountAccounts(ctx context.Context) (int64, error) {
	var count int64
	err := m.conn.QueryRowCtx(ctx, &count, "select count(*) from accounts")
	return count, err
}

// CountHumanAccounts 统计 human 账号（admin/user/test）；account_type=2 的 Agent
// 归属于 human，不计入用户数。
func (m *customAccountsModel) CountHumanAccounts(ctx context.Context) (int64, error) {
	var count int64
	err := m.conn.QueryRowCtx(ctx, &count, "select count(*) from accounts where account_type <> $1", sharemodel.AccountTypeDBAgent)
	return count, err
}

// ListDailyNewHumanAccounts 使用数据库时钟按 Asia/Shanghai 自然日聚合，日期连续补零，
// 避免控制端时区/客户端时钟导致「今天」边界不一致。
func (m *customAccountsModel) ListDailyNewHumanAccounts(ctx context.Context, days int) ([]DailyNewHumanAccounts, error) {
	const query = `
with days as (
  select generate_series(
    date_trunc('day', now() at time zone 'Asia/Shanghai') - make_interval(days => $2::int - 1),
    date_trunc('day', now() at time zone 'Asia/Shanghai'),
    interval '1 day'
  ) as day_local
)
select
  to_char(d.day_local, 'YYYY-MM-DD') as date,
  count(a.account_id) as account_count
from days d
left join accounts a
  on a.account_type <> $1
 and a.created_at >= d.day_local at time zone 'Asia/Shanghai'
 and a.created_at < (d.day_local + interval '1 day') at time zone 'Asia/Shanghai'
group by d.day_local
order by d.day_local`
	resp := make([]DailyNewHumanAccounts, 0, days)
	if err := m.conn.QueryRowsCtx(ctx, &resp, query, sharemodel.AccountTypeDBAgent, days); err != nil {
		return nil, err
	}
	return resp, nil
}
