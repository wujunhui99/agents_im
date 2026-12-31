// identity-rpc 把 user 与 auth 两个业务域合并成一个进程：user.v1.User 与
// auth.v1.Auth 两个 gRPC service 注册在同一个端口（9090）上，共享 Telemetry
// 与生命周期；contract 包名保持 user.v1 / auth.v1 不变，各域仍保留独立的
// config/logic/model/server/svc。
package main

import (
	"flag"
	"fmt"
	"log"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	authserver "github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/server"
	authsvc "github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/svc"
	userserver "github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/server"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	configFile := flag.String("f", "etc/identity-rpc.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

// run starts identity-rpc: it loads config and serves both user and auth services.
func run(configFile string) {
	observability.InstallRedactingLogger()
	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())
	// 与旧 auth-rpc 一致：未显式配置 JWT secret 时回落到默认值，保持本地可启动。
	if c.TokenAuth.AccessSecret == "" {
		c.TokenAuth.AccessSecret = appconfig.DefaultJWTAuthConfig().AccessSecret
	}
	quota, err := appconfig.ResolveAgentOwnerFreeQuota(c.AgentOwnerFreeQuota)
	if err != nil {
		log.Fatalf("identity-rpc config: %v", err)
	}
	c.AgentOwnerFreeQuota = quota
	ctx := svc.NewServiceContext(c)
	userSrv := userserver.NewUserServer(ctx.User)
	// auth 读用户资料走进程内 user 实现，避免 dial 自身 9090 端口的额外一跳。
	localUsers := authsvc.NewLocalUsers(userSrv)
	ctx.Auth.SetUsers(localUsers)
	ctx.Auth.SetAccounts(localUsers)

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		// 两个域并行注册到同一个 gRPC server：user.v1 与 auth.v1 各自独立，
		// 但共享端口、拦截器与 Telemetry。
		userpb.RegisterUserServer(grpcServer, userSrv)
		authpb.RegisterAuthServer(grpcServer, authserver.NewAuthServer(ctx.Auth))
		agentownersv1.RegisterAgentOwnersServer(grpcServer, userserver.NewAgentOwnersServer(ctx.User))

		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	// 统一记录 server-fault 错误（带 trace_id），避免 handler 返回 Internal 时服务端沉默（#630）。
	s.AddUnaryInterceptors(observability.ErrorLogUnaryServerInterceptor())
	defer s.Stop()

	fmt.Printf("Starting identity-rpc server at %s...\n", c.ListenOn)
	s.Start()
}
