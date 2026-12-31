package bootstrap

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	commonconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

// EnsureAdminAccount ensures the configured admin account exists. Human
// password login was removed (#729), so bootstrap no longer creates password
// credentials: admins sign in with an email verification code sent to the
// configured ADMIN_BOOTSTRAP_EMAIL (which therefore must be a real mailbox).
// Email is the account identifier since #704.
func EnsureAdminAccount(ctx context.Context, cfg commonconfig.AdminBootstrapConfig, users userclient.User) (bool, error) {
	// email 缺省时回落到旧 ADMIN_BOOTSTRAP_IDENTIFIER 派生的 <id>@test.local；都为空即禁用。
	email := cfg.BootstrapEmail()
	if email == "" {
		return false, nil
	}
	if users == nil {
		return false, apperror.Internal("admin bootstrap user rpc is not configured")
	}

	displayName := strings.TrimSpace(cfg.DisplayName)
	if displayName == "" {
		displayName = email
	}

	_, created, err := ensureAdminUser(ctx, users, email, displayName)
	if err != nil {
		return false, err
	}
	return created, nil
}

func ensureAdminUser(ctx context.Context, users userclient.User, email string, displayName string) (*userpb.UserEntity, bool, error) {
	found, err := users.GetUserByEmail(ctx, &userpb.GetUserByEmailRequest{Email: email})
	if err == nil {
		user := found.GetUser()
		if user == nil {
			return nil, false, apperror.Internal("admin bootstrap user lookup returned empty user")
		}
		if user.GetAccountType() != string(model.AccountTypeAdmin) {
			return nil, false, apperror.Forbidden("admin bootstrap email already exists as non-admin account")
		}
		return user, false, nil
	}
	mapped := rpcerror.FromStatus(err)
	if apperror.From(mapped).Code != apperror.CodeNotFound {
		return nil, false, mapped
	}

	created, err := users.CreateUser(ctx, &userpb.CreateUserRequest{
		Email:       email,
		DisplayName: displayName,
		Name:        displayName,
		AccountType: string(model.AccountTypeAdmin),
	})
	if err != nil {
		return nil, false, rpcerror.FromStatus(err)
	}
	user := created.GetUser()
	if user == nil {
		return nil, false, apperror.Internal("admin bootstrap user create returned empty user")
	}
	if user.GetAccountType() != string(model.AccountTypeAdmin) {
		return nil, false, apperror.Internal("admin bootstrap user create returned non-admin account")
	}
	return user, true, nil
}
