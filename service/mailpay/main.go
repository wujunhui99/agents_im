// mailpay is the independent paid mailbox-seat service (default :8790).
//
// It sells extra Agent mailboxes in annual one-time orders, creates hosted
// checkouts through Waffo or Creem, verifies provider webhooks and grants the
// purchased mailboxes through the mailbox service's internal API. It never
// manages free mailboxes, human authentication, refunds or subscriptions.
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
	"sort"
	"syscall"
	"time"

	"github.com/wujunhui99/agents_im/service/mailpay/internal/config"
	"github.com/wujunhui99/agents_im/service/mailpay/internal/httpapi"
	"github.com/wujunhui99/agents_im/service/mailpay/internal/payment"
	"github.com/wujunhui99/agents_im/service/mailpay/internal/provider"
	"github.com/wujunhui99/agents_im/service/mailpay/internal/store"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("mailpay: %v", err)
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

	providers := make(map[provider.Name]provider.Provider, 2)
	if waffo, err := provider.NewWaffo(provider.WaffoOptions{
		MerchantID:       cfg.Waffo.MerchantID,
		PrivateKey:       cfg.Waffo.PrivateKey,
		StoreID:          cfg.Waffo.StoreID,
		ProductID:        cfg.Waffo.ProductID,
		WebhookEnv:       cfg.Waffo.WebhookEnv,
		WebhookPublicKey: cfg.Waffo.WebhookPublicKey,
		APIBaseURL:       cfg.Waffo.APIBaseURL,
	}); err != nil {
		log.Printf("mailpay: Waffo provider unavailable: %v", err)
	} else {
		providers[provider.NameWaffo] = waffo
		log.Printf("mailpay: Waffo provider enabled (webhook_env=%s)", cfg.Waffo.WebhookEnv)
	}
	if creem, err := provider.NewCreem(provider.CreemOptions{
		APIKey:        cfg.Creem.APIKey,
		WebhookSecret: cfg.Creem.WebhookSecret,
		ProductID:     cfg.Creem.ProductID,
		APIBaseURL:    cfg.Creem.APIBaseURL,
		Env:           cfg.Creem.Env,
	}); err != nil {
		log.Printf("mailpay: Creem provider unavailable: %v", err)
	} else {
		providers[provider.NameCreem] = creem
		log.Printf("mailpay: Creem provider enabled (env=%s)", creem.Environment())
	}
	if len(providers) == 0 {
		return errors.New("no payment provider is fully configured; configure Waffo or Creem (see service/mailpay/README.md)")
	}

	mailbox, err := payment.NewMailboxClient(cfg.MailboxURL, cfg.MailboxGrantToken, nil)
	if err != nil {
		return fmt.Errorf("mailbox grant client: %w", err)
	}
	orders, err := payment.New(payment.Options{
		Store:          postgres,
		Grants:         mailbox,
		Providers:      providers,
		UnitPriceCents: cfg.UnitPriceCents,
		MinQuantity:    cfg.MinQuantity,
		MaxQuantity:    cfg.MaxQuantity,
		TermMonths:     cfg.TermMonths,
		Currency:       cfg.Currency,
		SuccessURL:     cfg.RenderSuccessURL,
	})
	if err != nil {
		return err
	}

	api := httpapi.New(orders, postgres.Ping, httpapi.Options{InternalToken: cfg.InternalToken})

	server := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}

	serverErr := make(chan error, 1)
	go func() {
		names := make([]string, 0, len(providers))
		for name := range providers {
			names = append(names, string(name))
		}
		sort.Strings(names)
		log.Printf("mailpay listening on %s (providers=%v unit_price_cents=%d min_quantity=%d max_quantity=%d term_months=%d currency=%s)",
			cfg.Addr, names, cfg.UnitPriceCents, cfg.MinQuantity, cfg.MaxQuantity, cfg.TermMonths, cfg.Currency)
		serverErr <- server.ListenAndServe()
	}()

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signalCh)

	select {
	case sig := <-signalCh:
		log.Printf("mailpay received %s, shutting down", sig)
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
