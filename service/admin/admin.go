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
	"github.com/wujunhui99/agents_im/service/admin/internal/config"
	adminhttpconfig "github.com/wujunhui99/agents_im/service/admin/internal/http/admin/config"
	adminsvc "github.com/wujunhui99/agents_im/service/admin/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/admin/internal/httpapi"
	"github.com/wujunhui99/agents_im/service/admin/internal/server"
	"github.com/wujunhui99/agents_im/service/admin/internal/svc"
	adminpb "github.com/wujunhui99/agents_im_protocol/admin/v1"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/proc"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	configFile := flag.String("f", "etc/admin.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

// run starts the admin service: it loads config and serves both the admin gRPC
// API on RpcServerConf.ListenOn and the admin domain HTTP API on HTTPPort.
func run(configFile string) {
	installHTTPErrorHandler()
	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())
	ctx := svc.NewServiceContext(c)

	httpCtx, err := adminsvc.NewServiceContext(adminhttpconfig.Config{
		AdminRPC:       c.AdminRPC,
		UserRPC:        c.UserRPC,
		AuthRPC:        c.AuthRPC,
		AdminBootstrap: c.AdminBootstrap,
		DataSource:     c.DataSource,
	}, noopMiddleware)
	if err != nil {
		log.Fatalf("build admin http service context: %v", err)
	}
	httpHandler, err := httpapi.NewMux(c.Name, httpCtx)
	if err != nil {
		log.Fatalf("admin http routes: %v", err)
	}
	httpServer := &http.Server{
		Addr:              fmt.Sprintf("0.0.0.0:%d", c.HTTPPort),
		Handler:           observability.TraceMiddleware(httpHandler),
		ReadHeaderTimeout: 5 * time.Second,
	}
	httpShutdownDone := make(chan struct{})
	// go-zero's proc runs every shutdown listener in parallel on SIGINT/SIGTERM,
	// so the HTTP face drains together with the gRPC server's GracefulStop.
	proc.AddShutdownListener(func() {
		defer close(httpShutdownDone)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown %s http server: %v", c.Name, err)
		}
	})
	go func() {
		log.Printf("%s http api listening on %s", c.Name, httpServer.Addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("%s http server failed: %v", c.Name, err)
		}
	}()

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		adminpb.RegisterAdminServer(grpcServer, server.NewAdminServer(ctx))

		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	// 统一记录 server-fault 错误（带 trace_id），避免 handler 返回 Internal 时服务端沉默（#630）。
	s.AddUnaryInterceptors(observability.ErrorLogUnaryServerInterceptor())
	defer s.Stop()

	fmt.Printf("Starting rpc server at %s...\n", c.ListenOn)
	s.Start()

	select {
	case <-httpShutdownDone:
	case <-time.After(15 * time.Second):
		log.Printf("%s http server shutdown timed out", c.Name)
	}
}

// installHTTPErrorHandler makes admin handlers return the repository JSON
// error envelope (including request parse failures) instead of go-zero's
// default plain-text error responses.
func installHTTPErrorHandler() {
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
}

// noopMiddleware stands in for the api-gateway JWT middleware: the edge gateway
// already validates the caller and pkg/domainhttp restores its identity headers,
// so the admin BFF only keeps its existing admin-account gate in DeviceAuth.
func noopMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return next
}
