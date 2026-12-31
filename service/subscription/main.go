// subscription is the independent monthly subscription service (default :8792).
//
// It sells the fixed starter/plus/pro/max plans through Creem, verifies Creem
// webhooks, stores subscription state and pushes agent/mailbox entitlements to
// the identity and mailbox services through their internal APIs. Configuration
// comes exclusively from environment variables (see README.md); missing
// required configuration fails startup visibly.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/wujunhui99/agents_im/service/subscription/internal/config"
	"github.com/wujunhui99/agents_im/service/subscription/internal/httpapi"
	"github.com/wujunhui99/agents_im/service/subscription/internal/provider"
	"github.com/wujunhui99/agents_im/service/subscription/internal/store"
	"github.com/wujunhui99/agents_im/service/subscription/internal/subscription"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("subscription: %v", err)
	}
}

func run() error {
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

	creem, err := provider.NewCreem(provider.CreemOptions{
		APIKey:        cfg.Creem.APIKey,
		WebhookSecret: cfg.Creem.WebhookSecret,
		ProductIDs:    cfg.Products,
		APIBaseURL:    cfg.Creem.APIBaseURL,
		Env:           cfg.Creem.Env,
	})
	if err != nil {
		return fmt.Errorf("creem provider: %w", err)
	}
	syncer, err := subscription.NewEntitlementClient(
		cfg.IdentityInternalURL,
		cfg.IdentityInternalToken,
		cfg.MailboxURL,
		cfg.MailboxGrantToken,
		nil,
	)
	if err != nil {
		return fmt.Errorf("entitlement client: %w", err)
	}
	service, err := subscription.New(subscription.Options{
		Store:      postgres,
		Provider:   creem,
		Sync:       syncer,
		Products:   cfg.Products,
		SuccessURL: cfg.SuccessURL,
	})
	if err != nil {
		return err
	}

	api := httpapi.New(service, postgres.Ping, httpapi.Options{InternalToken: cfg.InternalToken})
	server := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}

	reaperCtx, stopReaper := context.WithCancel(context.Background())
	defer stopReaper()
	go runReaper(reaperCtx, service, cfg.ReconcileInterval, log.Default())

	serverErr := make(chan error, 1)
	go func() {
		log.Printf("subscription listening on %s (creem_env=%s reconcile_interval=%s)",
			cfg.Addr, cfg.Creem.Env, cfg.ReconcileInterval)
		serverErr <- server.ListenAndServe()
	}()

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signalCh)

	select {
	case sig := <-signalCh:
		log.Printf("subscription received %s, shutting down", sig)
	case err := <-serverErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	}

	stopReaper()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

func runReaper(ctx context.Context, service *subscription.Service, interval time.Duration, logger *log.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reapCtx, cancel := context.WithTimeout(ctx, 2*interval)
			if err := service.ReapOnce(reapCtx); err != nil {
				logger.Printf("subscription: reconcile pass failed: %v", err)
			}
			cancel()
		}
	}
}
