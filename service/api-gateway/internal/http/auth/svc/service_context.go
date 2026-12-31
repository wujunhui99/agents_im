// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package svc

import (
	"context"
	"errors"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/authclient"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/zeromicro/go-zero/zrpc"

	"google.golang.org/grpc"
)

var ErrAuthRPCConfigRequired = errors.New("auth rpc client config is required")

// SessionManager authenticates a shared browser-session cookie token and
// revokes it on logout (issue #730). *gateway/auth.Authenticator implements it.
type SessionManager interface {
	Authenticate(ctx context.Context, rawToken string) (token.Claims, error)
	Logout(ctx context.Context, rawToken string) error
}

// UserProfileLoader hydrates the /auth/session response with the user profile.
// userclient.User implements it.
type UserProfileLoader interface {
	GetUserByID(ctx context.Context, in *userclient.GetUserByIDRequest, opts ...grpc.CallOption) (*userclient.UserResponse, error)
}

type ServiceContext struct {
	Config       config.Config
	AuthConn     *grpc.ClientConn
	AuthRPC      authclient.Auth
	LoginAuthRPC authclient.LoginAuth
	AgentAuthRPC authclient.AgentAuth
	PasskeyAuth  authclient.PasskeyAuth
	PasswordAuth authclient.PasswordAuth

	// Shared browser session (issue #730): cookie-backed /auth/session and
	// /auth/logout. Both are wired in main; tests may inject fakes.
	SessionManager SessionManager
	UserProfiles   UserProfileLoader

	// PasswordChangeLimiter throttles POST /auth/password per authenticated
	// account (10/minute by default). Always non-nil in production; tests that
	// build a ServiceContext literal may leave it nil to skip throttling.
	PasswordChangeLimiter PasswordChangeLimiter
}

func NewServiceContext(c config.Config) (*ServiceContext, error) {
	if !hasRPCClientConfig(c.AuthRPC) {
		return nil, ErrAuthRPCConfigRequired
	}
	cli, err := zrpc.NewClient(c.AuthRPC)
	if err != nil {
		return nil, err
	}
	return &ServiceContext{
		AuthConn:              cli.Conn(),
		Config:                c,
		AuthRPC:               authclient.NewAuth(cli),
		LoginAuthRPC:          authclient.NewLoginAuth(cli),
		AgentAuthRPC:          authclient.NewAgentAuth(cli),
		PasskeyAuth:           authclient.NewPasskeyAuth(cli),
		PasswordAuth:          authclient.NewPasswordAuth(cli),
		PasswordChangeLimiter: NewFixedWindowPasswordChangeLimiter(PasswordChangeLimit, PasswordChangeWindow),
	}, nil
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
