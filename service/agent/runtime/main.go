// Command agent-runtime is the internal AI Agent runtime.
//
// It is a standalone service (not an rpc/api domain): a DB-polling inbox feeds
// an Eino ChatModelAgent, credit is reserved/settled/refunded through the credit
// service, and replies are written through message-rpc with message_origin=ai.
//
// Eino and the LLM wire protocol stay behind internal/engine + internal/llm.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/agent"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/config"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/credit"
	einoengine "github.com/wujunhui99/agents_im/service/agent/runtime/internal/engine/eino"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/httpapi"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm/mock"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm/openai"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/metrics"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/msgclient"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/socialclient"
	store "github.com/wujunhui99/agents_im/service/agent/runtime/internal/store"
)

func main() {
	configFile := flag.String("f", "", "unused; kept for deployment symmetry (configuration is environment-only)")
	flag.Parse()
	_ = configFile
	if err := run(); err != nil {
		log.Fatalf("agent-runtime: %v", err)
	}
}

func run() error {
	observability.InstallRedactingLogger()
	observability.StartPProfFromEnv("PPROF_ADDR")

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log.Printf("agent-runtime starting: agent=%s provider=%s model=%s credit_enabled=%v polling=%v",
		cfg.Agent.AccountID, cfg.LLM.Provider, cfg.LLM.Model, cfg.Credit.Enabled, cfg.Runtime.Enabled)
	if cfg.LLM.Provider == "mock" {
		log.Printf("agent-runtime: WARNING LLM_PROVIDER=mock — replies are deterministic placeholders, NOT real AI")
	}

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	startupCtx, cancel := context.WithTimeout(rootCtx, 20*time.Second)
	defer cancel()

	storeHandle, err := store.New(startupCtx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer storeHandle.Close()

	profile, err := storeHandle.Agent(startupCtx, cfg.Agent.AccountID)
	if err != nil {
		return err
	}
	if !strings.EqualFold(profile.Status, "active") {
		return errors.New("agent profile status is not active: " + profile.Status)
	}

	router, err := buildRouter(cfg)
	if err != nil {
		return err
	}
	engineInstance, err := einoengine.New(router)
	if err != nil {
		return err
	}

	serviceToken := strings.TrimSpace(cfg.Agent.ServiceToken)
	tokenManager := token.NewHMACTokenManager(cfg.Agent.JWTSecret, cfg.Agent.TokenTTL)
	if serviceToken == "" && cfg.Agent.JWTSecret != "" {
		minted, _, err := tokenManager.IssueServiceAgent(cfg.Agent.AccountID, profile.PublicID, profileDisplayEmail(cfg), cfg.Agent.TokenTTL)
		if err != nil {
			return err
		}
		serviceToken = minted
		log.Printf("agent-runtime: minted internal service token (typ=service_agent, ttl=%s)", cfg.Agent.TokenTTL)
	}
	if serviceToken == "" {
		log.Printf("agent-runtime: no service token configured; message-rpc calls rely on in-cluster trust")
	}

	msgClient, err := msgclient.New(startupCtx, msgclient.Config{Addr: cfg.Msg.RPCAddr, ServiceToken: serviceToken})
	if err != nil {
		return err
	}
	defer msgClient.Close()

	socialHandle, err := socialclient.New(cfg.Social.RPCAddr, serviceToken)
	if err != nil {
		return err
	}
	defer socialHandle.Close()
	var friendAccepter agent.FriendAccepter
	if cfg.Social.AutoAccept {
		friendAccepter = socialHandle
	}

	var creditClient agent.CreditClient
	if cfg.Credit.Enabled {
		client, err := credit.New(credit.Config{
			BaseURL:       cfg.Credit.BaseURL,
			InternalToken: cfg.Credit.InternalToken,
			AdminToken:    cfg.Credit.AdminToken,
			Currency:      cfg.Credit.Currency,
		})
		if err != nil {
			return err
		}
		creditClient = client
	}

	metricSet := metrics.New()
	processor, err := agent.NewProcessor(agent.ProcessorConfig{
		AgentID:           cfg.Agent.AccountID,
		ReserveAmount:     cfg.Credit.ReserveAmount,
		PricePer1KPrompt:  cfg.Credit.PricePer1KPrompt,
		PricePer1KComp:    cfg.Credit.PricePer1KCompletion,
		Pricing:           cfg.Credit.Pricing,
		MaxRecentMessages: cfg.Runtime.MaxRecentMessages,
		MaxContextChars:   cfg.Runtime.MaxContextChars,
		MaxReplyRunes:     cfg.Runtime.MaxReplyRunes,
		ReplyTimeout:      cfg.Runtime.ReplyTimeout,
		DefaultProvider:   cfg.LLM.Provider,
		StaleRunAfter:     cfg.Runtime.StaleRunAfter,
	}, storeHandle, creditClient, engineInstance, msgClient, metricSet)
	if err != nil {
		return err
	}

	poller := agent.NewPoller(storeHandle, processor, agent.PollerConfig{
		Interval:       cfg.Runtime.PollInterval,
		Batch:          cfg.Runtime.BatchSize,
		Enabled:        cfg.Runtime.Enabled,
		AutoAccept:     cfg.Social.AutoAccept,
		FriendAccepter: friendAccepter,
	})
	go poller.Run(rootCtx)

	friendRequests := &agent.FriendRequestService{
		AgentID:       cfg.Agent.AccountID,
		AgentPublicID: profile.PublicID,
		Resolver:      storeHandle,
		Sender:        socialHandle,
		Limiter:       agent.NewFriendRequestLimiter(cfg.Agent.FriendRequestsPerHour, time.Hour),
	}
	var serviceAuth *httpapi.ServiceAuthorizer
	if cfg.Agent.JWTSecret != "" {
		serviceAuth = &httpapi.ServiceAuthorizer{Manager: tokenManager, AccountID: cfg.Agent.AccountID, PublicID: profile.PublicID}
	}

	handler := httpapi.New(httpapi.Deps{
		Service:        cfg.Name,
		Store:          storeHandle,
		Msg:            msgClient,
		Metrics:        metricSet,
		FriendRequests: friendRequests,
		ServiceAuth:    serviceAuth,
		Info: httpapi.Info{
			Service:          cfg.Name,
			Environment:      strings.TrimSpace(os.Getenv("AGENTS_IM_ENV")),
			AgentAccountID:   cfg.Agent.AccountID,
			AgentPublicID:    profile.PublicID,
			AgentDisplayName: profile.DisplayName,
			AgentModel:       profile.ModelName,
			LLMProvider:      cfg.LLM.Provider,
			LLMModel:         cfg.LLM.Model,
			LLMBaseURL:       cfg.LLM.BaseURL,
			LLMProviders:     router.Providers(),
			CreditEnabled:    cfg.Credit.Enabled,
			PollingEnabled:   cfg.Runtime.Enabled,
			PollInterval:     cfg.Runtime.PollInterval.String(),
			ServiceTokenSet:  serviceToken != "",
		},
	})
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serverErr := make(chan error, 1)
	go func() {
		log.Printf("agent-runtime: http listening on %s", cfg.HTTPAddr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	select {
	case <-rootCtx.Done():
		log.Printf("agent-runtime: shutdown requested")
	case err := <-serverErr:
		if err != nil {
			return err
		}
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("agent-runtime: http shutdown: %v", err)
	}
	return nil
}

func buildRouter(cfg config.Config) (llm.Router, error) {
	providers := make(map[string]llm.Provider, 1)
	switch cfg.LLM.Provider {
	case "mock":
		mockCfg := mock.Config{}
		if cfg.LLM.MockFail {
			mockCfg.FailWith = errors.New("mock provider failure (MOCK_LLM_FAIL=true)")
		}
		providers["mock"] = mock.New(mockCfg)
	default:
		provider, err := openai.New(openai.Config{
			Name:         cfg.LLM.Provider,
			BaseURL:      cfg.LLM.BaseURL,
			APIKey:       cfg.LLM.APIKey,
			DefaultModel: cfg.LLM.Model,
		})
		if err != nil {
			return nil, err
		}
		providers[cfg.LLM.Provider] = provider
	}
	return llm.NewRouter(llm.Options{
		DefaultProvider: cfg.LLM.Provider,
		DefaultModel:    cfg.LLM.Model,
		Providers:       providers,
		Fallbacks:       cfg.LLM.Fallbacks,
		Timeout:         cfg.LLM.Timeout,
		MaxRetries:      cfg.LLM.MaxRetries,
		RetryBackoff:    cfg.LLM.RetryBackoff,
	})
}

// profileDisplayEmail returns the configured Agent email for the token subject
// metadata; it is never used as a login credential.
func profileDisplayEmail(cfg config.Config) string {
	return strings.TrimSpace(cfg.Agent.Email)
}
