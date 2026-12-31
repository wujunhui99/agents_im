// Package mail implements the human-authenticated BFF for mail.agtim.io.
//
// The browser only ever talks to this package's public routes. The package
// resolves the current human's paired Agent through identity-rpc and then calls
// the cluster-internal mailbox/mailpay APIs with server-held tokens. The
// client-supplied X-Agent-ID and buyer fields are never trusted.
package mail

import (
	"os"
	"strings"

	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/organizationsclient"
)

const (
	defaultMailboxURL = "http://mailbox:8091"
	defaultMailpayURL = "http://mailpay:8790"
)

// Config holds the cluster-internal endpoints and tokens for the mail BFF.
// Values come from the api-gateway Deployment env; tests inject httptest URLs.
type Config struct {
	MailboxURL   string
	MailboxToken string
	MailpayURL   string
	MailpayToken string
}

// ConfigFromEnv reads the optional mail BFF environment. Missing endpoints fall
// back to the in-cluster Service DNS names. A missing token leaves that
// dependency unconfigured, which callers surface as 503 rather than a fake
// success.
func ConfigFromEnv() Config {
	return Config{
		MailboxURL:   strings.TrimSpace(os.Getenv("MAILBOX_URL")),
		MailboxToken: strings.TrimSpace(os.Getenv("MAILBOX_INTERNAL_TOKEN")),
		MailpayURL:   strings.TrimSpace(os.Getenv("MAILPAY_URL")),
		MailpayToken: strings.TrimSpace(os.Getenv("MAILPAY_INTERNAL_TOKEN")),
	}
}

// ServiceContext bundles the identity RPC surfaces and the internal HTTP
// clients used by the mail handlers.
type ServiceContext struct {
	Config        Config
	Users         userclient.User
	AgentOwners   agentownersv1.AgentOwnersClient
	Organizations organizationsclient.Organizations
	Mailbox       *MailboxClient
	Mailpay       *MailpayClient
}

// NewServiceContext builds the mail BFF dependencies. The identity clients are
// shared with the existing api-gateway user domain.
func NewServiceContext(cfg Config, users userclient.User, agentOwners agentownersv1.AgentOwnersClient, organizations organizationsclient.Organizations) *ServiceContext {
	return &ServiceContext{
		Config:        cfg,
		Users:         users,
		AgentOwners:   agentOwners,
		Organizations: organizations,
		Mailbox:       NewMailboxClient(cfg.MailboxURL, cfg.MailboxToken),
		Mailpay:       NewMailpayClient(cfg.MailpayURL, cfg.MailpayToken),
	}
}
