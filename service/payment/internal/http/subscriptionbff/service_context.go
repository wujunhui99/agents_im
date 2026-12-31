// Package subscriptionbff implements the human-authenticated BFF for agtim.io
// subscription plans.
//
// The browser never talks to the subscription, identity, or mailbox services
// directly. This package resolves the authenticated human, derives the owner
// account id server-side, and aggregates subscription state with agent and
// mailbox usage. Internal call failures are surfaced as explicit errors rather
// than empty or fake data.
package subscriptionbff

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/zeromicro/go-zero/zrpc"

	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
)

const (
	DefaultPaymentHTTPPort       = 8788
	DefaultMailboxURL            = "http://mailbox:8091"
	DefaultIdentityRPCEndpoint   = "127.0.0.1:9090"
	EnvPaymentHTTPPort           = "PAYMENT_HTTP_PORT"
	EnvSubscriptionURL           = "SUBSCRIPTION_URL"
	EnvSubscriptionInternalToken = "SUBSCRIPTION_INTERNAL_TOKEN"
	EnvMailboxURL                = "MAILBOX_URL"
	EnvMailboxInternalToken      = "MAILBOX_INTERNAL_TOKEN"
	EnvIdentityRPCEndpoint       = "IDENTITY_RPC_ENDPOINT"
	EnvAuthRPCEndpoint           = "AUTH_RPC_ENDPOINT"
)

// Config holds the cluster-internal endpoints and tokens for the subscription
// BFF. Values come from the payment process env; tests inject httptest URLs.
type Config struct {
	SubscriptionURL     string
	SubscriptionToken   string
	MailboxURL          string
	MailboxToken        string
	IdentityRPCEndpoint string
}

// ConfigFromEnv reads the subscription BFF environment. The subscription
// module now lives inside this payment process, so an unset SUBSCRIPTION_URL is
// served from the local HTTP listener rather than the retired subscription:8792
// Service. A missing token leaves that dependency unconfigured, which callers
// surface as 503 rather than a fake success.
func ConfigFromEnv() Config {
	return Config{
		SubscriptionURL:     strings.TrimSpace(os.Getenv(EnvSubscriptionURL)),
		SubscriptionToken:   strings.TrimSpace(os.Getenv(EnvSubscriptionInternalToken)),
		MailboxURL:          strings.TrimSpace(os.Getenv(EnvMailboxURL)),
		MailboxToken:        strings.TrimSpace(os.Getenv(EnvMailboxInternalToken)),
		IdentityRPCEndpoint: identityEndpointFromEnv(),
	}
}

// ConfigForHTTPPort is ConfigFromEnv with the subscription self-call default
// pinned to the exact HTTP port the payment process is listening on.
func ConfigForHTTPPort(httpPort int) Config {
	cfg := ConfigFromEnv()
	if cfg.SubscriptionURL == "" {
		cfg.SubscriptionURL = LoopbackURL(httpPort)
	}
	if cfg.MailboxURL == "" {
		cfg.MailboxURL = DefaultMailboxURL
	}
	return cfg
}

// DefaultSubscriptionURL derives the in-process subscription base URL from the
// payment HTTP port environment (PAYMENT_HTTP_PORT, then the legacy PORT
// fallback), defaulting to 8788.
func DefaultSubscriptionURL() string {
	raw := strings.TrimSpace(os.Getenv(EnvPaymentHTTPPort))
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("PORT"))
	}
	port, err := strconv.Atoi(raw)
	if raw == "" || err != nil || port <= 0 || port > 65535 {
		port = DefaultPaymentHTTPPort
	}
	return LoopbackURL(port)
}

// LoopbackURL returns the loopback base URL for the payment HTTP listener.
func LoopbackURL(httpPort int) string {
	if httpPort <= 0 || httpPort > 65535 {
		httpPort = DefaultPaymentHTTPPort
	}
	return "http://127.0.0.1:" + strconv.Itoa(httpPort)
}

func identityEndpointFromEnv() string {
	if endpoint := strings.TrimSpace(os.Getenv(EnvIdentityRPCEndpoint)); endpoint != "" {
		return endpoint
	}
	if endpoint := strings.TrimSpace(os.Getenv(EnvAuthRPCEndpoint)); endpoint != "" {
		return endpoint
	}
	return DefaultIdentityRPCEndpoint
}

// IdentityClients bundles the identity RPC clients used by the BFF plus the
// underlying connection so the process can close it on shutdown.
type IdentityClients struct {
	Users       userclient.User
	AgentOwners agentownersv1.AgentOwnersClient
	client      zrpc.Client
}

// NewIdentityClients dials the identity RPC endpoint non-blockingly.
func NewIdentityClients(endpoint string) (*IdentityClients, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil, fmt.Errorf("%s is required", EnvIdentityRPCEndpoint)
	}
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil || strings.TrimSpace(host) == "" || strings.TrimSpace(port) == "" {
		return nil, fmt.Errorf("%s must be a host:port endpoint", EnvIdentityRPCEndpoint)
	}
	conf := zrpc.NewDirectClientConf([]string{endpoint}, "", "")
	conf.NonBlock = true
	conf.Timeout = 5000
	client, err := zrpc.NewClient(conf)
	if err != nil {
		return nil, fmt.Errorf("identity rpc client: %w", err)
	}
	return &IdentityClients{
		Users:       userclient.NewUser(client),
		AgentOwners: agentownersv1.NewAgentOwnersClient(client.Conn()),
		client:      client,
	}, nil
}

// Close releases the identity RPC connection.
func (c *IdentityClients) Close() error {
	if c == nil || c.client == nil || c.client.Conn() == nil {
		return nil
	}
	return c.client.Conn().Close()
}

// ServiceContext bundles the identity RPC surfaces and the internal HTTP
// clients used by the subscription handlers.
type ServiceContext struct {
	Config       Config
	Users        userclient.User
	AgentOwners  agentownersv1.AgentOwnersClient
	Subscription *Client
	Mailbox      *MailboxQuotaClient
}

// NewServiceContext builds the subscription BFF dependencies. The identity
// clients are constructed once in the payment process and shared by handlers.
func NewServiceContext(
	cfg Config,
	users userclient.User,
	agentOwners agentownersv1.AgentOwnersClient,
) *ServiceContext {
	return &ServiceContext{
		Config:       cfg,
		Users:        users,
		AgentOwners:  agentOwners,
		Subscription: NewClient(cfg.SubscriptionURL, cfg.SubscriptionToken),
		Mailbox:      NewMailboxQuotaClient(cfg.MailboxURL, cfg.MailboxToken),
	}
}
