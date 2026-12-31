package bootstrap

import (
	"context"
	"errors"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	commonconfig "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/config"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"google.golang.org/grpc"
)

type fakeBootstrapUserRPC struct {
	users     map[string]*userpb.UserEntity
	createReq *userpb.CreateUserRequest
	getErr    error
}

func (f *fakeBootstrapUserRPC) CreateUser(_ context.Context, in *userpb.CreateUserRequest, _ ...grpc.CallOption) (*userpb.UserResponse, error) {
	f.createReq = in
	user := &userpb.UserEntity{
		UserId:      "admin-1",
		Email:       in.GetEmail(),
		DisplayName: in.GetDisplayName(),
		Name:        in.GetName(),
		AccountType: in.GetAccountType(),
	}
	if f.users == nil {
		f.users = map[string]*userpb.UserEntity{}
	}
	f.users[user.GetEmail()] = user
	return &userpb.UserResponse{User: user}, nil
}

func (f *fakeBootstrapUserRPC) GetUserByEmail(_ context.Context, in *userpb.GetUserByEmailRequest, _ ...grpc.CallOption) (*userpb.UserResponse, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if user, ok := f.users[in.GetEmail()]; ok {
		return &userpb.UserResponse{User: user}, nil
	}
	return nil, rpcerror.ToStatus(apperror.NotFound("account not found"))
}

func (f *fakeBootstrapUserRPC) ExistsByEmail(context.Context, *userpb.ExistsByEmailRequest, ...grpc.CallOption) (*userpb.ExistsByEmailResponse, error) {
	panic("fakeBootstrapUserRPC.ExistsByEmail: unused")
}

func (f *fakeBootstrapUserRPC) GetUserByID(context.Context, *userpb.GetUserByIDRequest, ...grpc.CallOption) (*userpb.UserResponse, error) {
	panic("fakeBootstrapUserRPC.GetUserByID: unused")
}

func (f *fakeBootstrapUserRPC) GetUsersByIDs(context.Context, *userpb.GetUsersByIDsRequest, ...grpc.CallOption) (*userpb.GetUsersByIDsResponse, error) {
	panic("fakeBootstrapUserRPC.GetUsersByIDs: unused")
}

func (f *fakeBootstrapUserRPC) SearchAccounts(context.Context, *userpb.SearchAccountsRequest, ...grpc.CallOption) (*userpb.SearchAccountsResponse, error) {
	panic("fakeBootstrapUserRPC.SearchAccounts: unused")
}

func (f *fakeBootstrapUserRPC) CountAccounts(context.Context, *userpb.CountAccountsRequest, ...grpc.CallOption) (*userpb.CountAccountsResponse, error) {
	panic("fakeBootstrapUserRPC.CountAccounts: unused")
}

func (f *fakeBootstrapUserRPC) UpdateUserProfile(context.Context, *userpb.UpdateUserProfileRequest, ...grpc.CallOption) (*userpb.UserResponse, error) {
	panic("fakeBootstrapUserRPC.UpdateUserProfile: unused")
}

func (f *fakeBootstrapUserRPC) UpdateUserAvatar(context.Context, *userpb.UpdateUserAvatarRequest, ...grpc.CallOption) (*userpb.UserResponse, error) {
	panic("fakeBootstrapUserRPC.UpdateUserAvatar: unused")
}

func (f *fakeBootstrapUserRPC) CreateTestAccount(context.Context, *userpb.CreateTestAccountRequest, ...grpc.CallOption) (*userpb.CreateTestAccountResponse, error) {
	panic("fakeBootstrapUserRPC.CreateTestAccount: unused")
}

type fakeAdminCredentialEnsurer struct {
	req     *authpb.EnsureAdminCredentialRequest
	created bool
	err     error
}

func (f *fakeAdminCredentialEnsurer) EnsureAdminCredential(_ context.Context, in *authpb.EnsureAdminCredentialRequest, _ ...grpc.CallOption) (*authpb.EnsureAdminCredentialResponse, error) {
	f.req = in
	if f.err != nil {
		return nil, f.err
	}
	return &authpb.EnsureAdminCredentialResponse{UserId: in.GetUserId(), Created: f.created}, nil
}

func TestEnsureAdminAccountCreatesAccountWithoutPasswordCredential(t *testing.T) {
	users := &fakeBootstrapUserRPC{}

	created, err := EnsureAdminAccount(context.Background(), commonconfig.AdminBootstrapConfig{
		Email:       "amin@example.test",
		DisplayName: "管理后台管理员",
	}, users, nil)
	if err != nil {
		t.Fatalf("EnsureAdminAccount: %v", err)
	}
	if !created {
		t.Fatal("first ensure should report created work")
	}
	if users.createReq.GetEmail() != "amin@example.test" {
		t.Fatalf("created email = %q, want amin@example.test", users.createReq.GetEmail())
	}
	if users.createReq.GetAccountType() != "admin" {
		t.Fatalf("created account_type = %q, want admin", users.createReq.GetAccountType())
	}
}

func TestEnsureAdminAccountUsesExistingAdmin(t *testing.T) {
	users := &fakeBootstrapUserRPC{users: map[string]*userpb.UserEntity{
		"amin@example.test": {UserId: "admin-1", Email: "amin@example.test", AccountType: "admin"},
	}}

	created, err := EnsureAdminAccount(context.Background(), commonconfig.AdminBootstrapConfig{
		Email: "amin@example.test",
	}, users, nil)
	if err != nil {
		t.Fatalf("EnsureAdminAccount: %v", err)
	}
	if created {
		t.Fatal("existing admin should not report created work")
	}
	if users.createReq != nil {
		t.Fatal("existing admin account should not be recreated")
	}
}

func TestEnsureAdminAccountDisabledWithoutEmail(t *testing.T) {
	users := &fakeBootstrapUserRPC{}

	created, err := EnsureAdminAccount(context.Background(), commonconfig.AdminBootstrapConfig{}, users, nil)
	if err != nil {
		t.Fatalf("EnsureAdminAccount: %v", err)
	}
	if created {
		t.Fatal("bootstrap should be disabled when email is empty")
	}
	if users.createReq != nil {
		t.Fatal("disabled bootstrap should not call downstream RPCs")
	}
}

func TestEnsureAdminAccountRejectsExistingNonAdmin(t *testing.T) {
	users := &fakeBootstrapUserRPC{users: map[string]*userpb.UserEntity{
		"amin@example.test": {UserId: "user-1", Email: "amin@example.test", AccountType: "user"},
	}}

	if _, err := EnsureAdminAccount(context.Background(), commonconfig.AdminBootstrapConfig{
		Email: "amin@example.test",
	}, users, nil); err == nil {
		t.Fatal("existing non-admin account should fail")
	}
	if users.createReq != nil {
		t.Fatal("non-admin account should not be recreated")
	}
}

func TestEnsureAdminAccountPropagatesLookupError(t *testing.T) {
	users := &fakeBootstrapUserRPC{getErr: errors.New("user rpc unavailable")}

	if _, err := EnsureAdminAccount(context.Background(), commonconfig.AdminBootstrapConfig{
		Email: "amin@example.test",
	}, users, nil); err == nil {
		t.Fatal("user lookup error should propagate")
	}
}

func TestEnsureAdminAccountRequiresUserRPC(t *testing.T) {
	if _, err := EnsureAdminAccount(context.Background(), commonconfig.AdminBootstrapConfig{
		Email: "amin@example.test",
	}, nil, nil); err == nil {
		t.Fatal("missing user rpc should fail")
	}
}

func TestEnsureAdminAccountWithPasswordCreatesCredential(t *testing.T) {
	users := &fakeBootstrapUserRPC{}
	credentials := &fakeAdminCredentialEnsurer{created: true}

	created, err := EnsureAdminAccount(context.Background(), commonconfig.AdminBootstrapConfig{
		Email:    "amin@example.test",
		Password: "admin-secret-pw",
	}, users, credentials)
	if err != nil {
		t.Fatalf("EnsureAdminAccount: %v", err)
	}
	if !created {
		t.Fatal("first ensure with password should report created work")
	}
	if credentials.req == nil {
		t.Fatal("password bootstrap did not call EnsureAdminCredential")
	}
	if credentials.req.GetUserId() != "admin-1" || credentials.req.GetPassword() != "admin-secret-pw" {
		t.Fatalf("EnsureAdminCredential request = %+v", credentials.req)
	}
}

func TestEnsureAdminAccountWithPasswordRotatesExistingCredential(t *testing.T) {
	users := &fakeBootstrapUserRPC{users: map[string]*userpb.UserEntity{
		"amin@example.test": {UserId: "admin-1", Email: "amin@example.test", AccountType: "admin"},
	}}
	credentials := &fakeAdminCredentialEnsurer{}

	created, err := EnsureAdminAccount(context.Background(), commonconfig.AdminBootstrapConfig{
		Email:    "amin@example.test",
		Password: "rotated-admin-pw",
	}, users, credentials)
	if err != nil {
		t.Fatalf("EnsureAdminAccount: %v", err)
	}
	if created {
		t.Fatal("existing admin with rotated credential should not report account creation")
	}
	if credentials.req == nil || credentials.req.GetPassword() != "rotated-admin-pw" {
		t.Fatalf("existing admin password was not reconciled: %+v", credentials.req)
	}
}

func TestEnsureAdminAccountPasswordRequiresAuthRPC(t *testing.T) {
	users := &fakeBootstrapUserRPC{}
	if _, err := EnsureAdminAccount(context.Background(), commonconfig.AdminBootstrapConfig{
		Email:    "amin@example.test",
		Password: "admin-secret-pw",
	}, users, nil); err == nil {
		t.Fatal("configured password without auth rpc should fail")
	}
	if users.createReq == nil {
		t.Fatal("admin account should still be ensured before credential setup fails")
	}
}

func TestEnsureAdminAccountPasswordErrorPropagates(t *testing.T) {
	users := &fakeBootstrapUserRPC{}
	credentials := &fakeAdminCredentialEnsurer{err: rpcerror.ToStatus(apperror.InvalidArgument("password must be 8 to 128 characters"))}
	if _, err := EnsureAdminAccount(context.Background(), commonconfig.AdminBootstrapConfig{
		Email:    "amin@example.test",
		Password: "short",
	}, users, credentials); err == nil {
		t.Fatal("credential setup error should propagate")
	}
}

func TestBootstrapEmailFallsBackToLegacyIdentifier(t *testing.T) {
	cases := map[string]string{
		"amin":          "amin@test.local",
		"AMIN":          "amin@test.local",
		"amin@test.net": "amin@test.net",
		"":              "",
	}
	for identifier, want := range cases {
		cfg := commonconfig.AdminBootstrapConfig{Identifier: identifier}
		if got := cfg.BootstrapEmail(); got != want {
			t.Fatalf("BootstrapEmail(identifier=%q) = %q, want %q", identifier, got, want)
		}
	}
	// 新 env 优先。
	cfg := commonconfig.AdminBootstrapConfig{Email: "root@example.test", Identifier: "amin"}
	if got := cfg.BootstrapEmail(); got != "root@example.test" {
		t.Fatalf("BootstrapEmail should prefer Email, got %q", got)
	}
}
