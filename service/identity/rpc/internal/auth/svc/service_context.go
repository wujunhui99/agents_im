package svc

import (
	"log"
	"os"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/passkey"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mailclient"

	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"github.com/zeromicro/go-zero/zrpc"
)

type ServiceContext struct {
	Config config.Config

	// Tokens/Sessions：签发/校验 JWT 与活跃会话（per-device 单会话，Redis 存储）。
	Tokens   token.Manager
	Sessions middleware.SessionStore

	// 下游微服务 client（直调，不再经 internal/auth adapter）：
	// 注册/登录读用户资料经 user 域；注册验证码经 mail 服务（resource-rpc）。
	Users userclient.User
	// Accounts 是类型化账号查询（GetAccountByEmail / SetAccountEmailVerified），
	// 与 Users 分开是因为同一邮箱可同时存在 human + agent。
	Accounts userclient.AccountDirectory
	Mailer   mailclient.Mail

	// auth 域自有 goctl 数据层。
	Credentials        model.AuthCredentialsModel
	EmailVerifications model.AuthEmailVerificationTokensModel
	AgentCredentials   model.AgentCredentialsModel
	// AccountsGuard 是跨域鉴权读 keystone 例外（详见 model/accounts_guard.go 注释）。
	AccountsGuard model.AccountsGuardModel
	// AgentSuspension 只读 agent_owners.suspended_at，拒绝已暂停 owned Agent
	// 的 token 校验与登录签发（issue #767）。
	AgentSuspension model.AgentSuspensionModel
	// Passkeys 是 Passkey/WebAuthn 能力。PASSKEY_ENABLED=false 时所有方法返回
	// ErrDisabled，不影响既有登录方式。
	Passkeys *passkey.Service
	// ReviewLogin 是 env 配置的评审测试账号密码登录（issue #796）。默认关闭；
	// 缺失/非法配置一律保持关闭，只有显式启用且配置合法时才生效。
	ReviewLogin config.ReviewLoginConfig
}

func NewServiceContext(c config.Config) *ServiceContext {
	conn := postgres.New(c.DataSource)

	// user 域与 auth 同进程：Users 由 main 注入进程内实现，不再 dial 127.0.0.1:9090。
	if !hasRPCClientConfig(c.ResourceRPC) {
		log.Fatalf("mail rpc client config is required")
	}
	mailCli, err := zrpc.NewClient(c.ResourceRPC)
	if err != nil {
		log.Fatalf("build mail rpc client: %v", err)
	}

	return &ServiceContext{
		Config:             c,
		Tokens:             token.NewHMACTokenManager(c.TokenAuth.AccessSecret, time.Duration(c.TokenAuth.AccessExpire)*time.Second),
		Sessions:           middleware.NewRedisSessionStore(c.SessionRedis),
		Users:              nil, // injected by main via SetUsers (in-process user server)
		Accounts:           nil, // injected by main via SetAccounts (in-process user server)
		Mailer:             mailclient.NewMail(mailCli),
		Credentials:        model.NewAuthCredentialsModel(conn),
		EmailVerifications: model.NewAuthEmailVerificationTokensModel(conn),
		AgentCredentials:   model.NewAgentCredentialsModel(conn),
		AccountsGuard:      model.NewAccountsGuardModel(conn),
		AgentSuspension:    model.NewAgentSuspensionModel(conn),
		Passkeys:           newPasskeyService(c, conn),
		ReviewLogin:        loadReviewLoginConfig(),
	}
}

// loadReviewLoginConfig 从环境变量加载评审登录配置。配置非法时记录错误并
// 保持关闭（fail closed），不影响既有邮箱验证码/管理员/Passkey 登录。
func loadReviewLoginConfig() config.ReviewLoginConfig {
	reviewLogin, err := config.LoadReviewLoginConfigFromEnv(os.Getenv)
	if err != nil {
		log.Printf("review login disabled: %v", err)
		return config.ReviewLoginConfig{}
	}
	return reviewLogin
}

// newPasskeyService 从环境变量加载 RP 配置并构造 Passkey 服务。配置非法时直接
// 失败（fail fast），不会静默回退到不安全默认值。
func newPasskeyService(c config.Config, conn sqlx.SqlConn) *passkey.Service {
	passkeyConfig, err := config.LoadPasskeyConfigFromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("load passkey config: %v", err)
	}
	service, err := passkey.New(passkeyConfig, c.SessionRedis,
		model.NewPasskeyCredentialsModel(conn), model.NewAccountLoginStateModel(conn))
	if err != nil {
		log.Fatalf("init passkey service: %v", err)
	}
	return service
}

// SetUsers injects the in-process user implementation used by auth logic.
func (s *ServiceContext) SetUsers(u userclient.User) {
	s.Users = u
}

// SetAccounts injects the typed account lookup implementation used by agent auth.
func (s *ServiceContext) SetAccounts(a userclient.AccountDirectory) {
	s.Accounts = a
}

// hasRPCClientConfig 判断 zrpc 客户端配置是否提供了 Target/Endpoints/Etcd 之一。
func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
