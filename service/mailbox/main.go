// mailbox is the independent inbound-mail service for agents (default :8091).
//
// It exposes a small internal HTTP API backed by PostgreSQL. The only write
// path from the public internet is the HMAC-signed Cloudflare Email Worker
// webhook; this MVP stores inbound mail but deliberately has no send path.
//
// Configuration comes exclusively from environment variables (see README.md).
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/mailbox/internal/config"
	"github.com/wujunhui99/agents_im/service/mailbox/internal/http/mail"
	"github.com/wujunhui99/agents_im/service/mailbox/internal/httpapi"
	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
	"github.com/wujunhui99/agents_im/service/mailbox/internal/store"
	"github.com/wujunhui99/agents_im/service/social/organizationsclient"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/zrpc"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("mailbox: %v", err)
	}
}

func run() error {
	// Mail BFF handlers use go-zero httpx error mapping for apperror values.
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 10*time.Second)
	postgres, err := store.NewPostgresStore(startupCtx, cfg.DatabaseURL)
	cancelStartup()
	if err != nil {
		return err
	}
	defer postgres.Close()

	mailboxes := service.New(postgres, service.Options{
		Domain:         cfg.Domain,
		AllowedDomains: cfg.AllowedDomains,
		DefaultDomain:  cfg.DefaultDomain,
		FreeQuota:      cfg.FreeQuota,
	})
	api := httpapi.New(mailboxes, postgres.Ping, httpapi.Options{
		InternalToken: cfg.InternalToken,
		InboundSecret: cfg.InboundSecret,
		GrantToken:    cfg.GrantToken,
		MaxRawBytes:   cfg.MaxRawBytes,
	})

	identityClient, err := zrpc.NewClient(zrpc.RpcClientConf{
		Endpoints: []string{cfg.IdentityRPCEndpoint},
		Timeout:   5000,
		NonBlock:  true,
	})
	if err != nil {
		return fmt.Errorf("identity rpc client: %w", err)
	}
	defer func() {
		if err := identityClient.Conn().Close(); err != nil {
			log.Printf("mailbox: close identity rpc client: %v", err)
		}
	}()
	socialClient, err := zrpc.NewClient(zrpc.RpcClientConf{
		Endpoints: []string{cfg.SocialRPCEndpoint},
		Timeout:   5000,
		NonBlock:  true,
	})
	if err != nil {
		return fmt.Errorf("social rpc client: %w", err)
	}
	defer func() {
		if err := socialClient.Conn().Close(); err != nil {
			log.Printf("mailbox: close social rpc client: %v", err)
		}
	}()
	mailCtx := mail.NewServiceContext(
		mail.ConfigFromEnv(),
		userclient.NewUser(identityClient),
		agentownersv1.NewAgentOwnersClient(identityClient.Conn()),
		organizationsclient.NewOrganizations(socialClient),
	)
	mailHandler, err := mail.NewHandler(mailCtx)
	if err != nil {
		return err
	}

	server := &http.Server{
		Addr:              cfg.Addr,
		Handler:           newRootHandler(mailHandler, api.Handler()),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Printf("mailbox listening on %s (domain=%s default_domain=%s free_quota=%d)", cfg.Addr, cfg.Domain, cfg.DefaultDomain, cfg.FreeQuota)
		serverErr <- server.ListenAndServe()
	}()

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signalCh)

	select {
	case sig := <-signalCh:
		log.Printf("mailbox received %s, shutting down", sig)
	case err := <-serverErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// newRootHandler sends /c/mailbox to the mail BFF route table served by this
// service. Every other path keeps the existing mailbox internal API, health
// and readiness handlers.
func newRootHandler(mailHandler, internal http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/c/mailbox" || strings.HasPrefix(r.URL.Path, "/c/mailbox/") {
			mailHandler.ServeHTTP(w, r)
			return
		}
		internal.ServeHTTP(w, r)
	})
}
