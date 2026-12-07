// social-rpc 把 friends / groups / organizations / moments 四个业务域合并成一个
// 进程：四个 gRPC service 注册在同一个端口（9092）上，共享 Telemetry 与生命周期；
// friends/groups/org 的 contract 包名保持 friends.v1 / groups.v1 / org.v1 不变，
// moments.v1 的 pb 与仓库同仓（service/social/rpc/momentspb），各域仍保留独立的
// config/logic/model/server/svc。
package main

import (
	"flag"
	"fmt"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/config"
	friendsserver "github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/server"
	groupsserver "github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/server"
	momentsserver "github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/server"
	organizationsserver "github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/server"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/svc"
	momentspb "github.com/wujunhui99/agents_im/service/social/rpc/momentspb"
	friendspb "github.com/wujunhui99/agents_im_protocol/friends/v1"
	groupspb "github.com/wujunhui99/agents_im_protocol/groups/v1"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	configFile := flag.String("f", "etc/social-rpc.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

// run starts social-rpc: it loads config and serves friends/groups/organizations/moments.
func run(configFile string) {
	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())
	ctx := svc.NewServiceContext(c)

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		// 各域并行注册到同一个 gRPC server：各自独立，但共享端口、拦截器与 Telemetry。
		friendspb.RegisterFriendsServer(grpcServer, friendsserver.NewFriendsServer(ctx.Friends))
		groupspb.RegisterGroupsServer(grpcServer, groupsserver.NewGroupsServer(ctx.Groups))
		orgpb.RegisterOrganizationsServer(grpcServer, organizationsserver.NewOrganizationsServer(ctx.Organizations))
		momentspb.RegisterMomentsServer(grpcServer, momentsserver.NewMomentsServer(ctx.Moments))

		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	// 统一记录 server-fault 错误（带 trace_id），避免 handler 返回 Internal 时服务端沉默（#630）。
	s.AddUnaryInterceptors(observability.ErrorLogUnaryServerInterceptor())
	defer s.Stop()

	fmt.Printf("Starting social-rpc server at %s...\n", c.ListenOn)
	s.Start()
}
