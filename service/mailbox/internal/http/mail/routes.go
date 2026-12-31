package mail

import (
	_ "embed"
	"errors"
	"fmt"
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/domainhttp"
)

// routesYAML is the mailbox service's public /c/mailbox route table. The edge
// gateway only authenticates and proxies; this service serves the routes
// itself through domainhttp.
//
//go:embed routes.yaml
var routesYAML []byte

// NewHandler builds the public /c/mailbox handler. All routes are public at
// this layer and trust the identity headers injected by the edge gateway
// (domainhttp.TrustedIdentity restores them as request claims).
func NewHandler(svcCtx *ServiceContext) (http.Handler, error) {
	if svcCtx == nil {
		return nil, errors.New("mailbox mail BFF service context is nil")
	}
	handlers := map[string]http.HandlerFunc{
		"mail.get_plans":                   PlansHandler(svcCtx),
		"mail.create_order":                CreateOrderHandler(svcCtx),
		"mail.get_order":                   GetOrderHandler(svcCtx),
		"mail.list_agents":                 AgentsHandler(svcCtx),
		"mail.get_agent_summary":           AgentSummaryHandler(svcCtx),
		"mail.claim_mailbox":               ClaimMailboxHandler(svcCtx),
		"mail.list_domains":                DomainsHandler(svcCtx),
		"mail.list_messages":               ListMessagesHandler(svcCtx),
		"mail.get_message":                 GetMessageHandler(svcCtx),
		"mail.list_organization_mailboxes": ListOrganizationMailboxesHandler(svcCtx),
		"mail.list_organization_messages":  ListOrganizationMessagesHandler(svcCtx),
		"mail.get_organization_message":    GetOrganizationMessageHandler(svcCtx),
		"mail.assign_mailbox_organization": AssignMailboxOrganizationHandler(svcCtx),
		"mail.remove_mailbox_organization": RemoveMailboxOrganizationHandler(svcCtx),
	}
	handler, err := domainhttp.NewHandler("mailbox", routesYAML, handlers)
	if err != nil {
		return nil, fmt.Errorf("mailbox mail BFF: %w", err)
	}
	return handler, nil
}
