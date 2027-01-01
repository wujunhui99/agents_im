// api-gateway is the agents_im edge gateway.
//
// It is intentionally thin: routing, JWT + active-session authentication,
// role checks, rate limiting, timeouts, logging/metrics and reverse proxying
// to domain services. Domain HTTP handlers live in their owning service.
package main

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
	"github.com/zeromicro/go-zero/zrpc"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/domainhttp"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/health"
	httproute "github.com/wujunhui99/agents_im/pkg/httproute"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/config"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/ready"
)

func main() {
	configFile := flag.String("f", "etc/api-gateway.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

func run(configFile string) {
	observability.InstallRedactingLogger()
	installHTTPErrorHandler()
	observability.StartPProfFromEnv("PPROF_ADDR")
	if err := gatewayauth.ValidateSessionCookieConfig(); err != nil {
		log.Fatalf("gateway session cookie config: %v", err)
	}
	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())

	shutdownTracing, err := observability.InitServiceTracing(context.Background(), c.Tracing, c.Name)
	if err != nil {
		log.Fatalf("init tracing: %v", err)
	}
	defer func() {
		if err := observability.ShutdownTracing(shutdownTracing); err != nil {
			log.Printf("shutdown tracing: %v", err)
		}
	}()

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

	readiness := ready.NewFromConfig(c, func(ctx context.Context) error {
		return redisClient.Ping(ctx).Err()
	})

	probes := map[string]http.HandlerFunc{
		"healthz": healthHandler(c.Name),
		"readyz": health.ReadinessHandler(c.Name, func(r *http.Request) []health.Check {
			return readiness.Checks(r.Context())
		}),
		"metrics": observability.PrivateMetricsHandler(),
		"features": func(w http.ResponseWriter, _ *http.Request) {
			enabled := strings.EqualFold(strings.TrimSpace(os.Getenv("FEATURES_PAYMENTS_ENABLED")), "true")
			w.Header().Set("Content-Type", "application/json")
			passkeyEnabled := strings.EqualFold(strings.TrimSpace(os.Getenv("PASSKEY_ENABLED")), "true")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"payments_enabled": enabled,
				"passkey_enabled":  passkeyEnabled,
				"environment":      os.Getenv("AGENTS_IM_ENV"),
			})
		},
	}

	handlers := httproute.NewHandlers()
	for name, handler := range probes {
		if err := handlers.Register(name, handler); err != nil {
			log.Fatalf("register probe %s: %v", name, err)
		}
	}
	for name, rawURL := range c.Domains {
		proxy, err := newDomainProxy(name, rawURL)
		if err != nil {
			log.Fatalf("domain %s: %v", name, err)
		}
		if err := handlers.Register("proxy."+name, proxy); err != nil {
			log.Fatalf("register domain proxy %s: %v", name, err)
		}
	}

	var roleResolver httproute.RoleResolver
	var adminClient zrpc.Client
	if hasAdminRPC(c.AdminRPC) {
		adminClient, err = zrpc.NewClient(c.AdminRPC)
		if err != nil {
			log.Fatalf("build admin rpc client: %v", err)
		}
		defer func() {
			if err := adminClient.Conn().Close(); err != nil {
				log.Printf("close admin rpc: %v", err)
			}
		}()
		roleResolver = httproute.NewAdminRoleResolver(adminClient.Conn())
	}

	routeManager, err := httproute.NewManager(httproute.ManagerOptions{
		Path: resolveRoutesFile(configFile, c.RoutesFile),
		Options: httproute.Options{
			Handlers: handlers,
			Catalog:  httproute.NewCatalog(),
			Roles:    roleResolver,
			Auth:     httproute.Middleware(httpAuth),
		},
	})
	if err != nil {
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
		Handler:           observability.TraceMiddleware(domainhttp.StripTrustedHeaders(routeManager)),
		ReadHeaderTimeout: 5 * time.Second,
	}
	apiErrCh := make(chan error, 1)
	go func() {
		log.Printf("%s http edge listening on %s", c.Name, apiServer.Addr)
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

// installHTTPErrorHandler makes gateway-generated errors (authentication,
// roles, rate limits, timeouts) use the same JSON envelope and HTTP status as
// domain services. Without it httpx falls back to go-zero's default handler,
// which returns HTTP 400 text/plain and breaks browser auth-failure handling.
func installHTTPErrorHandler() {
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
}

func hasAdminRPC(c zrpc.RpcClientConf) bool {
	if len(c.Endpoints) > 0 {
		return true
	}
	return strings.TrimSpace(c.Target) != ""
}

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

var _ = apperror.CodeInternal
