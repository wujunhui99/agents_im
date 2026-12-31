// Package svc 汇总 auth 服务内 user 与 auth 两个业务域的 ServiceContext。
// 两者各自保持独立的依赖与数据层（accounts/profiles vs auth_credentials/
// auth_email_verification_tokens，表不变），但共享同一个进程、端口与 Telemetry。
package svc

import (
	rootconfig "github.com/wujunhui99/agents_im/service/auth/internal/config"
	authconfig "github.com/wujunhui99/agents_im/service/auth/internal/rpc/auth/config"
	authsvc "github.com/wujunhui99/agents_im/service/auth/internal/rpc/auth/svc"
	userconfig "github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/config"
	usersvc "github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/svc"
)

type ServiceContext struct {
	Config rootconfig.Config
	User   *usersvc.ServiceContext
	Auth   *authsvc.ServiceContext
}

func NewServiceContext(c rootconfig.Config) *ServiceContext {
	return &ServiceContext{
		Config: c,
		// 两个域共用同一个 Postgres DataSource 与 resource-rpc 客户端配置；
		// 各自的 svc 只构造本域的 model / 下游 client。
		User: usersvc.NewServiceContext(userconfig.Config{
			DataSource:          c.DataSource,
			ResourceRPC:         c.ResourceRPC,
			AgentOwnerFreeQuota: c.AgentOwnerFreeQuota,
		}),
		Auth: authsvc.NewServiceContext(authconfig.Config{
			TokenAuth:    c.TokenAuth,
			DataSource:   c.DataSource,
			SessionRedis: c.SessionRedis,
			ResourceRPC:  c.ResourceRPC,
		}),
	}
}
