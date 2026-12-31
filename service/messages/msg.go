package main

import (
	"flag"
	"fmt"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/messages/internal/config"
	"github.com/wujunhui99/agents_im/service/messages/internal/server"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	configFile := flag.String("f", "etc/messages.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

// run starts the messages service: it loads config and serves.
// tracing 由 go-zero 自带 Telemetry（yaml 配置）驱动：zrpc 内置 otel 拦截器 + ServiceConf 启动 trace agent。
func run(configFile string) {
	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())
	observability.StartPProfFromEnv("PPROF_ADDR")
	ctx := svc.NewServiceContext(c)
	// 关闭顺序：先 s.Stop()（停止接新请求），再 Close()（drain 已持久化消息的投递后关闭 gateway 连接）。
	defer ctx.Close()

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		msgpb.RegisterMsgServer(grpcServer, server.NewMsgServer(ctx))

		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	// 统一记录 server-fault 错误（带 trace_id），避免 handler 返回 Internal 时服务端沉默（#630）。
	s.AddUnaryInterceptors(observability.ErrorLogUnaryServerInterceptor())
	defer s.Stop()

	if ctx.AsyncProducer != nil {
		fmt.Printf("messages write path: asynchronous (redis-stream, seq-less ACK) + in-process delivery pipeline\n")
	} else {
		fmt.Printf("messages write path: synchronous persistence + in-process delivery pipeline\n")
	}
	fmt.Printf("Starting rpc server at %s...\n", c.ListenOn)
	s.Start()
}
