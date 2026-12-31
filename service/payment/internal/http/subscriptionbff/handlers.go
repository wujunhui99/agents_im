package subscriptionbff

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	agentownersv1 "github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/grpc/status"
)

const maxJSONBodyBytes = 64 << 10

var allowedPlans = map[string]struct{}{
	"starter": {},
	"plus":    {},
	"pro":     {},
	"max":     {},
}

type agentUsage struct {
	Used  int `json:"used"`
	Limit int `json:"limit"`
}

type mailboxUsage struct {
	Used              int             `json:"used"`
	ServiceCapacity   int             `json:"service_capacity"`
	PlanSeats         int             `json:"plan_seats"`
	BaseQuantity      int             `json:"base_quantity"`
	PurchasedQuantity int             `json:"purchased_quantity"`
	AvailableQuantity int             `json:"available_quantity"`
	OverQuota         json.RawMessage `json:"over_quota"`
}

type usage struct {
	Agents    agentUsage   `json:"agents"`
	Mailboxes mailboxUsage `json:"mailboxes"`
}

type overview struct {
	Subscription json.RawMessage `json:"subscription"`
	Usage        usage           `json:"usage"`
}

// PlansHandler is public and proxies the subscription catalog unchanged.
func PlansHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := svcCtx.subscriptionClient().Catalog(r.Context())
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// GetSubscriptionHandler returns the human's subscription projection together
// with agent usage (from identity) and mailbox usage (from mailbox).
func GetSubscriptionHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if _, err := svcCtx.currentHuman(ctx); err != nil {
			writeHandlerError(w, r, err)
			return
		}
		ownerAccountID, err := humanPublicID(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		internalUserID, err := ctxuser.UserID(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		subscriptionRaw, err := svcCtx.subscriptionClient().GetSubscription(ctx, ownerAccountID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		agentsUsage, err := svcCtx.agentUsage(ctx, internalUserID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		mailboxesUsage, err := svcCtx.mailboxUsage(ctx, ownerAccountID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, overview{
			Subscription: subscriptionRaw,
			Usage: usage{
				Agents:    agentsUsage,
				Mailboxes: mailboxesUsage,
			},
		})
	}
}

// CreateCheckoutHandler starts a subscription checkout for the authenticated
// human. The request carries only a plan code.
func CreateCheckoutHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Plan string `json:"plan"`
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
		ownerAccountID, err := humanPublicID(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		plan, err := normalizePlan(req.Plan)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.subscriptionClient().CreateCheckout(ctx, CheckoutRequest{
			OwnerAccountID: ownerAccountID,
			OwnerEmail:     strings.TrimSpace(human.GetEmail()),
			Plan:           plan,
		})
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteJSON(w, http.StatusCreated, string(apperror.CodeOK), "ok", data)
	}
}

// UpgradeHandler proxies an immediate upgrade or a period-end downgrade.
func UpgradeHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Plan string `json:"plan"`
		}
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeHandlerError(w, r, err)
			return
		}
		ctx := r.Context()
		if _, err := svcCtx.currentHuman(ctx); err != nil {
			writeHandlerError(w, r, err)
			return
		}
		ownerAccountID, err := humanPublicID(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		plan, err := normalizePlan(req.Plan)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.subscriptionClient().Upgrade(ctx, ownerAccountID, plan)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// CancelHandler schedules cancellation at the end of the billing period.
func CancelHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return proxyHumanAction(svcCtx, func(ctx context.Context, ownerAccountID string) (json.RawMessage, error) {
		return svcCtx.subscriptionClient().Cancel(ctx, ownerAccountID)
	})
}

// ResumeHandler revokes a scheduled cancellation.
func ResumeHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return proxyHumanAction(svcCtx, func(ctx context.Context, ownerAccountID string) (json.RawMessage, error) {
		return svcCtx.subscriptionClient().Resume(ctx, ownerAccountID)
	})
}

// PortalHandler returns the provider billing portal URL for the authenticated
// human.
func PortalHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return proxyHumanAction(svcCtx, func(ctx context.Context, ownerAccountID string) (json.RawMessage, error) {
		return svcCtx.subscriptionClient().Portal(ctx, ownerAccountID)
	})
}

func proxyHumanAction(
	svcCtx *ServiceContext,
	action func(ctx context.Context, ownerAccountID string) (json.RawMessage, error),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if _, err := svcCtx.currentHuman(ctx); err != nil {
			writeHandlerError(w, r, err)
			return
		}
		ownerAccountID, err := humanPublicID(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := action(ctx, ownerAccountID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// WebhookCreemHandler is public and forwards the raw body and creem-signature
// header to the subscription service unchanged, returning its status and body.
func WebhookCreemHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Body == nil {
			writeUpstreamError(w, &upstreamError{
				status:  http.StatusBadRequest,
				code:    "INVALID_ARGUMENT",
				message: "request body is required",
			})
			return
		}
		body := http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes)
		raw, err := io.ReadAll(body)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeUpstreamError(w, &upstreamError{
					status:  http.StatusRequestEntityTooLarge,
					code:    "REQUEST_TOO_LARGE",
					message: "request body is too large",
				})
				return
			}
			writeUpstreamError(w, &upstreamError{
				status:  http.StatusBadRequest,
				code:    "INVALID_ARGUMENT",
				message: "invalid request body",
			})
			return
		}
		statusCode, respBody, respContentType, err := svcCtx.subscriptionClient().Webhook(
			r.Context(),
			raw,
			r.Header.Get("creem-signature"),
			r.Header.Get("Content-Type"),
		)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		if respContentType == "" {
			respContentType = "application/json; charset=utf-8"
		}
		w.Header().Set("Content-Type", respContentType)
		w.WriteHeader(statusCode)
		_, _ = w.Write(respBody)
	}
}

func (s *ServiceContext) subscriptionClient() *Client {
	if s == nil {
		return nil
	}
	return s.Subscription
}

func (s *ServiceContext) agentUsage(ctx context.Context, internalUserID string) (agentUsage, error) {
	if s == nil || s.AgentOwners == nil {
		return agentUsage{}, apperror.ServiceUnavailable("identity service is unavailable")
	}
	result, err := s.AgentOwners.ListOwnedAgents(ctx, &agentownersv1.ListOwnedAgentsRequest{
		OwnerUserId: internalUserID,
	})
	if err != nil {
		return agentUsage{}, identityError(err)
	}
	if result == nil {
		return agentUsage{}, apperror.ServiceUnavailable("identity service returned an invalid response")
	}
	used := int(result.GetQuotaUsed())
	if count := len(result.GetAgents()); used < count {
		used = count
	}
	return agentUsage{
		Used:  used,
		Limit: int(result.GetQuotaLimit()),
	}, nil
}

func (s *ServiceContext) mailboxUsage(ctx context.Context, ownerAccountID string) (mailboxUsage, error) {
	if s == nil || s.Mailbox == nil {
		return mailboxUsage{}, newUpstreamUnavailable("mailbox service is not configured")
	}
	result, err := s.Mailbox.OwnerPlanQuota(ctx, ownerAccountID)
	if err != nil {
		return mailboxUsage{}, err
	}
	quota := result.Quota
	planSeats := 0
	if result.Plan != nil {
		planSeats = result.Plan.Seats
	}
	overQuota := quota.OverQuota
	if len(overQuota) == 0 || string(overQuota) == "null" {
		overQuota = json.RawMessage("0")
	}
	return mailboxUsage{
		Used:              quota.UsedQuantity,
		ServiceCapacity:   quota.ServiceCapacity,
		PlanSeats:         planSeats,
		BaseQuantity:      quota.BaseQuantity,
		PurchasedQuantity: quota.PurchasedQuantity,
		AvailableQuantity: quota.AvailableQuantity,
		OverQuota:         overQuota,
	}, nil
}

func normalizePlan(raw string) (string, error) {
	plan := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := allowedPlans[plan]; !ok {
		return "", apperror.InvalidArgumentField("plan must be one of starter, plus, pro, max", "plan")
	}
	return plan, nil
}

// currentHuman resolves the authenticated account and requires it to be human.
// Agent tokens are rejected outright.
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

// humanPublicID is the stable hum_ id used as the subscription owner identity.
// Legacy tokens without a public id cannot be mapped to an owner and are rejected.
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

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return apperror.InvalidArgument("request body is required")
	}
	body := http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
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
	statusCode, payload := response.GoZeroErrorHandlerCtx(r.Context(), err)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}
