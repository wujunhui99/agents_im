package svc

import (
	"context"

	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/server"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"

	"google.golang.org/grpc"
)

// localUsers implements userclient.User in-process, so the auth domain can read
// user data without dialing its own gRPC port (127.0.0.1:9090). The extra hop
// made logins time out and trip the circuit breaker under CPU saturation; the
// process already hosts both domains.
type localUsers struct {
	server *server.UserServer
}

// NewLocalUsers adapts a user gRPC server implementation to the user client
// interface used by auth logic.
func NewLocalUsers(s *server.UserServer) userclient.User {
	return &localUsers{server: s}
}

func (l *localUsers) CreateUser(ctx context.Context, in *userclient.CreateUserRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	return l.server.CreateUser(ctx, in)
}

func (l *localUsers) GetUserByIdentifier(ctx context.Context, in *userclient.GetUserByIdentifierRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	return l.server.GetUserByIdentifier(ctx, in)
}

func (l *localUsers) ExistsByIdentifier(ctx context.Context, in *userclient.ExistsByIdentifierRequest, _ ...grpc.CallOption) (*userclient.ExistsByIdentifierResponse, error) {
	return l.server.ExistsByIdentifier(ctx, in)
}

func (l *localUsers) GetUserByID(ctx context.Context, in *userclient.GetUserByIDRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	return l.server.GetUserByID(ctx, in)
}

func (l *localUsers) GetUsersByIDs(ctx context.Context, in *userclient.GetUsersByIDsRequest, _ ...grpc.CallOption) (*userclient.GetUsersByIDsResponse, error) {
	return l.server.GetUsersByIDs(ctx, in)
}

func (l *localUsers) SearchAccounts(ctx context.Context, in *userclient.SearchAccountsRequest, _ ...grpc.CallOption) (*userclient.SearchAccountsResponse, error) {
	return l.server.SearchAccounts(ctx, in)
}

func (l *localUsers) CountAccounts(ctx context.Context, in *userclient.CountAccountsRequest, _ ...grpc.CallOption) (*userclient.CountAccountsResponse, error) {
	return l.server.CountAccounts(ctx, in)
}

func (l *localUsers) UpdateUserProfile(ctx context.Context, in *userclient.UpdateUserProfileRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	return l.server.UpdateUserProfile(ctx, in)
}

func (l *localUsers) UpdateUserAvatar(ctx context.Context, in *userclient.UpdateUserAvatarRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	return l.server.UpdateUserAvatar(ctx, in)
}

func (l *localUsers) CreateTestAccount(ctx context.Context, in *userclient.CreateTestAccountRequest, _ ...grpc.CallOption) (*userclient.CreateTestAccountResponse, error) {
	return l.server.CreateTestAccount(ctx, in)
}

var _ userclient.User = (*localUsers)(nil)
