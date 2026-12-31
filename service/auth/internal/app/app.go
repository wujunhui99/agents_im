// Package app assembles the merged auth service: one process serving both the
// gRPC face (user.v1.User, auth.v1.Auth, agentowners.v1.AgentOwners) and the
// HTTP face (OAuth 2.1, social login, internal entitlements, probes, metrics).
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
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
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/auth/agentownersv1"
	rootconfig "github.com/wujunhui99/agents_im/service/auth/internal/config"
	"github.com/wujunhui99/agents_im/service/auth/internal/egress"
	httpconfig "github.com/wujunhui99/agents_im/service/auth/internal/http/config"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/github"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/google"
	oauthserver "github.com/wujunhui99/agents_im/service/auth/internal/http/server"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
	bffhttpapi "github.com/wujunhui99/agents_im/service/auth/internal/httpapi"
	bffauthconfig "github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/config"
	bffauthsvc "github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/svc"
	bffuserconfig "github.com/wujunhui99/agents_im/service/auth/internal/httpapi/user/config"
	bffusersvc "github.com/wujunhui99/agents_im/service/auth/internal/httpapi/user/svc"
	authserver "github.com/wujunhui99/agents_im/service/auth/internal/rpc/auth/server"
	authsvc "github.com/wujunhui99/agents_im/service/auth/internal/rpc/auth/svc"
	rpcsvc "github.com/wujunhui99/agents_im/service/auth/internal/rpc/svc"
	userserver "github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/server"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"github.com/zeromicro/go-zero/rest/httpx"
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

	bffAuthCtx *bffauthsvc.ServiceContext
	bffUserCtx *bffusersvc.ServiceContext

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
	if err := c.ValidateNormalized(); err != nil {
		return c, fmt.Errorf("auth config: %w", err)
	}
	return c, nil
}

// New builds every dependency and both server handlers. It does not listen;
// call Start to begin serving.
func New(c rootconfig.Config) (*App, error) {
	c = c.Normalize()
	if err := c.ValidateNormalized(); err != nil {
		return nil, err
	}
	if err := gatewayauth.ValidateSessionCookieConfig(); err != nil {
		return nil, fmt.Errorf("auth session cookie config: %w", err)
	}
	// BFF handlers use go-zero httpx and must render the same error envelope
	// as the old api-gateway. OAuth handlers write their own JSON and are
	// unaffected by this global error handler.
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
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

	// Hosted auth / agent / user BFF handlers. Their ServiceContexts call this
	// process's own gRPC listener over loopback (NonBlock clients) and the
	// session manager reuses the shared JWT + Redis session store.
	bffAuthCtx, bffUserCtx, bffHandler, err := newBFFHandler(c, sessions)
	if err != nil {
		closeIfNeeded(st, redisClient)
		return nil, err
	}

	oauthMux := oauthSrv.Handler(observability.MetricsHandler())
	oauthMux.HandleFunc("GET /healthz", health.LivenessHandler(c.Name))
	oauthMux.HandleFunc("GET /readyz", health.ReadinessHandler(c.Name, func(r *http.Request) []health.Check {
		err := st.Ping(r.Context())
		return []health.Check{health.ComponentCheck("postgres", err == nil, errorMessage(err))}
	}))
	mux := dispatchHTTP(oauthMux, bffHandler)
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
		closeBFFClients(bffAuthCtx, bffUserCtx)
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
		bffAuthCtx: bffAuthCtx,
		bffUserCtx: bffUserCtx,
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
		defer close(a.grpcDone)
		defer func() {
			if r := recover(); r != nil {
				a.reportError(fmt.Errorf("gRPC server failed: %v", r))
			}
		}()
		a.rpcServer.Start()
	}()
	// Wait for the gRPC listener before serving HTTP: the hosted BFF handlers
	// call this process's own gRPC services over loopback, so HTTP must not
	// accept BFF traffic while the gRPC face is still binding.
	if err := a.waitForGRPC(); err != nil {
		return err
	}
	go func() {
		err := a.httpServer.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.reportError(fmt.Errorf("HTTP server failed: %w", err))
		}
	}()
	a.logger.Printf("%s listening on gRPC %s and HTTP %s (issuer=%s resource=%s)",
		a.cfg.Name, a.cfg.RPC.ListenOn, a.httpCfg.Addr(), a.httpCfg.IssuerURL, a.httpCfg.ResourceURL)
	return nil
}

// waitForGRPC waits until the process gRPC listener accepts TCP connections or
// the gRPC server reports a startup failure. BFF clients are NonBlock, so this
// is only a readiness barrier and never dials from the client constructors.
func (a *App) waitForGRPC() error {
	addr := loopbackEndpoint(a.cfg.RPC.ListenOn)
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case serverErr := <-a.errCh:
			if serverErr != nil {
				return serverErr
			}
		case <-a.grpcDone:
			select {
			case serverErr := <-a.errCh:
				if serverErr != nil {
					return serverErr
				}
			default:
			}
			return fmt.Errorf("gRPC server exited before listening on %s", a.cfg.RPC.ListenOn)
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("gRPC server not ready on %s: %w", a.cfg.RPC.ListenOn, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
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
		if err := closeBFFClients(a.bffAuthCtx, a.bffUserCtx); err != nil && closeErr == nil {
			closeErr = err
		}
	})
	return closeErr
}

// newBFFHandler builds the auth/user BFF ServiceContexts and their route-table
// handler. Both RPC clients point at this process's own gRPC listener; the
// shared browser-session manager validates real JWT + Redis active sessions.
func newBFFHandler(c rootconfig.Config, sessions middleware.SessionStore) (*bffauthsvc.ServiceContext, *bffusersvc.ServiceContext, http.Handler, error) {
	authCtx, err := bffauthsvc.NewServiceContext(bffauthconfig.Config{AuthRPC: c.BFF.AuthRPC})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build auth httpapi context: %w", err)
	}
	// DeviceAuth stays nil: authentication is enforced by the edge gateway
	// and the moved user handlers do not use it; domainhttp restores claims.
	userCtx, err := bffusersvc.NewServiceContext(bffuserconfig.Config{UserRPC: c.BFF.UserRPC}, nil)
	if err != nil {
		_ = closeBFFClients(authCtx, nil)
		return nil, nil, nil, fmt.Errorf("build user httpapi context: %w", err)
	}
	authCtx.SessionManager = gatewayauth.New(c.TokenAuth, sessions)
	authCtx.UserProfiles = userCtx.UserRPC
	if authCtx.SessionManager == nil || authCtx.UserProfiles == nil || userCtx.UserRPC == nil || userCtx.AccountDirectory == nil || userCtx.AgentOwners == nil {
		_ = closeBFFClients(authCtx, userCtx)
		return nil, nil, nil, errors.New("auth httpapi: required BFF dependencies are missing")
	}
	handler, err := bffhttpapi.NewHandler(&bffhttpapi.Contexts{Auth: authCtx, User: userCtx})
	if err != nil {
		_ = closeBFFClients(authCtx, userCtx)
		return nil, nil, nil, err
	}
	return authCtx, userCtx, handler, nil
}

func closeBFFClients(authCtx *bffauthsvc.ServiceContext, userCtx *bffusersvc.ServiceContext) error {
	var err error
	if authCtx != nil && authCtx.AuthConn != nil {
		if closeErr := authCtx.AuthConn.Close(); closeErr != nil {
			err = closeErr
		}
	}
	if userCtx != nil && userCtx.UserConn != nil {
		if closeErr := userCtx.UserConn.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}
	return err
}

// dispatchHTTP keeps the OAuth/social/internal/probe surface on the existing
// OAuth mux and sends only the moved BFF path families to the domain handler.
// OAuth paths always win, so /c/auth/google/exchange etc. cannot be shadowed.
func dispatchHTTP(oauth, bff http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case isOAuthHTTPPath(path):
			oauth.ServeHTTP(w, r)
		case isBFFHTTPPath(path):
			bff.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func isOAuthHTTPPath(path string) bool {
	switch path {
	case "/healthz", "/readyz", "/metrics":
		return true
	}
	return strings.HasPrefix(path, "/.well-known/") ||
		strings.HasPrefix(path, "/internal/entitlements/") ||
		strings.HasPrefix(path, "/c/auth/oauth/") ||
		strings.HasPrefix(path, "/c/auth/google/") ||
		strings.HasPrefix(path, "/c/auth/github/")
}

func isBFFHTTPPath(path string) bool {
	return strings.HasPrefix(path, "/c/auth/") ||
		strings.HasPrefix(path, "/agent/auth/") ||
		strings.HasPrefix(path, "/agent/credentials/")
}

// loopbackEndpoint maps a wildcard gRPC listen host to 127.0.0.1 so the BFF
// clients in this process can reach the listener without relying on external
// DNS or interfaces.
func loopbackEndpoint(listenOn string) string {
	listenOn = strings.TrimSpace(listenOn)
	host, port, err := net.SplitHostPort(listenOn)
	if err != nil || port == "" {
		return listenOn
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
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
