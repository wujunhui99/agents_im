// oauth 是 identity 域内的浏览器认证服务：
//   - MCP OAuth 2.1 授权服务器（RFC 8414 / 9728 / 6749 / 7009，issue #704 P1）；
//   - 人类 Google OIDC 登录（Authorization Code + PKCE，issue #704）。
//
// 单独进程而非塞进 identity-rpc：两条流程都有独立的 HTTP 契约与浏览器页面，
// 独立部署可以单独扩缩与回滚；它仍属于 identity 域，只读写 identity 拥有的表
// （oauth_* 由 034、account_identities 由 036 新建；accounts / auth_credentials /
// agent_credentials 只读或经 user.v1.User 写入）。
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
	"strings"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/zrpc"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/config"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/github"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/google"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/server"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
)

func main() {
	configFile := flag.String("f", "etc/oauth.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

func run(configFile string) {
	observability.InstallRedactingLogger()
	observability.StartPProfFromEnv("PPROF_ADDR")
	if err := gatewayauth.ValidateSessionCookieConfig(); err != nil {
		log.Fatalf("oauth session cookie config: %v", err)
	}

	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		log.Fatalf("oauth config: %v", err)
	}
	if c.IdentityInternalToken == "" {
		log.Printf("oauth: IDENTITY_INTERNAL_TOKEN is not configured; /internal/entitlements/agents returns 503")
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
	loginTokens := token.NewHMACTokenManager(c.TokenAuth.AccessSecret, time.Duration(c.TokenAuth.AccessExpire)*time.Second)

	redisClient := newRedisClient(c.SessionRedis)
	defer func() {
		if err := redisClient.Close(); err != nil {
			log.Printf("close redis client: %v", err)
		}
	}()
	sessions := middleware.NewRedisSessionStoreWithClient(redisClient)

	options := []server.Option{
		server.WithLoginTokens(loginTokens),
		server.WithSessions(sessions),
	}
	if c.Google.Enabled() || c.GitHub.Enabled() {
		// Both social-login flows resolve/create human accounts through
		// identity-rpc and record the login session in Redis.
		userRPC, err := zrpc.NewClient(c.UserRPC)
		if err != nil {
			log.Fatalf("build user rpc client: %v", err)
		}
		defer func() {
			if err := userRPC.Conn().Close(); err != nil {
				log.Printf("close user rpc: %v", err)
			}
		}()
		options = append(options, server.WithUsers(userclient.NewUser(userRPC), userclient.NewAccountDirectory(userRPC)))
	}
	if c.Google.Enabled() {
		googleHTTPClient, err := newGoogleHTTPClient()
		if err != nil {
			log.Fatalf("google oauth egress: %v", err)
		}
		if googleHTTPClient == nil {
			log.Printf("google oauth: OIDC egress direct (GOOGLE_FETCH_PROXY is empty)")
		} else {
			log.Printf("google oauth: OIDC egress through GOOGLE_FETCH_PROXY")
		}
		provider, err := google.NewProvider(google.Config{
			Issuer:       c.Google.Issuer,
			ClientID:     c.Google.ClientID,
			ClientSecret: c.Google.ClientSecret,
			RedirectURL:  c.Google.RedirectURL,
			HTTPClient:   googleHTTPClient,
		})
		if err != nil {
			log.Fatalf("google oidc config: %v", err)
		}
		options = append(options, server.WithGoogle(provider, google.NewRedisStateStore(redisClient)))
	}
	if c.GitHub.Enabled() {
		provider, err := github.NewProvider(github.Config{
			ClientID:     c.GitHub.ClientID,
			ClientSecret: c.GitHub.ClientSecret,
			RedirectURL:  c.GitHub.RedirectURL,
			CompleteURL:  c.GitHub.CompleteURL,
			HTTPClient:   newGitHubHTTPClient(),
		})
		if err != nil {
			log.Fatalf("github oauth config: %v", err)
		}
		options = append(options, server.WithGitHub(provider, github.NewRedisStateStore(redisClient)))
	}
	srv := server.New(c, st, tokens, log.Default(), options...)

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

// newRedisClient builds the login-session Redis client. An empty Addr falls back
// to the shared default so local runs keep working; Google login is only enabled
// when Config.Validate saw a configured Redis.
func newRedisClient(cfg appconfig.RedisConfig) *redis.Client {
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

func errorMessage(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("ping failed: %v", err)
}
