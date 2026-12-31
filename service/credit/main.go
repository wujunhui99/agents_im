// service/credit is an independent prepaid-credit microservice (issue #704).
//
// It is a REST service (default :8092) backed only by PostgreSQL, using the
// credit schema. There is no ticker/cron: every account read or write first
// expires due grants inside its transaction (lazy expiry). Admin endpoints use
// the X-Admin-Token shared secret; business endpoints accept the shared Agent /
// human JWT or an X-Internal-Token service token.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/credit/internal/config"
	creditgrpc "github.com/wujunhui99/agents_im/service/credit/internal/grpcserver"
	"github.com/wujunhui99/agents_im/service/credit/internal/handler"
	"github.com/wujunhui99/agents_im/service/credit/internal/svc"
	creditv1 "github.com/wujunhui99/agents_im/service/credit/pb/creditv1"
)

func main() {
	configFile := flag.String("f", "etc/credit.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

// run loads the credit config and serves it until SIGTERM.
func run(configFile string) {
	observability.InstallRedactingLogger()
	observability.StartPProfFromEnv("PPROF_ADDR")

	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())
	c, err := c.Resolve()
	if err != nil {
		log.Fatalf("resolve credit config: %v", err)
	}

	shutdownTracing, err := observability.InitServiceTracing(context.Background(), c.Tracing, c.Name)
	if err != nil {
		log.Fatalf("init tracing: %v", err)
	}
	defer func() {
		if err := observability.ShutdownTracing(shutdownTracing); err != nil {
			log.Printf("shutdown tracing: %v", err)
		}
	}()

	startupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	serviceContext, err := svc.NewServiceContext(startupCtx, c)
	cancel()
	if err != nil {
		log.Fatalf("build credit service context: %v", err)
	}
	defer serviceContext.Close()

	if c.Admin.Token == "" {
		log.Printf("credit: Admin.Token is empty; /admin/credit/* will fail closed")
	}
	if c.Internal.Token == "" {
		log.Printf("credit: Internal.Token is empty; X-Internal-Token callers are disabled")
	}

	server := rest.MustNewServer(c.RestConf)
	defer server.Stop()
	handler.Register(server, serviceContext.Handler)

	// Optional internal gRPC (CreditService.Grant). Deployments set GRPC_PORT to
	// expose the payment -> credit grant path; without it the exact previous
	// REST surface is kept.
	if rawPort := strings.TrimSpace(os.Getenv("GRPC_PORT")); rawPort != "" {
		port, err := strconv.Atoi(rawPort)
		if err != nil || port <= 0 || port > 65535 {
			log.Fatalf("credit: invalid GRPC_PORT %q", rawPort)
		}
		listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err != nil {
			log.Fatalf("credit: listen grpc: %v", err)
		}
		grpcServer := grpc.NewServer()
		creditv1.RegisterCreditServer(grpcServer, creditgrpc.New(serviceContext.Service, c.Internal.Token))
		healthServer := health.NewServer()
		healthServer.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
		healthpb.RegisterHealthServer(grpcServer, healthServer)
		go func() {
			if err := grpcServer.Serve(listener); err != nil {
				log.Printf("credit: grpc server stopped: %v", err)
			}
		}()
		defer grpcServer.GracefulStop()
		log.Printf("credit: gRPC listening on :%d", port)
	}

	log.Printf("starting credit service at %s:%d", c.Host, c.Port)
	server.Start()
}
