// resource 统一管理外部资源：对象存储生命周期（media，原 media-rpc）与外部
// 供应商调用（mail/SES，原 third-rpc）。两个能力域在同一个进程内注册为两个 gRPC
// service，共享端口、Telemetry 与生命周期。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/resource/internal/config"
	httpapi "github.com/wujunhui99/agents_im/service/resource/internal/http"
	mediahttpsvc "github.com/wujunhui99/agents_im/service/resource/internal/http/media/svc"
	mailserver "github.com/wujunhui99/agents_im/service/resource/internal/mail/server"
	medialogic "github.com/wujunhui99/agents_im/service/resource/internal/media/logic"
	mediaserver "github.com/wujunhui99/agents_im/service/resource/internal/media/server"
	"github.com/wujunhui99/agents_im/service/resource/internal/svc"
	mailpb "github.com/wujunhui99/agents_im_protocol/mail/v1"
	mediapb "github.com/wujunhui99/agents_im_protocol/media/v1"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/proc"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	configFile := flag.String("f", "etc/resource.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

// run starts resource: it loads config and serves both media and mail services.
func run(configFile string) {
	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())
	// Moved BFF handlers return apperror through httpx; install the shared error
	// mapping so HTTP status codes stay identical to api-gateway.
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)

	ctx := svc.NewServiceContext(c)

	// 后台清理 tmp/ 残留（中断/失败上传的孤儿对象，EPIC #527 §3）；随进程生命周期运行。
	if ctx.Media.Store != nil {
		go medialogic.NewTempUploadCleaner(ctx.Media.Store).Run(context.Background())
	}

	// Domain HTTP API (media BFF moved from api-gateway, issue #792). The edge
	// gateway authenticates requests and forwards trusted X-Agents-* headers;
	// DeviceAuth is unused by the handlers and stays nil.
	mediaHTTP, err := mediahttpsvc.NewServiceContext(c.Media, nil)
	if err != nil {
		log.Fatalf("build resource media http context: %v", err)
	}
	httpHandler, err := httpapi.NewHandler(c.Name, mediaHTTP)
	if err != nil {
		log.Fatalf("build resource domain http handler: %v", err)
	}
	httpServer := &http.Server{
		Addr:              fmt.Sprintf("0.0.0.0:%d", c.HTTPPort),
		Handler:           observability.TraceMiddleware(httpHandler),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		log.Printf("Starting resource http server at %s...", httpServer.Addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("resource http server failed: %v", err)
		}
	}()

	// Share go-zero's process lifecycle with the gRPC server: on SIGINT/SIGTERM
	// proc runs all shutdown listeners (gRPC GracefulStop + HTTP Shutdown) together.
	shutdownHTTP := sync.OnceFunc(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown resource http server: %v", err)
		}
	})
	proc.AddShutdownListener(shutdownHTTP)

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		mediapb.RegisterMediaServer(grpcServer, mediaserver.NewMediaServer(ctx.Media))
		mailpb.RegisterMailServer(grpcServer, mailserver.NewMailServer(ctx.Mail))

		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	// 统一记录 server-fault 错误（带 trace_id），避免 handler 返回 Internal 时服务端沉默（#630）。
	s.AddUnaryInterceptors(observability.ErrorLogUnaryServerInterceptor())
	defer s.Stop()

	fmt.Printf("Starting resource server at %s...\n", c.ListenOn)
	s.Start()
	// s.Start returns after go-zero's graceful gRPC shutdown; make sure the
	// concurrent HTTP shutdown has completed before the process exits.
	shutdownHTTP()
}
