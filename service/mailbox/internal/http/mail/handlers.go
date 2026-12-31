package mail

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
	"google.golang.org/grpc/status"
)

const (
	maxRequestBodyBytes = 64 << 10
	defaultInboxLimit   = 20
	maxInboxLimit       = 50
)

type agentSummary struct {
	AgentID     string `json:"agent_id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	IsPrimary   bool   `json:"is_primary,omitempty"`
}

type agentsData struct {
	Agents []agentSummary `json:"agents"`
}

type orderData struct {
	Order *Order `json:"order"`
}

// AgentsHandler lists the Agent identities explicitly owned by the
// authenticated human account. Email is never used to pair an Agent and the
// Agent's email may be empty.
func AgentsHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		human, err := svcCtx.currentHuman(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		agents, err := svcCtx.ownedAgentSummaries(ctx, human)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, &agentsData{Agents: agents})
	}
}

// AgentSummaryHandler proxies GET /internal/mailboxes for the verified Agent.
func AgentSummaryHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		human, err := svcCtx.currentHuman(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		agent, err := svcCtx.requireOwnedAgent(ctx, human, pathvar.Vars(r)["agent_id"])
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.Mailbox.ListMailboxes(ctx, agent.AgentID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// ClaimMailboxHandler proxies POST /internal/mailboxes/claim for the verified
// Agent. The browser can only choose prefix/domain; Agent identity comes from
// the server-side ownership check.
func ClaimMailboxHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Prefix string `json:"prefix"`
			Domain string `json:"domain"`
		}
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeHandlerError(w, r, err)
			return
		}

		ctx := r.Context()
		human, err := svcCtx.currentHuman(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		agent, err := svcCtx.requireOwnedAgent(ctx, human, pathvar.Vars(r)["agent_id"])
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.Mailbox.ClaimMailbox(ctx, agent.AgentID, ClaimMailboxRequest{
			Prefix: req.Prefix,
			Domain: req.Domain,
		})
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// DomainsHandler proxies GET /internal/domains for the verified Agent so the
// browser can render the domain options configured on the mailbox service.
func DomainsHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		human, err := svcCtx.currentHuman(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		agent, err := svcCtx.requireOwnedAgent(ctx, human, pathvar.Vars(r)["agent_id"])
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.Mailbox.ListDomains(ctx, agent.AgentID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// ListMessagesHandler proxies one inbox page. mailbox_id is always required and
// forwarded in the query string.
func ListMessagesHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		mailboxID := strings.TrimSpace(vars["mailbox_id"])
		if mailboxID == "" {
			writeHandlerError(w, r, apperror.InvalidArgumentField("mailbox_id is required", "mailbox_id"))
			return
		}
		query := r.URL.Query()
		limit, err := parseInboxLimit(query.Get("limit"))
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		unreadOnly, err := parseUnreadOnly(query.Get("unread_only"))
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		cursor := query.Get("cursor")

		ctx := r.Context()
		human, err := svcCtx.currentHuman(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		agent, err := svcCtx.requireOwnedAgent(ctx, human, vars["agent_id"])
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.Mailbox.Inbox(ctx, agent.AgentID, mailboxID, limit, cursor, unreadOnly)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// GetMessageHandler proxies one message read. Reading marks the message read in
// the mailbox service; unknown or cross-Agent mailbox/message ids stay 404.
func GetMessageHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		mailboxID := strings.TrimSpace(vars["mailbox_id"])
		messageID := strings.TrimSpace(vars["message_id"])
		if mailboxID == "" {
			writeHandlerError(w, r, apperror.InvalidArgumentField("mailbox_id is required", "mailbox_id"))
			return
		}
		if messageID == "" {
			writeHandlerError(w, r, apperror.InvalidArgumentField("message_id is required", "message_id"))
			return
		}

		ctx := r.Context()
		human, err := svcCtx.currentHuman(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		agent, err := svcCtx.requireOwnedAgent(ctx, human, vars["agent_id"])
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.Mailbox.GetMessage(ctx, agent.AgentID, mailboxID, messageID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// PlansHandler is public and returns only the browser-safe catalog projection.
func PlansHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := svcCtx.Mailpay.Catalog(r.Context())
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// CreateOrderHandler starts a mailbox-quota purchase. Buyer identity and Agent
// binding are derived server-side; the request may only carry quantity/provider.
func CreateOrderHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Quantity int    `json:"quantity"`
			Provider string `json:"provider"`
		}
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeHandlerError(w, r, err)
			return
		}

		ctx := r.Context()
		human, err := svcCtx.currentHuman(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		buyerAccountID, err := humanPublicID(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		agent, err := svcCtx.requireOwnedAgent(ctx, human, pathvar.Vars(r)["agent_id"])
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		order, err := svcCtx.Mailpay.CreateOrder(ctx, CreateOrderRequest{
			BuyerAccountID: buyerAccountID,
			BuyerEmail:     strings.TrimSpace(human.GetEmail()),
			AgentID:        agent.AgentID,
			Quantity:       req.Quantity,
			Provider:       req.Provider,
		})
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, &orderData{Order: order})
	}
}

// GetOrderHandler returns one mailpay order only when its buyer matches the
// authenticated human. A mismatched buyer is indistinguishable from a missing
// order (404).
func GetOrderHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if _, err := svcCtx.currentHuman(ctx); err != nil {
			writeHandlerError(w, r, err)
			return
		}
		buyerAccountID, err := humanPublicID(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		orderID := strings.TrimSpace(pathvar.Vars(r)["order_id"])
		if orderID == "" {
			writeHandlerError(w, r, apperror.InvalidArgumentField("order_id is required", "order_id"))
			return
		}
		order, err := svcCtx.Mailpay.GetOrder(ctx, orderID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		if order == nil || strings.TrimSpace(order.BuyerAccountID) != buyerAccountID {
			writeHandlerError(w, r, apperror.NotFound("order not found"))
			return
		}
		response.WriteOK(w, &orderData{Order: order})
	}
}

// currentHuman resolves the authenticated account and requires it to be human.
// Agent tokens are rejected outright; the mail BFF never auto-creates an Agent.
func (s *ServiceContext) currentHuman(ctx context.Context) (*userpb.UserEntity, error) {
	if ctxuser.IsAgent(ctx) {
		return nil, apperror.Forbidden("human account required")
	}
	userID, err := ctxuser.UserID(ctx)
	if err != nil {
		return nil, err
	}
	if s == nil || s.Users == nil {
		return nil, apperror.ServiceUnavailable("identity service is unavailable")
	}
	resp, err := s.Users.GetUserByID(ctx, &userpb.GetUserByIDRequest{UserId: userID})
	if err != nil {
		return nil, identityError(err)
	}
	if resp == nil || resp.GetUser() == nil {
		return nil, apperror.ServiceUnavailable("identity service returned an invalid response")
	}
	user := resp.GetUser()
	if strings.EqualFold(strings.TrimSpace(user.GetAccountType()), ctxuser.AccountTypeAgent) {
		return nil, apperror.Forbidden("human account required")
	}
	if strings.TrimSpace(user.GetEmail()) == "" {
		return nil, apperror.Internal("account email is unavailable")
	}
	return user, nil
}

// humanPublicID is the stable hum_ id used as mailpay's buyer identity. Legacy
// tokens without a public id cannot be mapped to a buyer and are rejected.
func humanPublicID(ctx context.Context) (string, error) {
	publicID, err := ctxuser.PublicUserID(ctx)
	if err != nil {
		return "", err
	}
	publicID = strings.TrimSpace(publicID)
	if !strings.HasPrefix(publicID, "hum_") {
		return "", apperror.Forbidden("human public account id is required")
	}
	return publicID, nil
}

// ownedAgentSummaries lists every Agent identity explicitly owned by human.
func (s *ServiceContext) ownedAgentSummaries(ctx context.Context, human *userpb.UserEntity) ([]agentSummary, error) {
	if s == nil || s.AgentOwners == nil {
		return nil, apperror.ServiceUnavailable("identity service is unavailable")
	}
	ownerRef := strings.TrimSpace(human.GetPublicUserId())
	if ownerRef == "" {
		ownerRef = strings.TrimSpace(human.GetUserId())
	}
	resp, err := s.AgentOwners.ListOwnedAgents(ctx, &agentownersv1.ListOwnedAgentsRequest{OwnerUserId: ownerRef})
	if err != nil {
		return nil, identityError(err)
	}
	agents := make([]agentSummary, 0, len(resp.GetAgents()))
	for index, agent := range resp.GetAgents() {
		if agent == nil || strings.TrimSpace(agent.GetAgentId()) == "" {
			continue
		}
		agents = append(agents, agentSummary{
			AgentID:     strings.TrimSpace(agent.GetAgentId()),
			Email:       strings.TrimSpace(agent.GetEmail()),
			DisplayName: firstNonEmpty(agent.GetDisplayName(), agent.GetName()),
			IsPrimary:   index == 0,
		})
	}
	return agents, nil
}

func (s *ServiceContext) requireOwnedAgent(ctx context.Context, human *userpb.UserEntity, requestedID string) (*agentSummary, error) {
	requestedID = strings.TrimSpace(requestedID)
	if requestedID == "" {
		return nil, apperror.InvalidArgumentField("agent_id is required", "agent_id")
	}
	agents, err := s.ownedAgentSummaries(ctx, human)
	if err != nil {
		return nil, err
	}
	for index := range agents {
		if agents[index].AgentID == requestedID {
			selected := agents[index]
			return &selected, nil
		}
	}
	return nil, apperror.NotFound("agent not found")
}

func agentPublicID(agent *userpb.UserEntity) string {
	if id := strings.TrimSpace(agent.GetPublicUserId()); id != "" {
		return id
	}
	return strings.TrimSpace(agent.GetUserId())
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// identityError maps gRPC status codes from identity-rpc to the gateway's
// apperror vocabulary without double-wrapping existing app errors.
func identityError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := status.FromError(err); !ok {
		return err
	}
	return rpcerror.FromStatus(err)
}

func parseInboxLimit(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultInboxLimit, nil
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 1 || limit > maxInboxLimit {
		return 0, apperror.InvalidArgumentField("limit must be between 1 and 50", "limit")
	}
	return limit, nil
}

func parseUnreadOnly(raw string) (bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, apperror.InvalidArgumentField("unread_only must be a boolean", "unread_only")
	}
	return value, nil
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return apperror.InvalidArgument("request body is required")
	}
	body := http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return apperror.InvalidArgument("request body is too large")
		}
		return apperror.InvalidArgument("invalid request body")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return apperror.InvalidArgument("request body must contain a single JSON object")
	}
	return nil
}

func writeHandlerError(w http.ResponseWriter, r *http.Request, err error) {
	var upstream *upstreamError
	if errors.As(err, &upstream) {
		writeUpstreamError(w, upstream)
		return
	}
	httpx.ErrorCtx(r.Context(), w, err)
}
