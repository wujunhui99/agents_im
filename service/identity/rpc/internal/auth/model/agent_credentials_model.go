package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
//
// 写入 Agent 凭证时必须同时保证 oauth_clients 存在：oauth_tokens.client_id 外键
// 到 oauth_clients(client_id)，只写 agent_credentials 会让 client_credentials
// 换 token 在落库时 500（SQLSTATE 23503）。因此 Upsert/Rotate 在同一个事务里
// upsert source='agent' 的 oauth_clients 行，任何一步失败都整体回滚。
type AgentCredentialsModel interface {
	// UpsertCredential 创建或覆盖一个 Agent 的凭证（注册 / 轮换），并在同一事务
	// 内 upsert 对应的 oauth_clients 行。
	UpsertCredential(ctx context.Context, accountID, clientID, secretHash, scopes string) error
	// RotateCredential 为已有凭证账号写新 secret 并清除 revoked_at；没有凭证时
	// 返回 ErrNotFound（注册路径应使用 UpsertCredential）。oauth_clients 的同步
	// upsert 与 secret 更新在同一事务内。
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

// agentOAuthClientUpsert 为 Agent 凭证同步 oauth_clients 行。
//
//   - client_id 复用 agent_credentials.client_id（agt_ public id）；
//   - account_id 绑定内部 account_id，client_name 取 profiles.display_name；
//   - grant_types 只声明 client_credentials；token_endpoint_auth_method 用
//     client_secret_post（与现有 client_credentials 校验一致）；
//   - ON CONFLICT 只更新 agent 行的 scopes/client_name/account_id 并清除
//     revoked_at；where source='agent' 保证 DCR/CIMD 行永远不会被覆盖。
//   - redirect_uris / grant_types / auth method 不更新：authorization_code 交互
//     流程可能已给同一个 Agent client 追加过 redirect_uri 与交互 grant。
const agentOAuthClientUpsert = `
insert into "public"."oauth_clients"
  (client_id, account_id, client_name, redirect_uris, grant_types, scopes,
   token_endpoint_auth_method, source, revoked_at)
values (
  $1, $2,
  coalesce((select p.display_name from "public"."profiles" p where p.account_id = $2), ''),
  '[]'::jsonb,
  '["client_credentials"]'::jsonb,
  $3,
  'client_secret_post',
  'agent',
  null
)
on conflict (client_id) do update
set account_id = excluded.account_id,
    client_name = excluded.client_name,
    scopes = excluded.scopes,
    revoked_at = null,
    updated_at = now()
where oauth_clients.source = 'agent'`

func (m *defaultAgentCredentialsModel) UpsertCredential(ctx context.Context, accountID, clientID, secretHash, scopes string) error {
	return m.conn.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		if _, err := session.ExecCtx(ctx, `
insert into "public"."agent_credentials" (client_id, account_id, secret_hash, secret_algo, scopes)
values ($1, $2, $3, $4, $5)
on conflict (client_id) do update
set secret_hash = excluded.secret_hash,
    secret_algo = excluded.secret_algo,
    scopes = excluded.scopes,
    revoked_at = null,
    updated_at = now()`,
			clientID, accountID, secretHash, AgentSecretAlgoBcrypt, scopes); err != nil {
			return err
		}
		if _, err := session.ExecCtx(ctx, agentOAuthClientUpsert, clientID, accountID, scopes); err != nil {
			return fmt.Errorf("upsert agent oauth client %q: %w", clientID, err)
		}
		return nil
	})
}

func (m *defaultAgentCredentialsModel) RotateCredential(ctx context.Context, accountID, secretHash, scopes string) (*AgentCredential, error) {
	var cred AgentCredential
	err := m.conn.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		err := session.QueryRowCtx(ctx, &cred, `
update "public"."agent_credentials"
set secret_hash = $2, secret_algo = $3, scopes = $4, revoked_at = null, updated_at = now()
where account_id = $1
returning client_id, account_id, secret_hash, secret_algo, scopes, created_at, updated_at, revoked_at`,
			accountID, secretHash, AgentSecretAlgoBcrypt, scopes)
		switch err {
		case nil:
		case sqlx.ErrNotFound:
			return ErrNotFound
		default:
			return err
		}
		if _, err := session.ExecCtx(ctx, agentOAuthClientUpsert, cred.ClientID, cred.AccountID, cred.Scopes); err != nil {
			return fmt.Errorf("upsert agent oauth client %q: %w", cred.ClientID, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &cred, nil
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
