package model

import (
	"context"

	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// accounts.account_type 的 DB 整型取值（smallint）。单一来源是 pkg/model；
// 这里是跨域鉴权读所需的本地别名（禁止裸数字）。
const (
	AccountTypeDBAdmin = sharemodel.AccountTypeDBAdmin
	AccountTypeDBAgent = sharemodel.AccountTypeDBAgent
	AccountTypeDBTest  = sharemodel.AccountTypeDBTest
)

// AccountsGuardModel 是跨域鉴权读（keystone 例外）：accounts 是 user 域的表，
// 这里只读 account_type，用于 EnsureTestCredential 的访问控制（防止该 rpc 被误用
// 于覆盖非 test 账户的密码）。参照 media #433「跨域鉴权读暂留 owner rpc」例外；
// 待 auth 域整体重构（退役 internal/auth）时统一处理。
type AccountsGuardModel interface {
	// FindAccountTypeByID 返回 account_id 对应的 account_type；不存在返回 ErrNotFound。
	FindAccountTypeByID(ctx context.Context, accountID string) (int64, error)
}

// AccountLoginStateModel 是 Passkey 独立使用的只读账号状态接口。与
// AccountsGuardModel 分开，避免给既有 fake/实现增加方法而破坏兼容。
type AccountLoginStateModel interface {
	// FindAccountLoginState 返回 Passkey 鉴权需要的账号状态投影（账号是否存在、
	// 类型、邮箱、是否有密码、是否有 profile）。不存在返回 ErrNotFound。
	FindAccountLoginState(ctx context.Context, accountID string) (*AccountLoginState, error)
}

type defaultAccountsGuardModel struct {
	conn sqlx.SqlConn
}

func NewAccountsGuardModel(conn sqlx.SqlConn) AccountsGuardModel {
	return &defaultAccountsGuardModel{conn: conn}
}

// NewAccountLoginStateModel 与 NewAccountsGuardModel 共用同一实现；单独返回只读
// 接口，供 Passkey 服务注入。
func NewAccountLoginStateModel(conn sqlx.SqlConn) AccountLoginStateModel {
	return &defaultAccountsGuardModel{conn: conn}
}

func (m *defaultAccountsGuardModel) FindAccountTypeByID(ctx context.Context, accountID string) (int64, error) {
	var accountType int64
	err := m.conn.QueryRowCtx(ctx, &accountType, `select account_type from "accounts" where account_id = $1 limit 1`, accountID)
	if err != nil {
		return 0, err
	}
	return accountType, nil
}

// FindAccountLoginState 只读 accounts 的登录相关列，并用 EXISTS 判断 auth_credentials
// 是否有密码、profiles 是否存在。Passkey 用它做「统一失败」的账号资格检查，以及
// 「删除最后一个凭证」时的 fallback 判定。
func (m *defaultAccountsGuardModel) FindAccountLoginState(ctx context.Context, accountID string) (*AccountLoginState, error) {
	var state AccountLoginState
	err := m.conn.QueryRowCtx(ctx, &state, `
select a.account_id,
       a.account_type,
       a.email_normalized,
       a.email_verified_at,
       exists(select 1 from "auth_credentials" c where c.account_id = a.account_id) as has_password,
       exists(select 1 from "profiles" p where p.account_id = a.account_id) as has_profile
from "accounts" a
where a.account_id = $1
limit 1`, accountID)
	if err != nil {
		return nil, err
	}
	return &state, nil
}
