// oauth 是 identity 域内的 OAuth 2.1 授权服务器（issue #704 P1）。
//
// 单独进程而非塞进 identity-rpc：授权服务器有独立的 HTTP 契约（RFC 8414 /
// 9728 / 6749 / 7009）与浏览器登录页，独立部署可以单独扩缩与回滚；它仍属于
// identity 域，只读写 identity 拥有的表（oauth_* 由 034 新建，agent_credentials /
// accounts / auth_credentials 只读）。
//
// 端口 8089。MCP gateway（8090）用同一份 HS256 secret 校验 access token；网关本身
// 不调用本进程。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zeromicro/go-zero/core/conf"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/config"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/server"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
)

func main() {
	configFile := flag.String("f", "etc/oauth.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

func run(configFile string) {
	observability.InstallRedactingLogger()
	observability.StartPProfFromEnv("PPROF_ADDR")

	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		log.Fatalf("oauth config: %v", err)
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

	st, err := store.NewPostgres(c.DataSource)
	if err != nil {
		log.Fatalf("open oauth store: %v", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			log.Printf("close oauth store: %v", err)
		}
	}()

	tokens := token.NewHMACTokenManager(c.TokenAuth.AccessSecret, time.Duration(c.AccessTokenTTL)*time.Second)
	srv := server.New(c, st, tokens, log.Default())

	mux := srv.Handler(observability.MetricsHandler())
	mux.HandleFunc("GET /healthz", health.LivenessHandler(c.Name))
	mux.HandleFunc("GET /readyz", health.ReadinessHandler(c.Name, func(r *http.Request) []health.Check {
		err := st.Ping(r.Context())
		return []health.Check{health.ComponentCheck("postgres", err == nil, errorMessage(err))}
	}))

	httpServer := &http.Server{
		Addr:              c.Addr(),
		Handler:           observability.TraceMiddleware(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("%s listening on %s (issuer=%s resource=%s)", c.Name, httpServer.Addr, c.IssuerURL, c.ResourceURL)
		errCh <- httpServer.ListenAndServe()
	}()

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, syscall.SIGINT, syscall.SIGTERM)
	select {
	case sig := <-signalCh:
		log.Printf("received %s, shutting down", sig)
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("%s HTTP server failed: %v", c.Name, err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf("shutdown %s: %v", c.Name, err)
	}
}

func errorMessage(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("ping failed: %v", err)
}
