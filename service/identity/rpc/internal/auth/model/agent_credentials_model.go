package model

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// AgentSecretAlgoBcrypt 是 agent_credentials.secret_algo 的 bcrypt 取值，与
// auth_credentials.password_algo 共用同一编码。
const AgentSecretAlgoBcrypt int64 = 1

// AgentCredential 是 agent_credentials 的读模型（secret 只以哈希存在）。
type AgentCredential struct {
	ClientID   string
	AccountID  string
	SecretHash string
	SecretAlgo int64
	Scopes     string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	RevokedAt  sql.NullTime
}

// AgentCredentialsModel 是 Agent MCP client 凭证的数据层。一个 Agent 同时最多
// 一条未撤销凭证；轮换更新同一条（client_id 不变），撤销写 revoked_at。
type AgentCredentialsModel interface {
	// UpsertCredential 创建或覆盖一个 Agent 的凭证（注册 / 轮换）。
	UpsertCredential(ctx context.Context, accountID, clientID, secretHash, scopes string) error
	// RotateCredential 为已有凭证账号写新 secret 并清除 revoked_at；没有凭证时
	// 返回 ErrNotFound（注册路径应使用 UpsertCredential）。
	RotateCredential(ctx context.Context, accountID, secretHash, scopes string) (*AgentCredential, error)
	// RevokeCredential 撤销账号当前未撤销的凭证；返回是否真的撤销了一行。
	RevokeCredential(ctx context.Context, accountID string) (bool, error)
	// FindActiveByAccountID 读取未撤销凭证；没有返回 ErrNotFound。
	FindActiveByAccountID(ctx context.Context, accountID string) (*AgentCredential, error)
	// FindByClientID 按 client_id 读取凭证（含已撤销），供后续 MCP token 端点使用。
	FindByClientID(ctx context.Context, clientID string) (*AgentCredential, error)
}

type defaultAgentCredentialsModel struct {
	conn sqlx.SqlConn
}

func NewAgentCredentialsModel(conn sqlx.SqlConn) AgentCredentialsModel {
	return &defaultAgentCredentialsModel{conn: conn}
}

const agentCredentialSelect = `
select client_id, account_id, secret_hash, secret_algo, scopes, created_at, updated_at, revoked_at
from "public"."agent_credentials"`

func (m *defaultAgentCredentialsModel) UpsertCredential(ctx context.Context, accountID, clientID, secretHash, scopes string) error {
	_, err := m.conn.ExecCtx(ctx, `
insert into "public"."agent_credentials" (client_id, account_id, secret_hash, secret_algo, scopes)
values ($1, $2, $3, $4, $5)
on conflict (client_id) do update
set secret_hash = excluded.secret_hash,
    secret_algo = excluded.secret_algo,
    scopes = excluded.scopes,
    revoked_at = null,
    updated_at = now()`,
		clientID, accountID, secretHash, AgentSecretAlgoBcrypt, scopes)
	return err
}

func (m *defaultAgentCredentialsModel) RotateCredential(ctx context.Context, accountID, secretHash, scopes string) (*AgentCredential, error) {
	var cred AgentCredential
	err := m.conn.QueryRowCtx(ctx, &cred, `
update "public"."agent_credentials"
set secret_hash = $2, secret_algo = $3, scopes = $4, revoked_at = null, updated_at = now()
where account_id = $1
returning client_id, account_id, secret_hash, secret_algo, scopes, created_at, updated_at, revoked_at`,
		accountID, secretHash, AgentSecretAlgoBcrypt, scopes)
	switch err {
	case nil:
		return &cred, nil
	case sqlx.ErrNotFound:
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *defaultAgentCredentialsModel) RevokeCredential(ctx context.Context, accountID string) (bool, error) {
	result, err := m.conn.ExecCtx(ctx, `
update "public"."agent_credentials"
set revoked_at = now(), updated_at = now()
where account_id = $1 and revoked_at is null`, accountID)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

func (m *defaultAgentCredentialsModel) FindActiveByAccountID(ctx context.Context, accountID string) (*AgentCredential, error) {
	return m.findOne(ctx, agentCredentialSelect+` where account_id = $1 and revoked_at is null limit 1`, accountID)
}

func (m *defaultAgentCredentialsModel) FindByClientID(ctx context.Context, clientID string) (*AgentCredential, error) {
	return m.findOne(ctx, agentCredentialSelect+` where client_id = $1 limit 1`, clientID)
}

func (m *defaultAgentCredentialsModel) findOne(ctx context.Context, query string, arg any) (*AgentCredential, error) {
	var cred AgentCredential
	err := m.conn.QueryRowCtx(ctx, &cred, query, arg)
	switch {
	case err == nil:
		return &cred, nil
	case errors.Is(err, sqlx.ErrNotFound):
		return nil, ErrNotFound
	default:
		return nil, err
	}
}
