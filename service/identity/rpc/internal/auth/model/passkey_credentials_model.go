package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// PasskeyAccount 是 (account_id, rp_id) 对应的稳定 WebAuthn userHandle。
// user_handle 是服务端 CSPRNG，不含 PII；多条 credential 复用同一个值。
type PasskeyAccount struct {
	AccountID  string    `db:"account_id"`
	RPID       string    `db:"rp_id"`
	UserHandle []byte    `db:"user_handle"`
	CreatedAt  time.Time `db:"created_at"`
}

// PasskeyTransportList 是 transports jsonb 的扫描类型（database/sql 不直接把
// jsonb 数组扫进 []string）。
type PasskeyTransportList []string

// Scan 实现 sql.Scanner：transports 以 JSON 数组存 jsonb。
func (t *PasskeyTransportList) Scan(value any) error {
	if value == nil {
		*t = nil
		return nil
	}
	var raw []byte
	switch typed := value.(type) {
	case []byte:
		raw = typed
	case string:
		raw = []byte(typed)
	default:
		return errors.New("unsupported passkey transports column type")
	}
	if len(raw) == 0 {
		*t = nil
		return nil
	}
	var transports []string
	if err := json.Unmarshal(raw, &transports); err != nil {
		return err
	}
	*t = transports
	return nil
}

// PasskeyCredential 是一条已注册的 WebAuthn 公钥凭证。
// 不保存私钥、challenge、assertion 原文或生物特征。
type PasskeyCredential struct {
	ID             string               `db:"id"`
	AccountID      string               `db:"account_id"`
	RPID           string               `db:"rp_id"`
	CredentialID   []byte               `db:"credential_id"`
	PublicKey      []byte               `db:"public_key"`
	SignCount      int64                `db:"sign_count"`
	Transports     PasskeyTransportList `db:"transports"`
	AAGUID         []byte               `db:"aaguid"`
	BackupEligible bool                 `db:"backup_eligible"`
	BackupState    bool                 `db:"backup_state"`
	Name           string               `db:"name"`
	CreatedAt      time.Time            `db:"created_at"`
	LastUsedAt     sql.NullTime         `db:"last_used_at"`
	RevokedAt      sql.NullTime         `db:"revoked_at"`
}

// AccountLoginState 是 Passkey 鉴权所需的账号状态最小投影。属于 auth 域跨域鉴权
// 读（keystone 例外），只读 accounts 的登录相关列与 auth_credentials 是否存在密码。
type AccountLoginState struct {
	AccountID       string       `db:"account_id"`
	AccountType     int64        `db:"account_type"`
	EmailNormalized string       `db:"email_normalized"`
	EmailVerifiedAt sql.NullTime `db:"email_verified_at"`
	HasPassword     bool         `db:"has_password"`
	HasProfile      bool         `db:"has_profile"`
}

type (
	// PasskeyCredentialsModel 是 auth 域 Passkey 数据层。
	PasskeyCredentialsModel interface {
		// EnsurePasskeyAccount 幂等确保 (account_id, rp_id) 的 userHandle 存在；
		// 已存在时不覆盖 handle。
		EnsurePasskeyAccount(ctx context.Context, accountID, rpID string, userHandle []byte) (*PasskeyAccount, error)
		// FindPasskeyAccount 读取 (account_id, rp_id) 的 userHandle；不存在返回 ErrNotFound。
		FindPasskeyAccount(ctx context.Context, accountID, rpID string) (*PasskeyAccount, error)
		// ListActiveCredentials 按创建时间倒序返回未撤销的 credential。
		ListActiveCredentials(ctx context.Context, accountID, rpID string) ([]*PasskeyCredential, error)
		// FindActiveCredentialByCredentialID 按原始 credential_id 找未撤销凭证。
		FindActiveCredentialByCredentialID(ctx context.Context, rpID string, credentialID []byte) (*PasskeyCredential, error)
		// FindActiveCredentialByID 按内部管理 id 找当前账号未撤销凭证。
		FindActiveCredentialByID(ctx context.Context, accountID, rpID, id string) (*PasskeyCredential, error)
		// InsertCredential 插入 credential；credential_id 冲突返回 AlreadyExists。
		InsertCredential(ctx context.Context, credential *PasskeyCredential) (*PasskeyCredential, error)
		// UpdateCredentialUsage 更新签名计数与最后使用时间；凭证已被撤销/不存在返回 false。
		UpdateCredentialUsage(ctx context.Context, accountID, rpID, id string, signCount int64, usedAt time.Time) (bool, error)
		// RenameCredential 修改当前账号的凭证名称；未命中返回 false。
		RenameCredential(ctx context.Context, accountID, rpID, id, name string) (bool, error)
		// RevokeCredentialGuarded 在账号级 advisory lock 内软删当前账号的凭证：
		// 若删除后会失去最后一个 credential 且账号没有其它登录方式，返回
		// blocked=true 且不修改数据；凭证未命中返回 ErrNotFound。返回剩余数量。
		RevokeCredentialGuarded(ctx context.Context, accountID, rpID, id string, fallbackAvailable bool, revokedAt time.Time) (remaining int64, blocked bool, err error)
		// CountActiveCredentials 统计当前账号未撤销凭证数。
		CountActiveCredentials(ctx context.Context, accountID, rpID string) (int64, error)
	}

	customPasskeyCredentialsModel struct {
		conn  sqlx.SqlConn
		table string
	}
)

// NewPasskeyCredentialsModel 构造 Passkey 数据层。
func NewPasskeyCredentialsModel(conn sqlx.SqlConn) PasskeyCredentialsModel {
	return &customPasskeyCredentialsModel{conn: conn, table: `"passkey_credentials"`}
}

const passkeyAccountTable = `"passkey_accounts"`

func (m *customPasskeyCredentialsModel) EnsurePasskeyAccount(ctx context.Context, accountID, rpID string, userHandle []byte) (*PasskeyAccount, error) {
	if _, err := m.conn.ExecCtx(ctx, `
insert into `+passkeyAccountTable+` (account_id, rp_id, user_handle)
values ($1, $2, $3)
on conflict (account_id, rp_id) do nothing`, accountID, rpID, userHandle); err != nil {
		return nil, err
	}
	return m.FindPasskeyAccount(ctx, accountID, rpID)
}

func (m *customPasskeyCredentialsModel) FindPasskeyAccount(ctx context.Context, accountID, rpID string) (*PasskeyAccount, error) {
	var account PasskeyAccount
	err := m.conn.QueryRowCtx(ctx, &account, `
select account_id, rp_id, user_handle, created_at
from `+passkeyAccountTable+`
where account_id = $1 and rp_id = $2`, accountID, rpID)
	switch {
	case err == nil:
		return &account, nil
	case errors.Is(err, sqlx.ErrNotFound):
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

const passkeyCredentialColumns = `id::text as id, account_id, rp_id, credential_id, public_key,
       sign_count, transports, aaguid, backup_eligible, backup_state, name,
       created_at, last_used_at, revoked_at`

func (m *customPasskeyCredentialsModel) ListActiveCredentials(ctx context.Context, accountID, rpID string) ([]*PasskeyCredential, error) {
	var rows []*PasskeyCredential
	err := m.conn.QueryRowsCtx(ctx, &rows, `
select `+passkeyCredentialColumns+`
from `+m.table+`
where account_id = $1 and rp_id = $2 and revoked_at is null
order by created_at desc`, accountID, rpID)
	if err != nil {
		if errors.Is(err, sqlx.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return rows, nil
}

func (m *customPasskeyCredentialsModel) FindActiveCredentialByCredentialID(ctx context.Context, rpID string, credentialID []byte) (*PasskeyCredential, error) {
	var credential PasskeyCredential
	err := m.conn.QueryRowCtx(ctx, &credential, `
select `+passkeyCredentialColumns+`
from `+m.table+`
where rp_id = $1 and credential_id = $2 and revoked_at is null`, rpID, credentialID)
	switch {
	case err == nil:
		return &credential, nil
	case errors.Is(err, sqlx.ErrNotFound):
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customPasskeyCredentialsModel) FindActiveCredentialByID(ctx context.Context, accountID, rpID, id string) (*PasskeyCredential, error) {
	var credential PasskeyCredential
	err := m.conn.QueryRowCtx(ctx, &credential, `
select `+passkeyCredentialColumns+`
from `+m.table+`
where id = $1::uuid and account_id = $2 and rp_id = $3 and revoked_at is null`, id, accountID, rpID)
	switch {
	case err == nil:
		return &credential, nil
	case errors.Is(err, sqlx.ErrNotFound):
		return nil, ErrNotFound
	default:
		return nil, err
	}
}

func (m *customPasskeyCredentialsModel) InsertCredential(ctx context.Context, credential *PasskeyCredential) (*PasskeyCredential, error) {
	transports, err := json.Marshal(credential.Transports)
	if err != nil {
		return nil, apperror.InvalidArgument("invalid passkey transports")
	}
	var id string
	err = m.conn.QueryRowCtx(ctx, &id, `
insert into `+m.table+`
  (account_id, rp_id, credential_id, public_key, sign_count, transports, aaguid,
   backup_eligible, backup_state, name)
values ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, $10)
returning id::text`,
		credential.AccountID, credential.RPID, credential.CredentialID, credential.PublicKey,
		credential.SignCount, string(transports), credential.AAGUID,
		credential.BackupEligible, credential.BackupState, credential.Name)
	if err != nil {
		if isPgUniqueViolation(err) {
			return nil, apperror.AlreadyExists("passkey credential is already registered")
		}
		if isPgForeignKeyViolation(err) {
			return nil, apperror.NotFound("account not found")
		}
		return nil, err
	}
	return m.FindActiveCredentialByID(ctx, credential.AccountID, credential.RPID, id)
}

func (m *customPasskeyCredentialsModel) UpdateCredentialUsage(ctx context.Context, accountID, rpID, id string, signCount int64, usedAt time.Time) (bool, error) {
	result, err := m.conn.ExecCtx(ctx, `
update `+m.table+`
set sign_count = $4, last_used_at = $5
where id = $1::uuid and account_id = $2 and rp_id = $3 and revoked_at is null`,
		id, accountID, rpID, signCount, usedAt)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

func (m *customPasskeyCredentialsModel) RenameCredential(ctx context.Context, accountID, rpID, id, name string) (bool, error) {
	result, err := m.conn.ExecCtx(ctx, `
update `+m.table+`
set name = $4
where id = $1::uuid and account_id = $2 and rp_id = $3 and revoked_at is null`,
		id, accountID, rpID, name)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

func (m *customPasskeyCredentialsModel) RevokeCredentialGuarded(ctx context.Context, accountID, rpID, id string, fallbackAvailable bool, revokedAt time.Time) (int64, bool, error) {
	var remaining int64
	var blocked bool
	err := m.conn.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		conn := sqlx.NewSqlConnFromSession(session)
		// 同一账号的撤销串行化，避免两个并发撤销各自看到「还有 2 个」后把
		// 最后一种登录方式删光。
		if _, err := conn.ExecCtx(ctx, `select pg_advisory_xact_lock(hashtext($1))`, accountID+"|"+rpID); err != nil {
			return err
		}
		var active int64
		if err := conn.QueryRowCtx(ctx, &active, `
select count(*) from `+m.table+`
where account_id = $1 and rp_id = $2 and revoked_at is null`, accountID, rpID); err != nil {
			return err
		}
		var target string
		err := conn.QueryRowCtx(ctx, &target, `
select id::text from `+m.table+`
where id = $1::uuid and account_id = $2 and rp_id = $3 and revoked_at is null`,
			id, accountID, rpID)
		if err != nil {
			if errors.Is(err, sqlx.ErrNotFound) {
				return ErrNotFound
			}
			return err
		}
		if active <= 1 && !fallbackAvailable {
			blocked = true
			remaining = active
			return nil
		}
		result, err := conn.ExecCtx(ctx, `
update `+m.table+`
set revoked_at = $4
where id = $1::uuid and account_id = $2 and rp_id = $3 and revoked_at is null`,
			id, accountID, rpID, revokedAt)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return ErrNotFound
		}
		remaining = active - 1
		if remaining < 0 {
			remaining = 0
		}
		return nil
	})
	if err != nil {
		return 0, false, err
	}
	return remaining, blocked, nil
}

func (m *customPasskeyCredentialsModel) CountActiveCredentials(ctx context.Context, accountID, rpID string) (int64, error) {
	var count int64
	if err := m.conn.QueryRowCtx(ctx, &count, `
select count(*)
from `+m.table+`
where account_id = $1 and rp_id = $2 and revoked_at is null`, accountID, rpID); err != nil {
		if errors.Is(err, sqlx.ErrNotFound) {
			return 0, nil
		}
		return 0, err
	}
	return count, nil
}
