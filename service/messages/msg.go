package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/messages/internal/config"
	messageshttp "github.com/wujunhui99/agents_im/service/messages/internal/http"
	msgconfig "github.com/wujunhui99/agents_im/service/messages/internal/http/msg/config"
	msgsvc "github.com/wujunhui99/agents_im/service/messages/internal/http/msg/svc"
	"github.com/wujunhui99/agents_im/service/messages/internal/server"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/proc"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	configFile := flag.String("f", "etc/messages.yaml", "the config file")
	flag.Parse()
	if err := run(*configFile); err != nil {
		log.Fatalf("messages: %v", err)
	}
}

// run starts the messages service: it loads config and serves.
// tracing 由 go-zero 自带 Telemetry（yaml 配置）驱动：zrpc 内置 otel 拦截器 + ServiceConf 启动 trace agent。
func run(configFile string) error {
	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())
	// Preserve the HTTP contract ({code,message,data} envelope + error status
	// mapping) used by the moved api-gateway msg handlers.
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	observability.StartPProfFromEnv("PPROF_ADDR")
	ctx := svc.NewServiceContext(c)
	// 关闭顺序：先 s.Stop()（停止接新请求），再 Close()（drain 已持久化消息的投递后关闭 gateway 连接）。
	defer ctx.Close()

	httpCtx, closeHTTP, err := newHTTPServiceContext(c)
	if err != nil {
		return err
	}
	defer closeHTTP()
	httpHandler, err := messageshttp.NewHandler(httpCtx)
	if err != nil {
		return fmt.Errorf("build messages http handler: %w", err)
	}
	httpServer := &http.Server{
		Addr:              c.HTTPListenAddr(),
		Handler:           observability.TraceMiddleware(httpHandler),
		ReadHeaderTimeout: 5 * time.Second,
	}
	httpErrCh := make(chan error, 1)
	go func() {
		log.Printf("messages http api listening on %s", httpServer.Addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			httpErrCh <- err
		}
	}()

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

	// gRPC keeps go-zero's process-wide signal handling (proc); run it next to
	// the HTTP server and tear both down from the same lifecycle.
	grpcDone := make(chan struct{})
	go func() {
		defer close(grpcDone)
		s.Start()
	}()

	var httpFailure error
	select {
	case <-proc.Done():
		log.Printf("messages: shutdown signal received, stopping gRPC and HTTP servers")
	case serveErr := <-httpErrCh:
		httpFailure = fmt.Errorf("messages http server failed: %w", serveErr)
		log.Printf("%v", httpFailure)
		// Stop the gRPC server through go-zero's shutdown listeners; the HTTP
		// listener already failed, so both paths converge on cleanup below.
		proc.Shutdown()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("messages: http server shutdown: %v", err)
	}
	select {
	case <-grpcDone:
	case <-shutdownCtx.Done():
		log.Printf("messages: gRPC server did not stop before shutdown timeout")
	}
	return httpFailure
}

// newHTTPServiceContext wires the RPC clients required by the moved msg HTTP
// BFF handlers. The returned cleanup closes those client connections after both
// servers have stopped.
func newHTTPServiceContext(c config.Config) (*msgsvc.ServiceContext, func(), error) {
	if !hasRPCClientConfig(c.UserRPC) {
		return nil, nil, errors.New("messages http api: UserRPC client config is required")
	}
	userCli, err := zrpc.NewClient(c.UserRPC)
	if err != nil {
		return nil, nil, fmt.Errorf("build identity rpc client: %w", err)
	}
	httpCtx, err := msgsvc.NewServiceContext(msgconfig.Config{
		MsgRPC:   c.MsgRPC,
		AdminRPC: c.AdminRPC,
	}, nil)
	if err != nil {
		_ = userCli.Conn().Close()
		return nil, nil, fmt.Errorf("build messages http api context: %w", err)
	}
	httpCtx.Users = userclient.NewUser(userCli)
	httpCtx.AgentOwners = agentownersv1.NewAgentOwnersClient(userCli.Conn())
	closeClients := func() {
		for name, conn := range map[string]*grpc.ClientConn{
			"msg":      httpCtx.MsgConn,
			"admin":    httpCtx.AdminConn,
			"identity": userCli.Conn(),
		} {
			if conn == nil {
				continue
			}
			if err := conn.Close(); err != nil {
				log.Printf("messages: close %s rpc client: %v", name, err)
			}
		}
	}
	return httpCtx, closeClients, nil
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
