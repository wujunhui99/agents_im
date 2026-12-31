// Package subscription implements the human-authenticated BFF for agtim.io
// subscription plans.
//
// The browser never talks to the subscription, identity, or mailbox services
// directly. This package resolves the authenticated human, derives the owner
// account id server-side, and aggregates subscription state with agent and
// mailbox usage. Internal call failures are surfaced as explicit errors rather
// than empty or fake data.
package subscription

import (
	"os"
	"strings"

	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
)

const (
	defaultSubscriptionURL = "http://subscription:8792"
	defaultMailboxURL      = "http://mailbox:8091"
)

// Config holds the cluster-internal endpoints and tokens for the subscription
// BFF. Values come from the api-gateway Deployment env; tests inject httptest
// URLs.
type Config struct {
	SubscriptionURL   string
	SubscriptionToken string
	MailboxURL        string
	MailboxToken      string
}

// ConfigFromEnv reads the subscription BFF environment. A missing URL falls back
// to the in-cluster Service DNS name inside the client constructors. A missing
// token leaves that dependency unconfigured, which callers surface as 503
// rather than a fake success.
func ConfigFromEnv() Config {
	return Config{
		SubscriptionURL:   strings.TrimSpace(os.Getenv("SUBSCRIPTION_URL")),
		SubscriptionToken: strings.TrimSpace(os.Getenv("SUBSCRIPTION_INTERNAL_TOKEN")),
		MailboxURL:        strings.TrimSpace(os.Getenv("MAILBOX_URL")),
		MailboxToken:      strings.TrimSpace(os.Getenv("MAILBOX_INTERNAL_TOKEN")),
	}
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
// clients are shared with the existing api-gateway user domain.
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
