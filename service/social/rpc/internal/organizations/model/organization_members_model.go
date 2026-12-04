package model

import (
	"context"
	"fmt"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// OrganizationMembersModel 是 organization_members 表的领域方法集合。
type OrganizationMembersModel interface {
	WithSession(session sqlx.Session) OrganizationMembersModel
	Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error

	// FindOne 返回 (org_id, account_id) 的唯一成员行，含 left/banned 状态。
	FindOne(ctx context.Context, orgId int64, accountId string) (*OrganizationMember, error)
	// ListActivePage 按 active 成员分页（joined_at 升序），供成员列表使用。
	ListActivePage(ctx context.Context, orgId int64, limit, offset int64) ([]*OrganizationMember, error)
	// CountActive 返回组织 active 成员数（owner 计入；成员上限也用它）。
	CountActive(ctx context.Context, orgId int64) (int64, error)
	// UpsertActive 新增或复活成员为 active；曾退出/被封禁者重新计算 joined_at。
	UpsertActive(ctx context.Context, orgId int64, accountId string, role int64) (*OrganizationMember, error)
	// SetStatus 把一个成员从 active 改为目标状态（退出/移除），无 active 行返回 ErrNotFound。
	SetStatus(ctx context.Context, orgId int64, accountId string, status int64) (*OrganizationMember, error)
}

type customOrganizationMembersModel struct {
	conn  sqlx.SqlConn
	table string
}

// NewOrganizationMembersModel 构造 organization_members 数据层。
func NewOrganizationMembersModel(conn sqlx.SqlConn) OrganizationMembersModel {
	return &customOrganizationMembersModel{conn: conn, table: `"public"."organization_members"`}
}

func (m *customOrganizationMembersModel) WithSession(session sqlx.Session) OrganizationMembersModel {
	return NewOrganizationMembersModel(sqlx.NewSqlConnFromSession(session))
}

func (m *customOrganizationMembersModel) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return m.conn.TransactCtx(ctx, fn)
}

const organizationMemberColumns = `org_id, account_id, role, status, joined_at, updated_at`

func (m *customOrganizationMembersModel) FindOne(ctx context.Context, orgId int64, accountId string) (*OrganizationMember, error) {
	query := fmt.Sprintf(`select %s from %s where org_id = $1 and account_id = $2 limit 1`, organizationMemberColumns, m.table)
	var resp OrganizationMember
	err := m.conn.QueryRowCtx(ctx, &resp, query, orgId, accountId)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customOrganizationMembersModel) ListActivePage(ctx context.Context, orgId int64, limit, offset int64) ([]*OrganizationMember, error) {
	query := fmt.Sprintf(`select %s from %s
where org_id = $1 and status = $2
order by joined_at asc, account_id asc
limit $3 offset $4`, organizationMemberColumns, m.table)
	var resp []*OrganizationMember
	if err := m.conn.QueryRowsCtx(ctx, &resp, query, orgId, OrgMemberStatusActive, limit, offset); err != nil {
		return nil, err
	}
	return resp, nil
}

func (m *customOrganizationMembersModel) CountActive(ctx context.Context, orgId int64) (int64, error) {
	query := fmt.Sprintf(`select count(*) from %s where org_id = $1 and status = $2`, m.table)
	var count int64
	if err := m.conn.QueryRowCtx(ctx, &count, query, orgId, OrgMemberStatusActive); err != nil {
		return 0, err
	}
	return count, nil
}

func (m *customOrganizationMembersModel) UpsertActive(ctx context.Context, orgId int64, accountId string, role int64) (*OrganizationMember, error) {
	query := fmt.Sprintf(`insert into %s (org_id, account_id, role, status, joined_at, updated_at)
values ($1, $2, $3, $4, now(), now())
on conflict (org_id, account_id) do update
set role = excluded.role,
    status = excluded.status,
    joined_at = now(),
    updated_at = now()
returning %s`, m.table, organizationMemberColumns)
	var resp OrganizationMember
	err := m.conn.QueryRowCtx(ctx, &resp, query, orgId, accountId, role, OrgMemberStatusActive)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customOrganizationMembersModel) SetStatus(ctx context.Context, orgId int64, accountId string, status int64) (*OrganizationMember, error) {
	query := fmt.Sprintf(`update %s
set status = $3, updated_at = now()
where org_id = $1 and account_id = $2 and status = $4
returning %s`, m.table, organizationMemberColumns)
	var resp OrganizationMember
	err := m.conn.QueryRowCtx(ctx, &resp, query, orgId, accountId, status, OrgMemberStatusActive)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}
