package svc

import (
	"log"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mailclient"

	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/zrpc"
)

type ServiceContext struct {
	Config config.Config

	// Tokens/Sessions：签发/校验 JWT 与活跃会话（per-device 单会话，Redis 存储）。
	Tokens   token.Manager
	Sessions middleware.SessionStore

	// 下游微服务 client（直调，不再经 internal/auth adapter）：
	// 注册/登录读用户资料经 user 域；注册验证码经 mail 服务（resource-rpc）。
	Users  userclient.User
	Mailer mailclient.Mail

	// auth 域自有 goctl 数据层。
	Credentials        model.AuthCredentialsModel
	EmailVerifications model.AuthEmailVerificationTokensModel
	// AccountsGuard 是跨域鉴权读 keystone 例外（详见 model/accounts_guard.go 注释）。
	AccountsGuard model.AccountsGuardModel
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
		Mailer:             mailclient.NewMail(mailCli),
		Credentials:        model.NewAuthCredentialsModel(conn),
		EmailVerifications: model.NewAuthEmailVerificationTokensModel(conn),
		AccountsGuard:      model.NewAccountsGuardModel(conn),
	}
}

// SetUsers injects the in-process user implementation used by auth logic.
func (s *ServiceContext) SetUsers(u userclient.User) {
	s.Users = u
}

// hasRPCClientConfig 判断 zrpc 客户端配置是否提供了 Target/Endpoints/Etcd 之一。
func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
