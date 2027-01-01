package gateway

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

// registerMailBillingTools adds the safe read-only mail billing capabilities
// found by the #715 audit. Creating/paying a mail quota order stays a human
// payment-approval flow and is intentionally not exposed to Agents.
func (s *Server) registerMailBillingTools() {
	addTool(s, toolSpec{
		Name:        "get_mail_plans",
		Title:       "Get mail plans",
		Description: "Read the Agent Mail mailbox quota plan catalog: unit price, minimum quantity, term, currency, payment providers and default provider. Read-only; this tool never creates or pays an order (mail quota purchase requires a human in mail-web).",
		Scope:       scope.MailRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getMailPlans)

	addTool(s, toolSpec{
		Name:  "get_mail_order",
		Title: "Get mail order status",
		Description: "Read the status of one Agent Mail quota order belonging to this agent (and, when the token carries a human authorizer, to that human buyer). " +
			"Buyer identity and the checkout payment URL are omitted. Missing and other-owner orders are indistinguishable NOT_FOUND. " +
			"This tool is read-only; it never creates or pays an order.",
		Scope:       scope.MailRead,
		InputSchema: getMailOrderSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getMailOrder)
}

func (s *Server) mailBillingBackend() (backend.MailBillingBackend, error) {
	if s.mail == nil {
		return nil, apperror.Internal("mail backend is not configured")
	}
	b, ok := s.mail.(backend.MailBillingBackend)
	if !ok {
		return nil, apperror.Internal("mail billing backend is not configured")
	}
	return b, nil
}

func (s *Server) getMailPlans(ctx context.Context, _ emptyInput, session auth.Session) (backend.MailPlans, error) {
	b, err := s.mailBillingBackend()
	if err != nil {
		return backend.MailPlans{}, err
	}
	plans, err := b.GetMailPlans(ctx)
	if err != nil {
		return backend.MailPlans{}, err
	}
	if plans == nil {
		return backend.MailPlans{}, apperror.Internal("mailpay returned no plans")
	}
	return *plans, nil
}

type getMailOrderInput struct {
	OrderID string `json:"order_id"`
}

type getMailOrderOutput struct {
	Order backend.MailOrder `json:"order"`
}

func (s *Server) getMailOrder(ctx context.Context, in getMailOrderInput, session auth.Session) (getMailOrderOutput, error) {
	orderID := strings.TrimSpace(in.OrderID)
	if orderID == "" {
		return getMailOrderOutput{}, apperror.InvalidArgumentField("order_id is required", "order_id")
	}
	if len(orderID) > 128 {
		return getMailOrderOutput{}, apperror.InvalidArgumentField("order_id must be 128 characters or fewer", "order_id")
	}
	b, err := s.mailBillingBackend()
	if err != nil {
		return getMailOrderOutput{}, err
	}
	order, err := b.GetMailOrder(ctx, orderID, session.Subject(), session.ActAccountID)
	if err != nil {
		return getMailOrderOutput{}, err
	}
	if order == nil {
		return getMailOrderOutput{}, apperror.NotFound("order not found")
	}
	return getMailOrderOutput{Order: *order}, nil
}
