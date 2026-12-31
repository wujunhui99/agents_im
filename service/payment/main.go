// service/payment is the single merged payment process for Agents IM.
//
// One HTTP listener (default :8788) serves three isolated modules:
//
//   - internal/mailpay      paid extra mailbox seats (schema mailpay)
//   - internal/subscription Agent/Mailbox entitlement subscriptions (schema subscription)
//   - internal/topup        one-time credit top-ups (payment_topups/payment_events)
//
// An optional payment.v1 gRPC listener (default :9095) exposes the credit
// top-up checkout/read API. Payment -> credit grants go over
// CreditService.Grant gRPC. Persistence is PostgreSQL only.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/wujunhui99/agents_im/service/payment/internal/config"
	subscriptionbff "github.com/wujunhui99/agents_im/service/payment/internal/http/subscriptionbff"
	mailpayconfig "github.com/wujunhui99/agents_im/service/payment/internal/mailpay/config"
	mailpayhttp "github.com/wujunhui99/agents_im/service/payment/internal/mailpay/httpapi"
	mailpaypayment "github.com/wujunhui99/agents_im/service/payment/internal/mailpay/payment"
	mailpayprovider "github.com/wujunhui99/agents_im/service/payment/internal/mailpay/provider"
	mailpaystore "github.com/wujunhui99/agents_im/service/payment/internal/mailpay/store"
	"github.com/wujunhui99/agents_im/service/payment/internal/server"
	subscriptionhttp "github.com/wujunhui99/agents_im/service/payment/internal/subscription/httpapi"
	subprovider "github.com/wujunhui99/agents_im/service/payment/internal/subscription/provider"
	subscriptionstore "github.com/wujunhui99/agents_im/service/payment/internal/subscription/store"
	subscriptionservice "github.com/wujunhui99/agents_im/service/payment/internal/subscription/subscription"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/creditclient"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/grpcserver"
	topuphttp "github.com/wujunhui99/agents_im/service/payment/internal/topup/httpapi"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/legacyimport"
	topupmoney "github.com/wujunhui99/agents_im/service/payment/internal/topup/money"
	topuppayment "github.com/wujunhui99/agents_im/service/payment/internal/topup/payment"
	topupprovider "github.com/wujunhui99/agents_im/service/payment/internal/topup/provider"
	topupstore "github.com/wujunhui99/agents_im/service/payment/internal/topup/store"
	paymentv1 "github.com/wujunhui99/agents_im/service/payment/pb/paymentv1"
)

func main() {
	configFile := flag.String("f", "", "optional config file (reserved; env/ConfigMap configuration is used)")
	flag.Parse()
	_ = configFile
	if err := run(); err != nil {
		log.Fatalf("payment: %v", err)
	}
}

func run() error {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 15*time.Second)

	mailpayStore, err := mailpaystore.NewPostgresStore(startupCtx, cfg.DatabaseURL)
	if err != nil {
		cancelStartup()
		return err
	}
	defer mailpayStore.Close()

	subscriptionStore, err := subscriptionstore.NewPostgresStore(startupCtx, cfg.DatabaseURL)
	if err != nil {
		cancelStartup()
		return err
	}
	defer subscriptionStore.Close()

	topupStore, err := topupstore.NewPostgres(startupCtx, cfg.DatabaseURL)
	if err != nil {
		cancelStartup()
		return err
	}
	defer topupStore.Close()
	cancelStartup()

	// ---- mailpay module ----
	mailpayProviders := make(map[mailpayprovider.Name]mailpayprovider.Provider, 2)
	if mailpayWaffoConfigured(cfg.Mailpay.Waffo) {
		p, err := mailpayprovider.NewWaffo(mailpayprovider.WaffoOptions{
			MerchantID:       cfg.Mailpay.Waffo.MerchantID,
			PrivateKey:       cfg.Mailpay.Waffo.PrivateKey,
			StoreID:          cfg.Mailpay.Waffo.StoreID,
			ProductID:        cfg.Mailpay.Waffo.ProductID,
			WebhookEnv:       cfg.Mailpay.Waffo.WebhookEnv,
			WebhookPublicKey: cfg.Mailpay.Waffo.WebhookPublicKey,
			APIBaseURL:       cfg.Mailpay.Waffo.APIBaseURL,
		})
		if err != nil {
			logger.Warn("mailpay Waffo provider unavailable", "error", err)
		} else {
			mailpayProviders[mailpayprovider.NameWaffo] = p
			logger.Info("mailpay Waffo provider enabled", "webhook_env", cfg.Mailpay.Waffo.WebhookEnv)
		}
	}
	if mailpayCreemConfigured(cfg.Mailpay.Creem) {
		p, err := mailpayprovider.NewCreem(mailpayprovider.CreemOptions{
			APIKey:        cfg.Mailpay.Creem.APIKey,
			WebhookSecret: cfg.Mailpay.Creem.WebhookSecret,
			ProductID:     cfg.Mailpay.Creem.ProductID,
			APIBaseURL:    cfg.Mailpay.Creem.APIBaseURL,
			Env:           cfg.Mailpay.Creem.Env,
		})
		if err != nil {
			logger.Warn("mailpay Creem provider unavailable", "error", err)
		} else {
			mailpayProviders[mailpayprovider.NameCreem] = p
			logger.Info("mailpay Creem provider enabled")
		}
	}
	if len(mailpayProviders) == 0 {
		return errors.New("mailpay: no usable payment provider; check MAILPAY_WAFFO_* / MAILPAY_CREEM_* configuration")
	}
	mailboxClient, err := mailpaypayment.NewMailboxClient(cfg.Mailpay.MailboxURL, cfg.Mailpay.MailboxGrantToken, nil)
	if err != nil {
		return fmt.Errorf("mailpay mailbox grant client: %w", err)
	}
	mailpaySvc, err := mailpaypayment.New(mailpaypayment.Options{
		Store:          mailpayStore,
		Grants:         mailboxClient,
		Providers:      mailpayProviders,
		UnitPriceCents: cfg.Mailpay.UnitPriceCents,
		MinQuantity:    cfg.Mailpay.MinQuantity,
		MaxQuantity:    cfg.Mailpay.MaxQuantity,
		TermMonths:     cfg.Mailpay.TermMonths,
		Currency:       cfg.Mailpay.Currency,
		SuccessURL:     cfg.Mailpay.RenderSuccessURL,
	})
	if err != nil {
		return fmt.Errorf("mailpay service: %w", err)
	}
	mailpayAPI := mailpayhttp.New(mailpaySvc, mailpayStore.Ping, mailpayhttp.Options{
		InternalToken: cfg.Mailpay.InternalToken,
		Logger:        log.Default(),
	})

	// ---- entitlement subscription module ----
	creemProvider, err := subprovider.NewCreem(subprovider.CreemOptions{
		APIKey:        cfg.Subscription.Creem.APIKey,
		WebhookSecret: cfg.Subscription.Creem.WebhookSecret,
		ProductIDs:    cfg.Subscription.Products,
		APIBaseURL:    cfg.Subscription.Creem.APIBaseURL,
		Env:           cfg.Subscription.Creem.Env,
	})
	if err != nil {
		return fmt.Errorf("subscription creem provider: %w", err)
	}
	syncer, err := subscriptionservice.NewEntitlementClient(
		cfg.Subscription.IdentityInternalURL,
		cfg.Subscription.IdentityInternalToken,
		cfg.Subscription.MailboxURL,
		cfg.Subscription.MailboxGrantToken,
		nil,
	)
	if err != nil {
		return fmt.Errorf("subscription entitlement client: %w", err)
	}
	subscriptionSvc, err := subscriptionservice.New(subscriptionservice.Options{
		Store:      subscriptionStore,
		Provider:   creemProvider,
		Sync:       syncer,
		Products:   cfg.Subscription.Products,
		SuccessURL: cfg.Subscription.SuccessURL,
	})
	if err != nil {
		return fmt.Errorf("subscription service: %w", err)
	}
	subscriptionAPI := subscriptionhttp.New(subscriptionSvc, subscriptionStore.Ping, subscriptionhttp.Options{
		InternalToken: cfg.Subscription.InternalToken,
	})

	// ---- subscription BFF (moved from api-gateway) ----
	// The BFF talks to the subscription module's internal HTTP API. That API is
	// served by this same process, so when SUBSCRIPTION_URL is unset it calls
	// the local listener on 127.0.0.1:<PAYMENT_HTTP_PORT> (default 8788). Calls
	// happen per request, after ListenAndServe has started, so there is no
	// startup ordering deadlock.
	bffConfig := subscriptionbff.ConfigForHTTPPort(cfg.HTTPPort)
	identityClients, err := subscriptionbff.NewIdentityClients(bffConfig.IdentityRPCEndpoint)
	if err != nil {
		return fmt.Errorf("subscription bff identity rpc: %w", err)
	}
	defer func() {
		if err := identityClients.Close(); err != nil {
			logger.Warn("subscription bff identity rpc close failed", "error", err)
		}
	}()
	subscriptionBFF := subscriptionbff.NewServiceContext(bffConfig, identityClients.Users, identityClients.AgentOwners)

	// ---- credit top-up module ----
	rate, err := topupmoney.ParseRate(cfg.Topup.USDToCNY)
	if err != nil {
		return fmt.Errorf("topup invalid usd_to_cny: %w", err)
	}
	topupProviders := make(map[topupprovider.Name]topupprovider.Provider, 3)
	if strings.TrimSpace(cfg.Topup.Creem.APIKey) != "" {
		p, err := topupprovider.NewCreem(topupprovider.CreemOptions{
			APIKey:        cfg.Topup.Creem.APIKey,
			WebhookSecret: cfg.Topup.Creem.WebhookSecret,
			ProductID:     cfg.Topup.Creem.ProductID,
			APIBaseURL:    cfg.Topup.Creem.APIBaseURL,
		})
		if err != nil {
			logger.Warn("topup Creem provider unavailable", "error", err)
		} else {
			topupProviders[topupprovider.NameCreem] = p
		}
	}
	if strings.TrimSpace(cfg.Topup.Waffo.MerchantID) != "" || strings.TrimSpace(cfg.Topup.Waffo.PrivateKey) != "" {
		p, err := topupprovider.NewWaffo(topupprovider.WaffoOptions{
			MerchantID:       cfg.Topup.Waffo.MerchantID,
			PrivateKey:       cfg.Topup.Waffo.PrivateKey,
			StoreID:          cfg.Topup.Waffo.StoreID,
			ProductID:        cfg.Topup.Waffo.ProductID,
			WebhookEnv:       cfg.Topup.Waffo.WebhookEnv,
			WebhookPublicKey: cfg.Topup.Waffo.WebhookPublicKey,
			BaseURL:          cfg.Topup.Waffo.BaseURL,
		})
		if err != nil {
			logger.Warn("topup Waffo provider unavailable", "error", err)
		} else {
			topupProviders[topupprovider.NameWaffo] = p
		}
	}
	if strings.TrimSpace(cfg.Topup.Alipay.AppID) != "" || strings.TrimSpace(cfg.Topup.Alipay.AppPrivateKey) != "" || strings.TrimSpace(cfg.Topup.Alipay.AlipayPublicKey) != "" {
		p, err := topupprovider.NewAlipay(topupprovider.AlipayOptions{
			AppID:           cfg.Topup.Alipay.AppID,
			SellerID:        cfg.Topup.Alipay.SellerID,
			SellerEmail:     cfg.Topup.Alipay.SellerEmail,
			AppPrivateKey:   cfg.Topup.Alipay.AppPrivateKey,
			AlipayPublicKey: cfg.Topup.Alipay.AlipayPublicKey,
			GatewayURL:      cfg.Topup.Alipay.GatewayURL,
			NotifyURL:       cfg.Topup.Alipay.NotifyURL,
			ReturnURL:       cfg.Topup.Alipay.ReturnURL,
			Subject:         cfg.Topup.Alipay.Subject,
			PayPageBasePath: cfg.Topup.PublicBasePath,
		})
		if err != nil {
			logger.Warn("topup Alipay provider unavailable", "error", err)
		} else {
			topupProviders[topupprovider.NameAlipay] = p
		}
	}
	if len(topupProviders) == 0 {
		return errors.New("topup: no usable payment provider; check CREEM_API_KEY, WAFFO_* or ALIPAY_* configuration")
	}
	topupRouter := topupprovider.NewRouter(topupProviders, cfg.Topup.ConfigDir, os.Getenv("PAYMENT_PROVIDER"), topupprovider.NameWaffo)

	if legacyDir := strings.TrimSpace(os.Getenv("PAYMENT_IMPORT_LEGACY_DIR")); legacyDir != "" {
		importCtx, cancelImport := context.WithTimeout(context.Background(), 30*time.Second)
		result, err := legacyimport.Run(importCtx, topupStore, legacyDir, cfg.Topup.PointsPerUSD, rate, logger)
		cancelImport()
		if err != nil {
			return fmt.Errorf("topup legacy JSON import: %w", err)
		}
		logger.Info("topup legacy import complete", "topups_inserted", result.TopupsInserted,
			"topups_skipped", result.TopupsSkipped, "events_seen", result.EventsInserted)
	}

	creditConn, err := grpc.NewClient(cfg.Topup.CreditGRPCTarget, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("dial credit grpc %s: %w", cfg.Topup.CreditGRPCTarget, err)
	}
	defer func() { _ = creditConn.Close() }()
	creditClient := creditclient.New(creditConn, cfg.Topup.CreditInternalToken)

	topupSvc := topuppayment.NewService(topuppayment.Options{
		Repo: topupStore, Router: topupRouter, Credit: creditClient,
		PointsPerUSD: cfg.Topup.PointsPerUSD, MaxTopupUSD: cfg.Topup.MaxTopupUSD, USDToCNY: rate,
		CheckoutExpiresSeconds: cfg.Topup.CheckoutExpiresSeconds,
		SuccessURLUAT:          cfg.Topup.SuccessURLUAT, SuccessURLProd: cfg.Topup.SuccessURLProd,
		Logger: logger,
	})
	topupAPI := topuphttp.New(topupSvc, cfg.Topup.CORSOrigins, cfg.Topup.Waffo.WebhookEnv, logger)
	topupAPI.SetPing(topupStore.Ping)

	// ---- composed HTTP server ----
	httpHandler := server.New(server.Modules{
		Mailpay:         mailpayAPI,
		Subscription:    subscriptionAPI,
		Topup:           topupAPI,
		SubscriptionBFF: subscriptionBFF,
		TopupHealth:     func() any { return topupSvc.Health(cfg.Topup.Waffo.WebhookEnv) },
		Logger:          logger,
	}, server.Options{CORSOrigins: cfg.Topup.CORSOrigins, Logger: logger}).Handler()
	httpServer := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.HTTPPort),
		Handler:           httpHandler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}

	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()

	reaperDone := make(chan struct{})
	go func() {
		defer close(reaperDone)
		runReaper(baseCtx, subscriptionSvc, cfg.Subscription.ReconcileInterval, log.Default())
	}()
	go topupSvc.RunAlipayReconciler(baseCtx, cfg.Topup.AlipayQueryInterval)

	// ---- optional payment.v1 gRPC server ----
	var grpcServer *grpc.Server
	grpcErr := make(chan error, 1)
	if cfg.GRPCPort > 0 {
		grpcListener, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.GRPCPort))
		if err != nil {
			return fmt.Errorf("listen payment grpc: %w", err)
		}
		grpcServer = grpc.NewServer()
		paymentv1.RegisterPaymentServer(grpcServer, grpcserver.New(topupSvc, cfg.Topup.Waffo.WebhookEnv))
		healthServer := health.NewServer()
		healthServer.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
		healthpb.RegisterHealthServer(grpcServer, healthServer)
		go func() {
			if err := grpcServer.Serve(grpcListener); err != nil {
				grpcErr <- err
			}
		}()
	}

	httpErr := make(chan error, 1)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			httpErr <- err
		}
	}()

	inspection := topupRouter.Inspect()
	logger.Info("payment listening",
		"http_port", cfg.HTTPPort, "grpc_port", cfg.GRPCPort,
		"topup_provider", inspection.Provider, "topup_strategy", inspection.Strategy,
		"mailpay_providers", len(mailpayProviders), "mailbox_url", cfg.Mailpay.MailboxURL,
		"subscription_reconcile_interval", cfg.Subscription.ReconcileInterval.String())

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	var runErr error
	select {
	case sig := <-sigCh:
		logger.Info("payment shutting down", "signal", sig.String())
	case err := <-httpErr:
		runErr = fmt.Errorf("http server: %w", err)
	case err := <-grpcErr:
		runErr = fmt.Errorf("grpc server: %w", err)
	}

	cancelBase()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		_ = httpServer.Close()
		if runErr == nil {
			runErr = fmt.Errorf("http shutdown: %w", err)
		}
	}
	if grpcServer != nil {
		stopped := make(chan struct{})
		go func() {
			grpcServer.GracefulStop()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-shutdownCtx.Done():
			grpcServer.Stop()
		}
	}
	select {
	case <-reaperDone:
	case <-shutdownCtx.Done():
		if runErr == nil {
			runErr = errors.New("subscription reaper did not stop before shutdown deadline")
		}
	}
	return runErr
}

func mailpayWaffoConfigured(c mailpayconfig.WaffoConfig) bool {
	return strings.TrimSpace(c.MerchantID) != "" || strings.TrimSpace(c.PrivateKey) != "" ||
		strings.TrimSpace(c.StoreID) != "" || strings.TrimSpace(c.ProductID) != "" ||
		strings.TrimSpace(c.WebhookEnv) != ""
}

func mailpayCreemConfigured(c mailpayconfig.CreemConfig) bool {
	return strings.TrimSpace(c.APIKey) != "" || strings.TrimSpace(c.WebhookSecret) != "" || strings.TrimSpace(c.ProductID) != ""
}

func runReaper(ctx context.Context, service *subscriptionservice.Service, interval time.Duration, logger *log.Logger) {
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
