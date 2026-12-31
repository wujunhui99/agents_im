// Package model 是 organization 域的 Postgres 数据层。
//
// 表结构见 db/migrations/033_organizations.sql：organizations 是组织主表，
// organization_members 是账号（人类/Agent）与组织的多对多成员关系。
// 事务边界由 logic 层控制（WithSession/Transact），model 不自行编排事务。
package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// ErrNotFound 是 go-zero sqlx 的未命中哨兵，model 层对外统一暴露它。
var ErrNotFound = sqlx.ErrNotFound

// organizations.status（smallint）取值。
const (
	OrgStatusActive    int64 = 1
	OrgStatusDissolved int64 = 2
)

// organization_members.role（smallint）取值。owner 只能由创建产生。
const (
	OrgRoleOwner  int64 = 1
	OrgRoleAdmin  int64 = 2
	OrgRoleMember int64 = 3
)

// organization_members.status（smallint）取值。
const (
	OrgMemberStatusActive int64 = 1
	OrgMemberStatusLeft   int64 = 2
	OrgMemberStatusBanned int64 = 3
)

// Organization 是 organizations 一行（与表列一一对应，供严格单行扫描）。
type Organization struct {
	OrgId                   int64     `db:"org_id"`
	PublicId                string    `db:"public_id"`
	Name                    string    `db:"name"`
	Description             string    `db:"description"`
	AvatarMediaId           int64     `db:"avatar_media_id"`
	MaxMembers              int64     `db:"max_members"`
	InviteCode              string    `db:"invite_code"`
	Status                  int64     `db:"status"`
	AgentDirectoryEnabled   bool      `db:"agent_directory_enabled"`
	AgentAutoConnectEnabled bool      `db:"agent_auto_connect_enabled"`
	CreatedBy               string    `db:"created_by"`
	CreatedAt               time.Time `db:"created_at"`
	UpdatedAt               time.Time `db:"updated_at"`
}

// OrganizationSummary 是「我的组织」查询的行：组织列 + 我的角色 + active 成员数。
// 单独建模是因为 go-zero 的单行扫描在 strict 模式下要求结构体字段数不超过结果列数。
type OrganizationSummary struct {
	Organization
	CurrentRole int64 `db:"current_role"`
	MemberCount int64 `db:"member_count"`
}

// OrganizationMember 是 organization_members 一行。
type OrganizationMember struct {
	OrgId     int64     `db:"org_id"`
	AccountId string    `db:"account_id"`
	Role      int64     `db:"role"`
	Status    int64     `db:"status"`
	JoinedAt  time.Time `db:"joined_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// OrganizationsModel 是 organizations 表的领域方法集合。
type OrganizationsModel interface {
	WithSession(session sqlx.Session) OrganizationsModel
	Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error

	// InsertOrganization 插入组织并返回落库行（public_id/时间戳以数据库为准）。
	InsertOrganization(ctx context.Context, data *Organization) (*Organization, error)
	FindByID(ctx context.Context, orgId int64) (*Organization, error)
	FindByPublicID(ctx context.Context, publicId string) (*Organization, error)
	FindByInviteCode(ctx context.Context, inviteCode string) (*Organization, error)
	// LockActiveByID 在事务内锁定 active 组织行（SELECT ... FOR UPDATE），
	// 成员上限的并发判定必须以它开头，保证同组织的加入串行化。
	LockActiveByID(ctx context.Context, orgId int64) (*Organization, error)
	// ListByMember 返回账号作为 active 成员加入的 active 组织；orgID>0 时只返回该组织。
	ListByMember(ctx context.Context, accountId string, orgId int64) ([]*OrganizationSummary, error)
	UpdateProfile(ctx context.Context, orgId int64, name, description string, avatarMediaId int64) (*Organization, error)
	UpdateMaxMembers(ctx context.Context, orgId int64, maxMembers int64) (*Organization, error)
	// UpdateAgentPolicy writes the admin-controlled Agent directory/auto-connect
	// policy flags (issue #738); both default false.
	UpdateAgentPolicy(ctx context.Context, orgId int64, directoryEnabled, autoConnectEnabled bool) (*Organization, error)
	SetStatus(ctx context.Context, orgId int64, status int64) error
}

type customOrganizationsModel struct {
	conn  sqlx.SqlConn
	table string
}

// NewOrganizationsModel 构造 organizations 数据层。
func NewOrganizationsModel(conn sqlx.SqlConn) OrganizationsModel {
	return &customOrganizationsModel{conn: conn, table: `"organizations"`}
}

func (m *customOrganizationsModel) WithSession(session sqlx.Session) OrganizationsModel {
	return NewOrganizationsModel(sqlx.NewSqlConnFromSession(session))
}

func (m *customOrganizationsModel) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return m.conn.TransactCtx(ctx, fn)
}

const organizationColumns = `org_id, public_id, name, description, avatar_media_id, max_members, invite_code, status, agent_directory_enabled, agent_auto_connect_enabled, created_by, created_at, updated_at`

func (m *customOrganizationsModel) InsertOrganization(ctx context.Context, data *Organization) (*Organization, error) {
	query := fmt.Sprintf(`insert into %s (org_id, public_id, name, description, avatar_media_id, max_members, invite_code, status, created_by)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
returning %s`, m.table, organizationColumns)
	var resp Organization
	err := m.conn.QueryRowCtx(ctx, &resp, query,
		data.OrgId, data.PublicId, data.Name, data.Description, data.AvatarMediaId,
		data.MaxMembers, data.InviteCode, data.Status, data.CreatedBy)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customOrganizationsModel) findOne(ctx context.Context, where string, args ...any) (*Organization, error) {
	query := fmt.Sprintf(`select %s from %s where %s limit 1`, organizationColumns, m.table, where)
	var resp Organization
	err := m.conn.QueryRowCtx(ctx, &resp, query, args...)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customOrganizationsModel) FindByID(ctx context.Context, orgId int64) (*Organization, error) {
	return m.findOne(ctx, "org_id = $1", orgId)
}

func (m *customOrganizationsModel) FindByPublicID(ctx context.Context, publicId string) (*Organization, error) {
	return m.findOne(ctx, "public_id = $1", publicId)
}

func (m *customOrganizationsModel) FindByInviteCode(ctx context.Context, inviteCode string) (*Organization, error) {
	return m.findOne(ctx, "invite_code = $1", inviteCode)
}

func (m *customOrganizationsModel) LockActiveByID(ctx context.Context, orgId int64) (*Organization, error) {
	query := fmt.Sprintf(`select %s from %s where org_id = $1 and status = $2 for update`, organizationColumns, m.table)
	var resp Organization
	err := m.conn.QueryRowCtx(ctx, &resp, query, orgId, OrgStatusActive)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customOrganizationsModel) ListByMember(ctx context.Context, accountId string, orgId int64) ([]*OrganizationSummary, error) {
	query := fmt.Sprintf(`select o.org_id, o.public_id, o.name, o.description, o.avatar_media_id,
       o.max_members, o.invite_code, o.status, o.agent_directory_enabled, o.agent_auto_connect_enabled,
       o.created_by, o.created_at, o.updated_at,
       m.role as current_role,
       (select count(*) from "organization_members" cm
         where cm.org_id = o.org_id and cm.status = $3) as member_count
from %s o
join "organization_members" m
  on m.org_id = o.org_id and m.account_id = $1 and m.status = $3
where o.status = $2`, m.table)
	args := []any{accountId, OrgStatusActive, OrgMemberStatusActive}
	if orgId > 0 {
		query += ` and o.org_id = $4`
		args = append(args, orgId)
	}
	query += ` order by o.updated_at desc, o.org_id asc`
	var resp []*OrganizationSummary
	if err := m.conn.QueryRowsCtx(ctx, &resp, query, args...); err != nil {
		return nil, err
	}
	return resp, nil
}

func (m *customOrganizationsModel) UpdateProfile(ctx context.Context, orgId int64, name, description string, avatarMediaId int64) (*Organization, error) {
	query := fmt.Sprintf(`update %s
set name = $2, description = $3, avatar_media_id = $4, updated_at = now()
where org_id = $1 and status = $5
returning %s`, m.table, organizationColumns)
	var resp Organization
	err := m.conn.QueryRowCtx(ctx, &resp, query, orgId, name, description, avatarMediaId, OrgStatusActive)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customOrganizationsModel) UpdateMaxMembers(ctx context.Context, orgId int64, maxMembers int64) (*Organization, error) {
	query := fmt.Sprintf(`update %s
set max_members = $2, updated_at = now()
where org_id = $1 and status = $3
returning %s`, m.table, organizationColumns)
	var resp Organization
	err := m.conn.QueryRowCtx(ctx, &resp, query, orgId, maxMembers, OrgStatusActive)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customOrganizationsModel) UpdateAgentPolicy(ctx context.Context, orgId int64, directoryEnabled, autoConnectEnabled bool) (*Organization, error) {
	query := fmt.Sprintf(`update %s
set agent_directory_enabled = $2, agent_auto_connect_enabled = $3, updated_at = now()
where org_id = $1 and status = $4
returning %s`, m.table, organizationColumns)
	var resp Organization
	err := m.conn.QueryRowCtx(ctx, &resp, query, orgId, directoryEnabled, autoConnectEnabled, OrgStatusActive)
	switch err {
	case nil:
		return &resp, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customOrganizationsModel) SetStatus(ctx context.Context, orgId int64, status int64) error {
	query := fmt.Sprintf(`update %s set status = $2, updated_at = now() where org_id = $1`, m.table)
	_, err := m.conn.ExecCtx(ctx, query, orgId, status)
	return err
}

// IsUniqueViolation 判断 Postgres 唯一约束冲突（SQLSTATE 23505）。invite_code /
// public_id 由随机生成，冲突概率极低；logic 层据此重试而不是把错误透出。
func IsUniqueViolation(err error) bool {
	var sqlState interface{ SQLState() string }
	if errors.As(err, &sqlState) {
		return sqlState.SQLState() == "23505"
	}
	return false
}
