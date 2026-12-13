// api-gateway 是 agents_im 的 REST BFF（无状态，可多副本）。
//
// 职责边界（与 service/msg-gateway 拆分后）：
//   - HTTP API（RestConf.Host:RestConf.Port，8080）：user/auth/friends/groups/
//     msg/media/admin 七个域名路由、JWT 中间件、CORS、限流与错误映射；
//   - 配置驱动的路由表（RoutesFile，ConfigMap 挂载 + 热加载）；
//   - 健康/指标面（healthz/readyz/metrics）。
//
// WebSocket、presence 与 gateway.v1 下行推送 gRPC 在 service/msg-gateway。
// 两个进程共享 pkg/gateway/auth 的 JWT + jti 会话语义：一次登录换 jti 会同时
// 让旧 token 的 HTTP 请求（本服务）与 WS 连接（msg-gateway）失效。
package main

// buildkit ci verification.

// ci: verify UAT pipeline after runner checkout/image fixes.

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest/httpx"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/config"
	adminsvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	authsvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	friendssvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/friends/svc"
	groupssvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/svc"
	mediasvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/media/svc"
	momentssvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/svc"
	msgsvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	organizationssvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	usersvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/ready"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/routes"
)

func main() {
	configFile := flag.String("f", "etc/api-gateway.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

// featureFlagsHandler exposes deploy-time switches to the Web. Production omits
// the AI helper env entirely, so the entry stays hidden there.
func featureFlagsHandler(w http.ResponseWriter, _ *http.Request) {
	enabled := strings.EqualFold(strings.TrimSpace(os.Getenv("FEATURES_PAYMENTS_ENABLED")), "true")
	w.Header().Set("Content-Type", "application/json")
	// Feature switches are deploy-time state; never let a browser or
	// intermediary serve an old response after a rollout.
	w.Header().Set("Cache-Control", "no-store")
	passkeyEnabled := strings.EqualFold(strings.TrimSpace(os.Getenv("PASSKEY_ENABLED")), "true")
	// One shared platform helper, opted in per deployment. Without both
	// the switch and an explicit public id the Web entry stays hidden;
	// the name is display-only and falls back to localized copy in Web.
	aiHelperID := strings.TrimSpace(os.Getenv("AI_HELPER_PUBLIC_ID"))
	aiHelperEnabled := strings.EqualFold(strings.TrimSpace(os.Getenv("AI_HELPER_ENABLED")), "true") && aiHelperID != ""
	aiHelperName := strings.TrimSpace(os.Getenv("AI_HELPER_NAME"))
	_ = json.NewEncoder(w).Encode(map[string]any{
		"payments_enabled":    enabled,
		"passkey_enabled":     passkeyEnabled,
		"ai_helper_enabled":   aiHelperEnabled,
		"ai_helper_public_id": aiHelperID,
		"ai_helper_name":      aiHelperName,
		"environment":         os.Getenv("AGENTS_IM_ENV"),
	})
}

// run loads the api-gateway config and serves the REST BFF on 8080.
func run(configFile string) {
	observability.InstallRedactingLogger()
	observability.StartPProfFromEnv("PPROF_ADDR")
	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())

	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)

	shutdownTracing, err := observability.InitServiceTracing(context.Background(), c.Tracing, c.Name)
	if err != nil {
		log.Fatalf("init tracing: %v", err)
	}
	defer func() {
		if err := observability.ShutdownTracing(shutdownTracing); err != nil {
			log.Printf("shutdown tracing: %v", err)
		}
	}()

	// One Redis client for the active-session (jti) store. It mirrors the
	// msg-gateway wiring so both services apply the same session semantics.
	redisClient := newSharedRedisClient(c.Redis)
	defer func() {
		if err := redisClient.Close(); err != nil {
			log.Printf("close redis client: %v", err)
		}
	}()
	sessionStore := middleware.NewRedisSessionStoreWithClient(redisClient)
	authenticator := gatewayauth.New(c.Auth, sessionStore).
		WithSessionCache(gatewayauth.SessionCacheOptions{
			TTL:        time.Duration(c.SessionCache.TTLMillis) * time.Millisecond,
			MaxEntries: c.SessionCache.MaxEntries,
		})
	httpAuth := authenticator.HTTPMiddleware()

	userCtx, err := usersvc.NewServiceContext(c.User, httpAuth)
	if err != nil {
		log.Fatalf("build user api context: %v", err)
	}
	authCtx, err := authsvc.NewServiceContext(c.AuthAPI)
	if err != nil {
		log.Fatalf("build auth api context: %v", err)
	}
	// Login-device management talks to the raw store: only token validation goes
	// through the positive cache, so a revoke is never served from stale state.
	authCtx.SetSessions(sessionStore)
	friendsCtx, err := friendssvc.NewServiceContext(c.Friends, httpAuth)
	if err != nil {
		log.Fatalf("build friends api context: %v", err)
	}
	groupsCtx, err := groupssvc.NewServiceContext(c.Groups, httpAuth)
	if err != nil {
		log.Fatalf("build groups api context: %v", err)
	}
	organizationsCtx, err := organizationssvc.NewServiceContext(c.Organizations, httpAuth)
	if err != nil {
		log.Fatalf("build organizations api context: %v", err)
	}
	msgCtx, err := msgsvc.NewServiceContext(c.Msg, httpAuth)
	if err != nil {
		log.Fatalf("build msg api context: %v", err)
	}
	adminCtx, err := adminsvc.NewServiceContext(c.Admin, httpAuth)
	if err != nil {
		log.Fatalf("build admin api context: %v", err)
	}
	mediaCtx, err := mediasvc.NewServiceContext(c.Media, httpAuth)
	if err != nil {
		log.Fatalf("build media api context: %v", err)
	}
	momentsCtx, err := momentssvc.NewServiceContext(c.Moments, httpAuth)
	if err != nil {
		log.Fatalf("build moments api context: %v", err)
	}

	// Real dependency readiness (issue #704 L6): one TCP dial per distinct
	// downstream RPC address plus a Redis PING for the jti session store. The
	// BFF does not own PostgreSQL, so PG is not probed here.
	readiness := ready.NewFromConfig(c, func(ctx context.Context) error {
		return redisClient.Ping(ctx).Err()
	})

	// Probes stay code-registered by name but are routed through the table, so
	// the ConfigMap decides they are served; health endpoints never require auth.
	// /healthz stays process-only; /metrics is served only to in-cluster scrapers.
	probes := map[string]http.HandlerFunc{
		"healthz": healthHandler(c.Name),
		"readyz": health.ReadinessHandler(c.Name, func(r *http.Request) []health.Check {
			return readiness.Checks(r.Context())
		}),
		"metrics": observability.PrivateMetricsHandler(),
		// Runtime feature flags. ConfigMap/env decides what UAT may expose;
		// production keeps payments off until the release switch is flipped.
		"features": featureFlagsHandler,
	}
	contexts := httpDomainContexts{
		User:          userCtx,
		Auth:          authCtx,
		Friends:       friendsCtx,
		Groups:        groupsCtx,
		Organizations: organizationsCtx,
		Msg:           msgCtx,
		Admin:         adminCtx,
		Media:         mediaCtx,
		Moments:       momentsCtx,
	}
	catalog, err := buildUpstreamCatalog(contexts)
	if err != nil {
		log.Fatalf("build upstream catalog: %v", err)
	}
	handlers, err := buildHandlerRegistry(contexts, probes)
	if err != nil {
		log.Fatalf("build handler registry: %v", err)
	}
	routeManager, err := routes.NewManager(routes.ManagerOptions{
		Path: resolveRoutesFile(configFile, c.RoutesFile),
		Options: routes.Options{
			Handlers: handlers,
			Catalog:  catalog,
			Roles:    routes.NewAdminRoleResolver(contexts.Admin.AdminConn),
			Auth:     routes.Middleware(httpAuth),
		},
	})
	if err != nil {
		// Startup failure first: an unknown routing table must never serve traffic.
		log.Fatalf("api-gateway routes: %v", err)
	}
	routeStats := routeManager.Stats()
	log.Printf("api-gateway http routes file=%s version=%d total=%d rpc=%d handler=%d",
		routeStats.ConfigPath, routeStats.Version, routeStats.Total, routeStats.RPC, routeStats.Handler)
	routeCtx, stopRouteWatcher := context.WithCancel(context.Background())
	defer stopRouteWatcher()
	go routeManager.Run(routeCtx)

	apiServer := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", c.Host, c.Port),
		Handler:           observability.TraceMiddleware(routeManager),
		ReadHeaderTimeout: 5 * time.Second,
	}
	apiErrCh := make(chan error, 1)
	go func() {
		log.Printf("%s http api listening on %s", c.Name, apiServer.Addr)
		apiErrCh <- apiServer.ListenAndServe()
	}()

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-signalCh:
		log.Printf("received %s, shutting down", sig)
	case err := <-apiErrCh:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("api-gateway http server failed: %v", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := apiServer.Shutdown(ctx); err != nil {
		log.Printf("shutdown api-gateway http server: %v", err)
	}
}

// resolveRoutesFile picks the live route table path. GATEWAY_ROUTES_FILE wins
// over the config value; relative paths resolve against the -f config file so
// local go run works from any working directory; the final default is the
// ConfigMap mount point /config/routes.yaml.
func resolveRoutesFile(configFile, configured string) string {
	path := strings.TrimSpace(os.Getenv("GATEWAY_ROUTES_FILE"))
	if path == "" {
		path = strings.TrimSpace(configured)
	}
	if path == "" {
		path = "/config/routes.yaml"
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(configFile), path)
	}
	return filepath.Clean(path)
}

func healthHandler(serviceName string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		response.WriteOK(w, map[string]string{"service": serviceName, "status": "ok"})
	}
}

// newSharedRedisClient builds the Redis client used by the session store.
// Defaults match the other services so a missing REDIS_ADDR keeps local runs
// working while production injects the in-cluster address.
func newSharedRedisClient(cfg appconfig.RedisConfig) *redis.Client {
	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		addr = appconfig.DefaultRedisConfig().Addr
	}
	return redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})
}
