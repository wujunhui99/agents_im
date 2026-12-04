package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// AgentProfileInsert 是写 agent_profiles 一行的 DB-ready 输入。
// capabilities/metadata 由 Logic 层传入结构化值，模型统一编码为 jsonb。
type AgentProfileInsert struct {
	AccountID    string
	Description  string
	Capabilities []string
	Model        string
	Metadata     map[string]string
}

// AgentProfile 是 agent_profiles 的读模型。
type AgentProfile struct {
	AccountID    string
	Description  string
	Capabilities []string
	Model        string
	Metadata     map[string]string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// AgentProfilesModel 是 Agent 专属资料（agent_profiles）的数据层。
type AgentProfilesModel interface {
	agentProfilesModel
	WithSession(session sqlx.Session) AgentProfilesModel
	// UpsertAgentProfile 创建或更新一个 Agent 的公开资料；account_id 必须先存在
	// （FK），否则返回错误。
	UpsertAgentProfile(ctx context.Context, in AgentProfileInsert) error
	// FindAgentProfileByAccountID 读取 Agent 资料；不存在返回 ErrNotFound。
	FindAgentProfileByAccountID(ctx context.Context, accountID string) (*AgentProfile, error)
}

type customAgentProfilesModel struct {
	*defaultAgentProfilesModel
}

// NewAgentProfilesModel returns a model for the agent_profiles table.
func NewAgentProfilesModel(conn sqlx.SqlConn) AgentProfilesModel {
	return &customAgentProfilesModel{defaultAgentProfilesModel: newAgentProfilesModel(conn)}
}

func (m *customAgentProfilesModel) WithSession(session sqlx.Session) AgentProfilesModel {
	return NewAgentProfilesModel(sqlx.NewSqlConnFromSession(session))
}

func (m *customAgentProfilesModel) UpsertAgentProfile(ctx context.Context, in AgentProfileInsert) error {
	capabilities, err := json.Marshal(nonNilStrings(in.Capabilities))
	if err != nil {
		return err
	}
	metadata, err := json.Marshal(nonNilMetadata(in.Metadata))
	if err != nil {
		return err
	}
	_, err = m.conn.ExecCtx(ctx, `
insert into agent_profiles (account_id, description, capabilities, model, metadata)
values ($1, $2, $3::jsonb, $4, $5::jsonb)
on conflict (account_id) do update
set description = excluded.description,
    capabilities = excluded.capabilities,
    model = excluded.model,
    metadata = excluded.metadata,
    updated_at = now()
`, in.AccountID, in.Description, string(capabilities), in.Model, string(metadata))
	return err
}

func (m *customAgentProfilesModel) FindAgentProfileByAccountID(ctx context.Context, accountID string) (*AgentProfile, error) {
	var row struct {
		AccountID    string    `db:"account_id"`
		Description  string    `db:"description"`
		Capabilities string    `db:"capabilities"`
		Model        string    `db:"model"`
		Metadata     string    `db:"metadata"`
		CreatedAt    time.Time `db:"created_at"`
		UpdatedAt    time.Time `db:"updated_at"`
	}
	err := m.conn.QueryRowCtx(ctx, &row, `
select account_id, description, capabilities::text as capabilities, model, metadata::text as metadata, created_at, updated_at
from agent_profiles where account_id = $1 limit 1`, accountID)
	switch err {
	case nil:
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
	profile := &AgentProfile{
		AccountID:   row.AccountID,
		Description: row.Description,
		Model:       row.Model,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
	if err := json.Unmarshal([]byte(row.Capabilities), &profile.Capabilities); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(row.Metadata), &profile.Metadata); err != nil {
		return nil, err
	}
	return profile, nil
}

// agentProfilesModel mirrors the goctl-generated CRUD surface. Only the custom
// methods above are used today; the generated model is embedded so the package
// stays consistent with the other goctl models (and future codegen can add CRUD).
type agentProfilesModel interface {
	Insert(ctx context.Context, data *AgentProfiles) (sql.Result, error)
	FindOne(ctx context.Context, accountId string) (*AgentProfiles, error)
	Update(ctx context.Context, data *AgentProfiles) error
	Delete(ctx context.Context, accountId string) error
}

type defaultAgentProfilesModel struct {
	conn  sqlx.SqlConn
	table string
}

// AgentProfiles is the full row shape used by the generated CRUD surface.
type AgentProfiles struct {
	AccountID    string    `db:"account_id"`
	Description  string    `db:"description"`
	Capabilities string    `db:"capabilities"`
	Model        string    `db:"model"`
	Metadata     string    `db:"metadata"`
	CreatedAt    time.Time `db:"created_at"`
	UpdatedAt    time.Time `db:"updated_at"`
}

func newAgentProfilesModel(conn sqlx.SqlConn) *defaultAgentProfilesModel {
	return &defaultAgentProfilesModel{conn: conn, table: `"public"."agent_profiles"`}
}

func (m *defaultAgentProfilesModel) Insert(ctx context.Context, data *AgentProfiles) (sql.Result, error) {
	return m.conn.ExecCtx(ctx, `
insert into `+m.table+` (account_id, description, capabilities, model, metadata)
values ($1, $2, $3::jsonb, $4, $5::jsonb)`,
		data.AccountID, data.Description, data.Capabilities, data.Model, data.Metadata)
}

func (m *defaultAgentProfilesModel) FindOne(ctx context.Context, accountID string) (*AgentProfiles, error) {
	var row AgentProfiles
	err := m.conn.QueryRowCtx(ctx, &row, `
select account_id, description, capabilities::text as capabilities, model, metadata::text as metadata, created_at, updated_at
from `+m.table+` where account_id = $1 limit 1`, accountID)
	switch err {
	case nil:
		return &row, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *defaultAgentProfilesModel) Update(ctx context.Context, data *AgentProfiles) error {
	_, err := m.conn.ExecCtx(ctx, `
update `+m.table+`
set description = $2, capabilities = $3::jsonb, model = $4, metadata = $5::jsonb, updated_at = now()
where account_id = $1`,
		data.AccountID, data.Description, data.Capabilities, data.Model, data.Metadata)
	return err
}

func (m *defaultAgentProfilesModel) Delete(ctx context.Context, accountID string) error {
	_, err := m.conn.ExecCtx(ctx, "delete from "+m.table+" where account_id = $1", accountID)
	return err
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func nonNilMetadata(values map[string]string) map[string]string {
	if values == nil {
		return map[string]string{}
	}
	return values
}
