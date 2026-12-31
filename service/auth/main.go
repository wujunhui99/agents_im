// auth 是合并后的 DDD 领域服务：
//   - gRPC（0.0.0.0:9090）：user.v1.User、auth.v1.Auth、agentowners.v1.AgentOwners；
//   - HTTP（0.0.0.0:8089）：OAuth 2.1 授权服务器（/c/auth/oauth/* 与根路径
//     discovery）、Google/GitHub 社交登录（/c/auth/{google,github}/{start,exchange}）、
//     内部权益 API（/internal/entitlements/agents）、/healthz、/readyz、/metrics。
//
// 两个 server 在同一进程、同一份配置与生命周期下运行；收到 SIGINT/SIGTERM
// 时同时优雅关闭。数据库表、JWT secret、Redis session key 与 SSO cookie 均保持
// 原 identity/oauth + identity/rpc 契约不变。
package main

import (
	"context"
	"flag"
	"log"
	"os/signal"
	"syscall"
	"time"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/auth/internal/app"
)

func main() {
	configFile := flag.String("f", "etc/auth.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

func run(configFile string) {
	observability.InstallRedactingLogger()
	observability.StartPProfFromEnv("PPROF_ADDR")

	c, err := app.LoadConfig(configFile)
	if err != nil {
		log.Fatalf("auth config: %v", err)
	}
	if c.IdentityInternalToken == "" {
		log.Printf("auth: IDENTITY_INTERNAL_TOKEN is not configured; /internal/entitlements/agents returns 503")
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

	a, err := app.New(c)
	if err != nil {
		log.Fatalf("init auth service: %v", err)
	}
	defer func() {
		if err := a.Close(); err != nil {
			log.Printf("close auth service: %v", err)
		}
	}()
	if err := a.Start(); err != nil {
		log.Fatalf("start auth service: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	select {
	case <-ctx.Done():
		log.Printf("received shutdown signal, stopping gRPC and HTTP servers")
	case err := <-a.Errors():
		if err != nil {
			log.Printf("auth server error: %v", err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown auth service: %v", err)
	}
}
