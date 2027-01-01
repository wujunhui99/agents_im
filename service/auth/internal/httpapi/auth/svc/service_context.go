// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package svc

import (
	"context"
	"errors"
	"log"
	"os"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/service/auth/authclient"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/config"
	"github.com/wujunhui99/agents_im/service/auth/userclient"
	"github.com/zeromicro/go-zero/zrpc"

	"google.golang.org/grpc"
)

var ErrAuthRPCConfigRequired = errors.New("auth rpc client config is required")

// SessionManager authenticates a shared browser-session cookie token and
// revokes it on logout (issue #730). *gateway/auth.Authenticator implements it.
type SessionManager interface {
	Authenticate(ctx context.Context, rawToken string) (token.Claims, error)
	ValidateToken(rawToken string) (token.Claims, error)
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
	AdminAuthRPC authclient.AdminAuth
	AgentAuthRPC authclient.AgentAuth
	PasskeyAuth  authclient.PasskeyAuth
	// AdminLoginLimiter throttles administrator password attempts per (IP, email).
	AdminLoginLimiter AdminLoginLimiter
	// ReviewLogin is the env-gated reviewer password login gate (issue #796),
	// default off. It is separate from AdminLoginLimiter and the admin flow.
	ReviewLogin ReviewLoginConfig
	// ReviewLoginLimiter throttles reviewer password attempts per (IP, email).
	ReviewLoginLimiter AdminLoginLimiter
	// Shared browser session (issue #730): cookie-backed /auth/session and
	// /auth/logout. Both are wired in main; tests may inject fakes.
	SessionManager SessionManager
	UserProfiles   UserProfileLoader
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
		AuthConn:           cli.Conn(),
		Config:             c,
		AuthRPC:            authclient.NewAuth(cli),
		LoginAuthRPC:       authclient.NewLoginAuth(cli),
		AdminAuthRPC:       authclient.NewAdminAuth(cli),
		AgentAuthRPC:       authclient.NewAgentAuth(cli),
		PasskeyAuth:        authclient.NewPasskeyAuth(cli),
		AdminLoginLimiter:  NewFixedWindowAdminLoginLimiter(AdminLoginLimit, AdminLoginWindow),
		ReviewLogin:        loadReviewLoginConfig(),
		ReviewLoginLimiter: NewFixedWindowAdminLoginLimiter(ReviewLoginLimit, ReviewLoginWindow),
	}, nil
}

// ReviewLoginConfig aliases the auth-domain config so ServiceContext callers
// in tests do not need to import the config package directly.
type ReviewLoginConfig = config.ReviewLoginConfig

// loadReviewLoginConfig reads REVIEW_LOGIN_ENABLED / REVIEW_LOGIN_EMAIL. Invalid
// config logs an error and stays disabled (fail closed); other logins are
// unaffected.
func loadReviewLoginConfig() ReviewLoginConfig {
	reviewLogin, err := config.LoadReviewLoginConfigFromEnv(os.Getenv)
	if err != nil {
		log.Printf("review login disabled: %v", err)
		return ReviewLoginConfig{}
	}
	return reviewLogin
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
