// Package config loads the agent-runtime configuration from environment
// variables. The runtime is deliberately env-only: its Kubernetes Deployment
// reads the shared ConfigMap/Secret via envFrom, so there is no YAML file to
// drift from the manifests.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/billing"
)

const (
	DefaultHTTPAddr      = "0.0.0.0:8095"
	DefaultMsgRPCAddr    = "msg-rpc.agents-im.svc.cluster.local:9098"
	DefaultSocialRPCAddr = "social-rpc.agents-im.svc.cluster.local:9092"
	DefaultCreditBaseURL = "http://credit.agents-im.svc.cluster.local:8092"
	DefaultPollInterval  = 2 * time.Second
	DefaultBatchSize     = 8
	DefaultMaxMessages   = 24
	DefaultMaxChars      = 12000
	DefaultReplyTimeout  = 45 * time.Second
	DefaultMaxReplyRunes = 4000
	DefaultReserve       = "5.0000"
	DefaultPromptPrice   = "0.5000"
	DefaultComplPrice    = "1.5000"
)

// Config is the resolved runtime configuration.
type Config struct {
	Name     string
	HTTPAddr string

	DatabaseURL string

	Agent  AgentConfig
	LLM    LLMConfig
	Msg    MsgConfig
	Social SocialConfig
	Credit CreditConfig

	Runtime RuntimeConfig
}

// AgentConfig identifies the single internal Agent this process serves.
//
// P0 runs one runtime per internal Agent (the Deployment sets
// AGENT_RUNTIME_AGENT_ACCOUNT_ID). Multi-agent fan-out is a P1 concern.
type AgentConfig struct {
	AccountID string
	PublicID  string
	Email     string
	// JWTSecret mints an internal service token at startup when ServiceToken
	// is empty. It is the same shared HS256 secret used by identity-rpc.
	JWTSecret string
	// ServiceToken is an optional pre-minted typ=service_agent token.
	ServiceToken string
	TokenTTL     time.Duration
	// FriendRequestsPerHour caps Agent-initiated friend requests (in-process;
	// social-rpc keeps the authoritative DB-backed per-sender limit).
	FriendRequestsPerHour int
}

// LLMConfig selects the LLM adapter route.
//
// The adapter is provider-agnostic (OpenAI-compatible today, LiteLLM/Bifrost
// later). Provider "mock" is allowed only when explicitly configured (tests /
// a UAT chain-validation deployment without a real key); it never silently
// replaces a misconfigured real provider.
type LLMConfig struct {
	// Provider is the default route provider id ("deepseek", "openai", ...).
	Provider string
	// BaseURL/APIKey/Model configure the default provider. DeepSeek defaults
	// match the first production route (https://api.deepseek.com + deepseek-chat).
	BaseURL string
	APIKey  string
	Model   string
	// Fallbacks are provider ids tried in order when the routed provider fails
	// with a retryable error. Empty keeps the single-provider behaviour.
	Fallbacks []string
	Timeout   time.Duration
	// MaxRetries counts retries per provider (0 = no retry beyond the first try).
	MaxRetries int
	// RetryBackoff is the base delay; retries use exponential backoff.
	RetryBackoff time.Duration
	// MockFail makes the explicit mock provider fail every call. It exists so a
	// UAT drill can exercise the reserve→refund path without a real provider.
	MockFail bool
}

// MsgConfig points at the message-rpc gRPC endpoint used for history and replies.
type MsgConfig struct {
	RPCAddr string
}

// SocialConfig points at friends-rpc for Agent friend-request auto-accept.
type SocialConfig struct {
	RPCAddr string
	// AutoAccept accepts user-initiated friend requests (internal Agents have
	// no UI). Agent-initiated requests are not implemented.
	AutoAccept bool
}

// CreditConfig configures pre-deduction, settlement and refund against the
// credit service. Enabled=false is only for unit tests / local runs.
type CreditConfig struct {
	Enabled bool
	BaseURL string
	// InternalToken is sent as X-Internal-Token for /credit/spend.
	InternalToken string
	// AdminToken is sent as X-Admin-Token for the refund grant endpoint
	// (/admin/credit/grant). P0 records refunds as admin grants because the
	// credit API does not yet expose a refund source type; see the design doc.
	AdminToken string
	Currency   string
	// ReserveAmount is the amount pre-deducted before each model call.
	ReserveAmount string
	// PricePer1KPrompt / PricePer1KCompletion are the fallback price for
	// non-DeepSeek models, 4 decimals.
	PricePer1KPrompt     string
	PricePer1KCompletion string
	// Pricing is the DeepSeek rate card, overridable from the ConfigMap.
	Pricing billing.PriceTable
}

// RuntimeConfig tunes inbox polling and bounded context.
type RuntimeConfig struct {
	Enabled           bool
	PollInterval      time.Duration
	BatchSize         int
	MaxRecentMessages int
	MaxContextChars   int
	ReplyTimeout      time.Duration
	MaxReplyRunes     int
	// StaleRunAfter recovers runs left pending/running by a crash.
	StaleRunAfter time.Duration
}

// Load reads and resolves configuration from the process environment.
func Load() (Config, error) {
	cfg := Config{
		Name:        "agent-runtime",
		HTTPAddr:    envString("AGENT_RUNTIME_HTTP_ADDR", DefaultHTTPAddr),
		DatabaseURL: strings.TrimSpace(os.Getenv("DATABASE_URL")),
		Agent: AgentConfig{
			AccountID:             strings.TrimSpace(os.Getenv("AGENT_RUNTIME_AGENT_ACCOUNT_ID")),
			PublicID:              strings.TrimSpace(os.Getenv("AGENT_RUNTIME_AGENT_PUBLIC_ID")),
			Email:                 strings.TrimSpace(os.Getenv("AGENT_RUNTIME_AGENT_EMAIL")),
			JWTSecret:             firstNonEmpty(strings.TrimSpace(os.Getenv("AGENT_RUNTIME_JWT_SECRET")), strings.TrimSpace(os.Getenv("JWT_ACCESS_SECRET"))),
			ServiceToken:          strings.TrimSpace(os.Getenv("AGENT_RUNTIME_SERVICE_TOKEN")),
			TokenTTL:              envDuration("AGENT_RUNTIME_TOKEN_TTL", 24*time.Hour),
			FriendRequestsPerHour: envInt("AGENT_RUNTIME_AGENT_FRIEND_REQUESTS_PER_HOUR", 5),
		},
		LLM: LLMConfig{
			Provider:     strings.ToLower(envString("LLM_PROVIDER", "deepseek")),
			BaseURL:      strings.TrimSpace(os.Getenv("LLM_BASE_URL")),
			APIKey:       strings.TrimSpace(os.Getenv("LLM_API_KEY")),
			Model:        strings.TrimSpace(os.Getenv("LLM_MODEL")),
			Fallbacks:    envList("LLM_FALLBACK_PROVIDERS"),
			Timeout:      envDuration("LLM_TIMEOUT", 45*time.Second),
			MaxRetries:   envNonNegativeInt("LLM_MAX_RETRIES", 2),
			RetryBackoff: envDuration("LLM_RETRY_BACKOFF", 300*time.Millisecond),
			MockFail:     envBool("MOCK_LLM_FAIL", false),
		},
		Msg: MsgConfig{
			RPCAddr: envString("AGENT_RUNTIME_MSG_RPC_ADDR", DefaultMsgRPCAddr),
		},
		Social: SocialConfig{
			RPCAddr:    envString("AGENT_RUNTIME_SOCIAL_RPC_ADDR", DefaultSocialRPCAddr),
			AutoAccept: envBool("AGENT_RUNTIME_AUTO_ACCEPT_FRIENDS", true),
		},
		Credit: CreditConfig{
			Enabled:              envBool("AGENT_RUNTIME_CREDIT_ENABLED", true),
			BaseURL:              envString("AGENT_RUNTIME_CREDIT_URL", DefaultCreditBaseURL),
			InternalToken:        strings.TrimSpace(os.Getenv("CREDIT_INTERNAL_TOKEN")),
			AdminToken:           strings.TrimSpace(os.Getenv("CREDIT_ADMIN_TOKEN")),
			Currency:             strings.ToUpper(envString("AGENT_RUNTIME_CREDIT_CURRENCY", "USD")),
			ReserveAmount:        envString("AGENT_RUNTIME_RESERVE_CREDITS", DefaultReserve),
			PricePer1KPrompt:     envString("AGENT_RUNTIME_PRICE_PER_1K_PROMPT", DefaultPromptPrice),
			PricePer1KCompletion: envString("AGENT_RUNTIME_PRICE_PER_1K_COMPLETION", DefaultComplPrice),
			Pricing:              billing.PriceTableFromEnv(os.Getenv),
		},
		Runtime: RuntimeConfig{
			Enabled:           envBool("AGENT_RUNTIME_ENABLED", true),
			PollInterval:      envDuration("AGENT_RUNTIME_POLL_INTERVAL", DefaultPollInterval),
			BatchSize:         envInt("AGENT_RUNTIME_BATCH_SIZE", DefaultBatchSize),
			MaxRecentMessages: envInt("AGENT_RUNTIME_MAX_RECENT_MESSAGES", DefaultMaxMessages),
			MaxContextChars:   envInt("AGENT_RUNTIME_MAX_CONTEXT_CHARS", DefaultMaxChars),
			ReplyTimeout:      envDuration("AGENT_RUNTIME_REPLY_TIMEOUT", DefaultReplyTimeout),
			MaxReplyRunes:     envInt("AGENT_RUNTIME_MAX_REPLY_RUNES", DefaultMaxReplyRunes),
			StaleRunAfter:     envDuration("AGENT_RUNTIME_STALE_RUN_AFTER", 5*time.Minute),
		},
	}
	return cfg.Resolve()
}

// Resolve validates the configuration and applies sane defaults.
func (c Config) Resolve() (Config, error) {
	if c.DatabaseURL == "" {
		return c, errors.New("agent-runtime: DATABASE_URL is required")
	}
	if strings.TrimSpace(c.Agent.AccountID) == "" {
		return c, errors.New("agent-runtime: AGENT_RUNTIME_AGENT_ACCOUNT_ID is required")
	}
	if c.Runtime.PollInterval <= 0 {
		c.Runtime.PollInterval = DefaultPollInterval
	}
	if c.Runtime.BatchSize <= 0 {
		c.Runtime.BatchSize = DefaultBatchSize
	}
	if c.Runtime.MaxRecentMessages <= 0 {
		c.Runtime.MaxRecentMessages = DefaultMaxMessages
	}
	if c.Runtime.MaxContextChars <= 0 {
		c.Runtime.MaxContextChars = DefaultMaxChars
	}
	if c.Runtime.ReplyTimeout <= 0 {
		c.Runtime.ReplyTimeout = DefaultReplyTimeout
	}
	if c.Runtime.MaxReplyRunes <= 0 {
		c.Runtime.MaxReplyRunes = DefaultMaxReplyRunes
	}
	if c.Runtime.StaleRunAfter <= 0 {
		c.Runtime.StaleRunAfter = 5 * time.Minute
	}

	switch c.LLM.Provider {
	case "mock":
		if c.LLM.Model == "" {
			c.LLM.Model = "mock-chat"
		}
	case "openai", "deepseek", "openai-compatible":
		if c.LLM.BaseURL == "" {
			c.LLM.BaseURL = "https://api.deepseek.com"
		}
		if c.LLM.APIKey == "" {
			return c, fmt.Errorf("agent-runtime: LLM_API_KEY is required for provider %q (select LLM_PROVIDER=mock only for a UAT chain check)", c.LLM.Provider)
		}
		if c.LLM.Model == "" {
			c.LLM.Model = "deepseek-chat"
		}
	default:
		return c, fmt.Errorf("agent-runtime: unsupported LLM_PROVIDER %q (want mock|openai|deepseek|openai-compatible)", c.LLM.Provider)
	}
	if c.LLM.Timeout <= 0 {
		c.LLM.Timeout = 45 * time.Second
	}
	if c.LLM.MaxRetries < 0 {
		c.LLM.MaxRetries = 0
	}
	if c.LLM.RetryBackoff <= 0 {
		c.LLM.RetryBackoff = 300 * time.Millisecond
	}

	if c.Credit.Enabled {
		if c.Credit.BaseURL == "" {
			return c, errors.New("agent-runtime: AGENT_RUNTIME_CREDIT_URL is required when credit is enabled")
		}
		if c.Credit.InternalToken == "" {
			return c, errors.New("agent-runtime: CREDIT_INTERNAL_TOKEN (spend) is required when credit is enabled")
		}
		if c.Credit.AdminToken == "" {
			return c, errors.New("agent-runtime: CREDIT_ADMIN_TOKEN (refund grant) is required when credit is enabled")
		}
	}
	if _, err := billing.ParseAmount4(c.Credit.ReserveAmount); err != nil {
		return c, fmt.Errorf("agent-runtime: AGENT_RUNTIME_RESERVE_CREDITS: %w", err)
	}
	if _, err := billing.ParseAmount4(c.Credit.PricePer1KPrompt); err != nil {
		return c, fmt.Errorf("agent-runtime: AGENT_RUNTIME_PRICE_PER_1K_PROMPT: %w", err)
	}
	if _, err := billing.ParseAmount4(c.Credit.PricePer1KCompletion); err != nil {
		return c, fmt.Errorf("agent-runtime: AGENT_RUNTIME_PRICE_PER_1K_COMPLETION: %w", err)
	}
	if !validCurrency(c.Credit.Currency) {
		return c, fmt.Errorf("agent-runtime: invalid credit currency %q", c.Credit.Currency)
	}
	return c, nil
}

func validCurrency(value string) bool {
	if len(value) != 3 {
		return false
	}
	for _, r := range value {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

func envString(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback
	}
	return value
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func envList(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if value := strings.ToLower(strings.TrimSpace(part)); value != "" {
			out = append(out, value)
		}
	}
	return out
}

func envNonNegativeInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return fallback
	}
	return value
}

func envDuration(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
