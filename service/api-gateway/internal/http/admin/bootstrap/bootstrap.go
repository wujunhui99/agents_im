package bootstrap

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	commonconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/grpc"
)

// AdminCredentialEnsurer is the narrow identity-rpc surface used to set the
// administrator password credential during bootstrap.
type AdminCredentialEnsurer interface {
	EnsureAdminCredential(ctx context.Context, in *authpb.EnsureAdminCredentialRequest, opts ...grpc.CallOption) (*authpb.EnsureAdminCredentialResponse, error)
}

// EnsureAdminAccount ensures the configured admin account exists. When
// ADMIN_BOOTSTRAP_PASSWORD is configured it also creates or resets that admin's
// password credential, which is what the standalone console signs in with.
// Ordinary users stay passwordless. Email is the account identifier since #704.
func EnsureAdminAccount(ctx context.Context, cfg commonconfig.AdminBootstrapConfig, users userclient.User, credentials AdminCredentialEnsurer) (bool, error) {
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

	user, created, err := ensureAdminUser(ctx, users, email, displayName)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(cfg.Password) == "" {
		return created, nil
	}
	if credentials == nil {
		return false, apperror.Internal("admin bootstrap auth rpc is not configured")
	}
	credential, err := credentials.EnsureAdminCredential(ctx, &authpb.EnsureAdminCredentialRequest{
		UserId:   user.GetUserId(),
		Password: cfg.Password,
	})
	if err != nil {
		return false, rpcerror.FromStatus(err)
	}
	return created || credential.GetCreated(), nil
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
