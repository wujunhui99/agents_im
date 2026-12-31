// Package app assembles the merged auth service: one process serving both the
// gRPC face (user.v1.User, auth.v1.Auth, agentowners.v1.AgentOwners) and the
// HTTP face (OAuth 2.1, social login, internal entitlements, probes, metrics).
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/proc"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/auth/agentownersv1"
	rootconfig "github.com/wujunhui99/agents_im/service/auth/internal/config"
	"github.com/wujunhui99/agents_im/service/auth/internal/egress"
	httpconfig "github.com/wujunhui99/agents_im/service/auth/internal/http/config"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/github"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/google"
	oauthserver "github.com/wujunhui99/agents_im/service/auth/internal/http/server"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
	authserver "github.com/wujunhui99/agents_im/service/auth/internal/rpc/auth/server"
	authsvc "github.com/wujunhui99/agents_im/service/auth/internal/rpc/auth/svc"
	rpcsvc "github.com/wujunhui99/agents_im/service/auth/internal/rpc/svc"
	userserver "github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/server"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

// App holds every long-lived dependency of the merged auth process.
type App struct {
	cfg     rootconfig.Config
	httpCfg httpconfig.Config
	logger  *log.Logger

	store *store.Postgres
	redis *redis.Client

	rpcServer  *zrpc.RpcServer
	httpServer *http.Server

	grpcDone chan struct{}
	errCh    chan error

	closeOnce    sync.Once
	shutdownOnce sync.Once
	shutdownErr  error
}

// LoadConfig loads the merged YAML config with env expansion, applies defaults
// and validates it.
func LoadConfig(path string) (rootconfig.Config, error) {
	var c rootconfig.Config
	if err := conf.Load(path, &c, conf.UseEnv()); err != nil {
		return c, fmt.Errorf("load auth config: %w", err)
	}
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		return c, fmt.Errorf("auth config: %w", err)
	}
	return c, nil
}

// New builds every dependency and both server handlers. It does not listen;
// call Start to begin serving.
func New(c rootconfig.Config) (*App, error) {
	c = c.Normalize()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if err := gatewayauth.ValidateSessionCookieConfig(); err != nil {
		return nil, fmt.Errorf("auth session cookie config: %w", err)
	}
	httpCfg := c.OAuthConfig().Normalize()
	logger := log.Default()

	st, err := store.NewPostgres(c.DataSource)
	if err != nil {
		return nil, fmt.Errorf("open auth store: %w", err)
	}
	redisClient := newRedisClient(c.SessionRedis)
	sessions := middleware.NewRedisSessionStoreWithClient(redisClient)

	// Two token managers sharing the same HS256 secret but keeping their
	// distinct TTLs: human login JWT (TokenAuth.AccessExpire, default 86400s)
	// and OAuth access tokens (HTTP.AccessTokenTTL, default 3600s).
	oauthTokens := token.NewHMACTokenManager(c.TokenAuth.AccessSecret, time.Duration(httpCfg.AccessTokenTTL)*time.Second)
	loginTokens := token.NewHMACTokenManager(c.TokenAuth.AccessSecret, time.Duration(httpCfg.TokenAuth.AccessExpire)*time.Second)

	// gRPC domain contexts. The user domain is hosted in this process and the
	// auth domain gets the in-process local user adapter, so nothing dials its
	// own gRPC port.
	rpcCtx := rpcsvc.NewServiceContext(c)
	userSrv := userserver.NewUserServer(rpcCtx.User)
	localUsers := authsvc.NewLocalUsers(userSrv)
	rpcCtx.Auth.SetUsers(localUsers)
	rpcCtx.Auth.SetAccounts(localUsers)

	options := []oauthserver.Option{
		oauthserver.WithLoginTokens(loginTokens),
		oauthserver.WithSessions(sessions),
		// Social login resolves/creates human accounts in-process through the
		// same local adapter that implements userclient.User and
		// AccountDirectory (no gRPC self-call to identity).
		oauthserver.WithUsers(localUsers, localUsers),
	}
	if c.HTTP.Google.Enabled() {
		googleHTTPClient, err := egress.NewGoogleHTTPClient()
		if err != nil {
			closeIfNeeded(st, redisClient)
			return nil, fmt.Errorf("google oauth egress: %w", err)
		}
		if googleHTTPClient == nil {
			logger.Printf("google oauth: OIDC egress direct (GOOGLE_FETCH_PROXY is empty)")
		} else {
			logger.Printf("google oauth: OIDC egress through GOOGLE_FETCH_PROXY")
		}
		provider, err := google.NewProvider(google.Config{
			Issuer:       httpCfg.Google.Issuer,
			ClientID:     httpCfg.Google.ClientID,
			ClientSecret: httpCfg.Google.ClientSecret,
			RedirectURL:  httpCfg.Google.RedirectURL,
			HTTPClient:   googleHTTPClient,
		})
		if err != nil {
			closeIfNeeded(st, redisClient)
			return nil, fmt.Errorf("google oidc config: %w", err)
		}
		options = append(options, oauthserver.WithGoogle(provider, google.NewRedisStateStore(redisClient)))
	}
	if c.HTTP.GitHub.Enabled() {
		provider, err := github.NewProvider(github.Config{
			ClientID:     httpCfg.GitHub.ClientID,
			ClientSecret: httpCfg.GitHub.ClientSecret,
			RedirectURL:  httpCfg.GitHub.RedirectURL,
			CompleteURL:  httpCfg.GitHub.CompleteURL,
			HTTPClient:   egress.NewGitHubHTTPClient(),
		})
		if err != nil {
			closeIfNeeded(st, redisClient)
			return nil, fmt.Errorf("github oauth config: %w", err)
		}
		options = append(options, oauthserver.WithGitHub(provider, github.NewRedisStateStore(redisClient)))
	}
	oauthSrv := oauthserver.New(httpCfg, st, oauthTokens, logger, options...)

	mux := oauthSrv.Handler(observability.MetricsHandler())
	mux.HandleFunc("GET /healthz", health.LivenessHandler(c.Name))
	mux.HandleFunc("GET /readyz", health.ReadinessHandler(c.Name, func(r *http.Request) []health.Check {
		err := st.Ping(r.Context())
		return []health.Check{health.ComponentCheck("postgres", err == nil, errorMessage(err))}
	}))
	httpServer := &http.Server{
		Addr:              c.HTTPAddr(),
		Handler:           observability.TraceMiddleware(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
	}

	rpcServer, err := zrpc.NewServer(c.RPC, func(grpcServer *grpc.Server) {
		userpb.RegisterUserServer(grpcServer, userSrv)
		authpb.RegisterAuthServer(grpcServer, authserver.NewAuthServer(rpcCtx.Auth))
		agentownersv1.RegisterAgentOwnersServer(grpcServer, userserver.NewAgentOwnersServer(rpcCtx.User))
		if c.RPC.Mode == service.DevMode || c.RPC.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	if err != nil {
		closeIfNeeded(st, redisClient)
		return nil, fmt.Errorf("build grpc server: %w", err)
	}
	// 统一记录 server-fault 错误（带 trace_id），避免 handler 返回 Internal 时服务端沉默（#630）。
	rpcServer.AddUnaryInterceptors(observability.ErrorLogUnaryServerInterceptor())

	return &App{
		cfg:        c,
		httpCfg:    httpCfg,
		logger:     logger,
		store:      st,
		redis:      redisClient,
		rpcServer:  rpcServer,
		httpServer: httpServer,
		grpcDone:   make(chan struct{}),
		errCh:      make(chan error, 2),
	}, nil
}

func closeIfNeeded(st *store.Postgres, redisClient *redis.Client) {
	if st != nil {
		_ = st.Close()
	}
	if redisClient != nil {
		_ = redisClient.Close()
	}
}

// Start launches both servers on their configured addresses and waits briefly
// for the gRPC listener to accept connections.
func (a *App) Start() error {
	go func() {
		err := a.httpServer.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.reportError(fmt.Errorf("HTTP server failed: %w", err))
		}
	}()
	go func() {
		defer close(a.grpcDone)
		defer func() {
			if r := recover(); r != nil {
				a.reportError(fmt.Errorf("gRPC server failed: %v", r))
			}
		}()
		a.rpcServer.Start()
	}()
	a.logger.Printf("%s listening on gRPC %s and HTTP %s (issuer=%s resource=%s)",
		a.cfg.Name, a.cfg.RPC.ListenOn, a.httpCfg.Addr(), a.httpCfg.IssuerURL, a.httpCfg.ResourceURL)
	return nil
}

func (a *App) reportError(err error) {
	select {
	case a.errCh <- err:
	default:
	}
}

// Errors reports unexpected server failures.
func (a *App) Errors() <-chan error {
	return a.errCh
}

// HTTPHandler exposes the HTTP handler (tests and diagnostics).
func (a *App) HTTPHandler() http.Handler {
	if a == nil || a.httpServer == nil {
		return nil
	}
	return a.httpServer.Handler
}

// HTTPAddr exposes the configured HTTP listen address.
func (a *App) HTTPAddr() string {
	if a == nil {
		return ""
	}
	return a.httpServer.Addr
}

// RPCListenOn exposes the configured gRPC listen address.
func (a *App) RPCListenOn() string {
	if a == nil {
		return ""
	}
	return a.cfg.RPC.ListenOn
}

// Shutdown gracefully stops both servers. The go-zero zrpc server registers its
// gRPC GracefulStop with proc; triggering proc.Shutdown invokes it alongside the
// HTTP server shutdown so both faces drain together.
func (a *App) Shutdown(ctx context.Context) error {
	a.shutdownOnce.Do(func() {
		var wg sync.WaitGroup
		var httpErr, grpcErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := a.httpServer.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
				httpErr = fmt.Errorf("shutdown HTTP server: %w", err)
			}
		}()
		go func() {
			defer wg.Done()
			proc.Shutdown()
			select {
			case <-a.grpcDone:
			case <-ctx.Done():
				grpcErr = ctx.Err()
			}
		}()
		wg.Wait()
		if httpErr != nil {
			a.shutdownErr = httpErr
		} else if grpcErr != nil {
			a.shutdownErr = fmt.Errorf("shutdown gRPC server: %w", grpcErr)
		}
	})
	return a.shutdownErr
}

// Close releases the database and Redis handles. Safe to call after Shutdown
// and multiple times.
func (a *App) Close() error {
	var closeErr error
	a.closeOnce.Do(func() {
		if a.store != nil {
			if err := a.store.Close(); err != nil {
				closeErr = err
			}
		}
		if a.redis != nil {
			if err := a.redis.Close(); err != nil && closeErr == nil {
				closeErr = err
			}
		}
	})
	return closeErr
}

// newRedisClient builds the login-session Redis client. An empty Addr falls
// back to the shared default so local runs keep working.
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
