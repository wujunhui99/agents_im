// mcp-gateway 是无状态 MCP 2026-07-28 入口（issue #704 P1，端口 8090）。
//
// 设计要点：
//   - 官方 go-sdk StreamableHTTPOptions{Stateless: true}：不建 session 表，不实现
//     initialize 握手，server/discover 由 SDK 提供；旧协议版本被 SDK 拒绝。
//   - OAuth 2.1 access token（HS256，与 identity OAuth server 共用 secret）走
//     Bearer 校验 + aud/typ/scope 校验；oauth_tokens 行用于即时撤销。
//   - 每个 tools/call 逐 tool scope、per (agent, tool) token bucket 限流，并写
//     mcp_tool_calls 审计（只存参数摘要）。
//   - 业务能力复用现有 msg-rpc / social-rpc / identity-rpc，不新增通信通道。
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
	"github.com/zeromicro/go-zero/zrpc"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/admin/rpc/adminclient"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/config"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/gateway"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/store"
	"github.com/wujunhui99/agents_im/service/msg/rpc/msgclient"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/agentsocialv1"
	"github.com/wujunhui99/agents_im/service/social/rpc/friendsclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/groupsclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/organizationsclient"
)

func main() {
	configFile := flag.String("f", "etc/mcp-gateway.yaml", "the config file")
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
		log.Fatalf("mcp-gateway config: %v", err)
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
		log.Fatalf("open mcp-gateway store: %v", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			log.Printf("close mcp-gateway store: %v", err)
		}
	}()

	msgConn, err := zrpc.NewClient(c.MsgRPC)
	if err != nil {
		log.Fatalf("build msg rpc client: %v", err)
	}
	socialConn, err := zrpc.NewClient(c.SocialRPC)
	if err != nil {
		log.Fatalf("build social rpc client: %v", err)
	}
	identityConn, err := zrpc.NewClient(c.IdentityRPC)
	if err != nil {
		log.Fatalf("build identity rpc client: %v", err)
	}
	rpcBackend := backend.NewRPCBackend(
		msgclient.NewMsg(msgConn),
		groupsclient.NewGroups(socialConn),
		friendsclient.NewFriends(socialConn),
		userclient.NewUser(identityConn),
	).WithAgentOwners(agentownersv1.NewAgentOwnersClient(identityConn.Conn())).
		WithAgentSocial(agentsocialv1.NewAgentSocialClient(socialConn.Conn()))
	if c.ResourceRPC.Target != "" || len(c.ResourceRPC.Endpoints) > 0 || (len(c.ResourceRPC.Etcd.Hosts) > 0 && c.ResourceRPC.Etcd.Key != "") {
		resourceConn, err := zrpc.NewClient(c.ResourceRPC)
		if err != nil {
			log.Fatalf("build resource rpc client: %v", err)
		}
		rpcBackend.WithMedia(mediaclient.NewMedia(resourceConn))
	}
	var mailBackend backend.MailBackend
	if c.Mailbox.BaseURL != "" {
		mailBackend = backend.NewMailHTTPBackend(
			c.Mailbox.BaseURL,
			c.Mailbox.InternalToken,
			time.Duration(c.Mailbox.TimeoutMs)*time.Millisecond,
		)
		if c.Mailpay.BaseURL != "" {
			mailBackend = backend.WithMailBilling(
				mailBackend,
				c.Mailpay.BaseURL,
				c.Mailpay.InternalToken,
				time.Duration(c.Mailpay.TimeoutMs)*time.Millisecond,
			)
		}
	}
	var feedbackBackend backend.FeedbackBackend
	if c.AdminRPC.Target != "" || len(c.AdminRPC.Endpoints) > 0 || (len(c.AdminRPC.Etcd.Hosts) > 0 && c.AdminRPC.Etcd.Key != "") {
		adminConn, err := zrpc.NewClient(c.AdminRPC)
		if err != nil {
			log.Fatalf("build admin rpc client: %v", err)
		}
		feedbackBackend = backend.NewFeedbackRPCBackend(adminclient.NewAdmin(adminConn))
	}

	tokens := token.NewHMACTokenManager(c.TokenAuth.AccessSecret, time.Hour)
	// The revocation lookup is cached for TokenCache.TTLMillis (default 30s) so
	// PostgreSQL jitter cannot amplify into MCP-wide 503s. /oauth/revoke is
	// therefore visible on this gateway within that TTL, not instantly.
	tokenCacheTTL := time.Duration(c.TokenCache.TTLMillis) * time.Millisecond
	if c.TokenCache.Disabled {
		tokenCacheTTL = 0
	}
	revocation := auth.NewCachedRevocationChecker(st, tokenCacheTTL, c.TokenCache.MaxEntries)
	validator := auth.New(
		tokens,
		c.PublicURL,
		c.IssuerURL,
		c.PublicURL+"/.well-known/oauth-protected-resource",
		revocation,
	)
	srv := gateway.NewSurfaces(gateway.Options{
		Config:    c,
		Backend:   rpcBackend,
		Mail:      mailBackend,
		MailOrgs:  backend.NewOrgRPCBackend(organizationsclient.NewOrganizations(socialConn)),
		Feedback:  feedbackBackend,
		Listeners: st,
		Audit:     st,
		Validator: validator,
		Logger:    log.Default(),
	})

	mux := srv.Handler()
	mux.HandleFunc("GET /healthz", health.LivenessHandler(c.Name))
	mux.HandleFunc("GET /readyz", health.ReadinessHandler(c.Name, func(r *http.Request) []health.Check {
		err := st.Ping(r.Context())
		return []health.Check{
			health.ComponentCheck("postgres", err == nil, errorMessage(err)),
			health.ComponentCheck("message_backend", rpcBackend != nil, "configured"),
		}
	}))
	// /metrics is scrape-only: Prometheus inside the cluster gets the registry,
	// a public/ingress request gets 404 (issue #704 L6).
	mux.HandleFunc("GET /metrics", observability.PrivateMetricsHandler())

	httpServer := &http.Server{
		Addr:              c.Addr(),
		Handler:           observability.TraceMiddleware(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("%s listening on %s (resource=%s issuer=%s)", c.Name, httpServer.Addr, c.PublicURL, c.IssuerURL)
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
