// service/payment is the Go payment BFF. The browser and MoR webhooks use the
// HTTP edge; internal callers use the payment.v1 gRPC server. Payment -> credit
// grants go over CreditService.Grant gRPC. Persistence is PostgreSQL only.
package main

import (
	"context"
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
	"github.com/wujunhui99/agents_im/service/payment/internal/creditclient"
	"github.com/wujunhui99/agents_im/service/payment/internal/grpcserver"
	"github.com/wujunhui99/agents_im/service/payment/internal/httpapi"
	"github.com/wujunhui99/agents_im/service/payment/internal/legacyimport"
	"github.com/wujunhui99/agents_im/service/payment/internal/money"
	"github.com/wujunhui99/agents_im/service/payment/internal/payment"
	"github.com/wujunhui99/agents_im/service/payment/internal/provider"
	"github.com/wujunhui99/agents_im/service/payment/internal/store"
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
	if err := cfg.Validate(); err != nil {
		return err
	}
	rate, err := money.ParseRate(cfg.USDToCNY)
	if err != nil {
		return fmt.Errorf("invalid usd_to_cny: %w", err)
	}

	providers := map[provider.Name]provider.Provider{}
	if strings.TrimSpace(cfg.Creem.APIKey) != "" {
		p, err := provider.NewCreem(provider.CreemOptions{
			APIKey: cfg.Creem.APIKey, WebhookSecret: cfg.Creem.WebhookSecret,
			ProductID: cfg.Creem.ProductID, StarterProductID: cfg.Creem.StarterProductID,
			ProProductID: cfg.Creem.ProProductID, APIBaseURL: cfg.Creem.APIBaseURL,
		})
		if err != nil {
			logger.Warn("payment creem provider unavailable", "error", err)
		} else {
			providers[provider.NameCreem] = p
		}
	}
	if strings.TrimSpace(cfg.Waffo.MerchantID) != "" && strings.TrimSpace(cfg.Waffo.PrivateKey) != "" {
		p, err := provider.NewWaffo(provider.WaffoOptions{
			MerchantID: cfg.Waffo.MerchantID, PrivateKey: cfg.Waffo.PrivateKey,
			StoreID: cfg.Waffo.StoreID, ProductID: cfg.Waffo.ProductID,
			StarterProductID: cfg.Waffo.StarterProductID, ProProductID: cfg.Waffo.ProProductID,
			WebhookEnv: cfg.Waffo.WebhookEnv, WebhookPublicKey: cfg.Waffo.WebhookPublicKey,
			BaseURL: cfg.Waffo.BaseURL,
		})
		if err != nil {
			logger.Warn("payment waffo provider unavailable", "error", err)
		} else {
			providers[provider.NameWaffo] = p
		}
	}
	if strings.TrimSpace(cfg.Alipay.AppID) != "" || strings.TrimSpace(cfg.Alipay.AppPrivateKey) != "" || strings.TrimSpace(cfg.Alipay.AlipayPublicKey) != "" {
		p, err := provider.NewAlipay(provider.AlipayOptions{
			AppID: cfg.Alipay.AppID, SellerID: cfg.Alipay.SellerID, SellerEmail: cfg.Alipay.SellerEmail,
			AppPrivateKey: cfg.Alipay.AppPrivateKey, AlipayPublicKey: cfg.Alipay.AlipayPublicKey,
			GatewayURL: cfg.Alipay.GatewayURL, NotifyURL: cfg.Alipay.NotifyURL,
			ReturnURL: cfg.Alipay.ReturnURL, Subject: cfg.Alipay.Subject,
			PayPageBasePath: cfg.PublicBasePath,
		})
		if err != nil {
			logger.Warn("payment alipay provider unavailable", "error", err)
		} else {
			providers[provider.NameAlipay] = p
		}
	}

	router := provider.NewRouter(providers, cfg.ConfigDir, os.Getenv("PAYMENT_PROVIDER"), provider.NameWaffo)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 15*time.Second)
	repo, err := store.NewPostgres(startupCtx, cfg.DatabaseURL)
	cancelStartup()
	if err != nil {
		return err
	}
	defer repo.Close()

	// Optional one-time compatibility import of the old Node JSON ledger
	// (mounted read-only from the still-preserved UAT PVC). It never writes
	// JSON and is idempotent; leaving the env unset skips it entirely.
	if legacyDir := strings.TrimSpace(os.Getenv("PAYMENT_IMPORT_LEGACY_DIR")); legacyDir != "" {
		importCtx, cancelImport := context.WithTimeout(context.Background(), 30*time.Second)
		result, err := legacyimport.Run(importCtx, repo, legacyDir, cfg.PointsPerUSD, rate, logger)
		cancelImport()
		if err != nil {
			return fmt.Errorf("import legacy payment JSON: %w", err)
		}
		logger.Info("payment legacy import complete", "topups_inserted", result.TopupsInserted,
			"topups_skipped", result.TopupsSkipped, "events_seen", result.EventsInserted)
	}

	creditConn, err := grpc.NewClient(cfg.CreditGRPCTarget, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("dial credit grpc %s: %w", cfg.CreditGRPCTarget, err)
	}
	defer func() { _ = creditConn.Close() }()
	creditClient := creditclient.New(creditConn, cfg.CreditInternalToken)

	svc := payment.NewService(payment.Options{
		Repo: repo, Router: router, Credit: creditClient,
		PointsPerUSD: cfg.PointsPerUSD, MaxTopupUSD: cfg.MaxTopupUSD, USDToCNY: rate,
		CheckoutExpiresSeconds: cfg.CheckoutExpiresSeconds,
		SuccessURLUAT:          cfg.SuccessURLUAT, SuccessURLProd: cfg.SuccessURLProd,
		Logger: logger,
	})

	api := httpapi.New(svc, cfg.CORSOrigins, cfg.Waffo.WebhookEnv, logger)
	httpServer := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.HTTPPort),
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	authCtx, cancelAuth := context.WithCancel(context.Background())
	defer cancelAuth()
	go svc.RunAlipayReconciler(authCtx, cfg.AlipayQueryInterval)

	grpcServer := grpc.NewServer()
	paymentv1.RegisterPaymentServer(grpcServer, grpcserver.New(svc, cfg.Waffo.WebhookEnv))
	healthServer := health.NewServer()
	healthServer.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(grpcServer, healthServer)
	var grpcListener net.Listener
	if cfg.GRPCPort > 0 {
		grpcListener, err = net.Listen("tcp", fmt.Sprintf(":%d", cfg.GRPCPort))
		if err != nil {
			return fmt.Errorf("listen grpc: %w", err)
		}
		go func() {
			if err := grpcServer.Serve(grpcListener); err != nil {
				logger.Error("payment grpc server stopped", "error", err)
			}
		}()
	}

	httpErr := make(chan error, 1)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			httpErr <- err
		}
	}()

	inspection := router.Inspect()
	logger.Info("payment-go listening",
		"http_port", cfg.HTTPPort, "grpc_port", cfg.GRPCPort,
		"provider", inspection.Provider, "strategy", inspection.Strategy,
		"config_source", inspection.Source, "env", cfg.Waffo.WebhookEnv,
		"usd_to_cny", cfg.USDToCNY, "points_per_usd", cfg.PointsPerUSD)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	select {
	case sig := <-sigCh:
		logger.Info("payment-go shutting down", "signal", sig.String())
	case err := <-httpErr:
		return fmt.Errorf("http server: %w", err)
	}
	cancelAuth()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	_ = httpServer.Shutdown(shutdownCtx)
	grpcServer.GracefulStop()
	return nil
}
