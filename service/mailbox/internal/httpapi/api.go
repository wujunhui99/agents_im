// Package httpapi is the thin HTTP adapter for the mailbox service. It handles
// routing, request size limits, authentication, JSON envelopes and status-code
// mapping; validation and delivery rules stay in package service.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

const (
	maxJSONBodyBytes       = 1 << 20
	defaultMaxRawBytes     = int64(10 << 20)
	readinessPingTimeout   = 2 * time.Second
	internalServiceName    = "mailbox"
	unsupportedSendCode    = "NOT_IMPLEMENTED"
	unsupportedSendMessage = "sending mail is not supported by this service"
)

// Application is the use-case surface consumed by the HTTP adapter.
type Application interface {
	Claim(ctx context.Context, agentID, rawPrefix, rawDomain string) (service.ClaimResult, error)
	GetMailbox(ctx context.Context, agentID string) (service.ClaimResult, error)
	ListMailboxes(ctx context.Context, agentID string) (service.MailboxList, error)
	GetQuota(ctx context.Context, agentID string) (service.Quota, error)
	Domains() service.MailboxDomains
	ListInbox(ctx context.Context, agentID string, query service.InboxQuery) (service.InboxPage, error)
	GetMessage(ctx context.Context, agentID, rawID, rawMailboxID string) (service.Message, error)
	ListOrganizationMailboxes(ctx context.Context, rawOrgID string) ([]service.Mailbox, error)
	ListOrganizationInbox(ctx context.Context, rawOrgID, rawMailboxID string, query service.InboxQuery) (service.InboxPage, error)
	GetOrganizationMessage(ctx context.Context, rawOrgID, rawMailboxID, rawMessageID string) (service.Message, error)
	AssignMailboxOrganization(ctx context.Context, agentID, rawMailboxID, rawOrgID string) (service.Mailbox, error)
	RemoveMailboxOrganization(ctx context.Context, agentID, rawMailboxID string) (service.Mailbox, error)
	CreateGrant(ctx context.Context, req service.GrantRequest) (service.GrantResult, error)
	UpsertOwnerPlan(ctx context.Context, req service.OwnerPlanRequest) (service.OwnerPlanResult, error)
	GetOwnerPlanQuota(ctx context.Context, rawOwnerAccountID string) (service.OwnerPlanQuota, error)
	Inbound(ctx context.Context, raw []byte) (service.InboundResult, error)
}

var _ Application = (*service.Service)(nil)

// Options configures authentication, limits and test seams for the adapter.
type Options struct {
	InternalToken string
	InboundSecret string
	GrantToken    string
	MaxRawBytes   int64
	Now           func() time.Time
	Logger        *log.Logger
}

// API owns the HTTP handler tree and its dependencies.
type API struct {
	app           Application
	ping          func(context.Context) error
	internalToken string
	grantToken    string
	inboundSecret []byte
	maxRawBytes   int64
	now           func() time.Time
	logger        *log.Logger
}

// New builds the adapter. A non-positive raw limit falls back to 10 MiB; the
// config package already rejects such values at startup.
func New(app Application, ping func(context.Context) error, opts Options) *API {
	maxRawBytes := opts.MaxRawBytes
	if maxRawBytes <= 0 {
		maxRawBytes = defaultMaxRawBytes
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}
	return &API{
		app:           app,
		ping:          ping,
		internalToken: opts.InternalToken,
		grantToken:    opts.GrantToken,
		inboundSecret: []byte(opts.InboundSecret),
		maxRawBytes:   maxRawBytes,
		now:           now,
		logger:        logger,
	}
}

// Handler returns the complete HTTP handler, including health, auth and panic
// recovery. Internal routes other than the signed inbound webhook require both
// the shared bearer token and a valid X-Agent-ID. POST /internal/grants and
// POST /internal/owner-plan are the exceptions: they accept only
// MAILBOX_GRANT_TOKEN and never use X-Agent-ID as authorization.
// GET /internal/owner-plan/quota accepts only MAILBOX_INTERNAL_TOKEN and no
// X-Agent-ID (the owner id is a query parameter resolved to an internal
// human owner).
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health.LivenessHandler(internalServiceName))
	mux.HandleFunc("GET /readyz", a.handleReady)
	mux.HandleFunc("POST /internal/mailboxes/claim", a.handleClaim)
	mux.HandleFunc("GET /internal/mailbox", a.handleGetMailbox)
	mux.HandleFunc("GET /internal/mailboxes", a.handleListMailboxes)
	mux.HandleFunc("GET /internal/quota", a.handleGetQuota)
	mux.HandleFunc("GET /internal/domains", a.handleDomains)
	mux.HandleFunc("GET /internal/inbox", a.handleInbox)
	mux.HandleFunc("GET /internal/messages/{id}", a.handleGetMessage)
	mux.HandleFunc("PUT /internal/mailboxes/{id}/organization", a.handleAssignMailboxOrganization)
	mux.HandleFunc("DELETE /internal/mailboxes/{id}/organization", a.handleRemoveMailboxOrganization)
	mux.HandleFunc("GET /internal/organizations/{org_id}/mailboxes", a.handleListOrganizationMailboxes)
	mux.HandleFunc("GET /internal/organizations/{org_id}/mailboxes/{mailbox_id}/messages", a.handleListOrganizationInbox)
	mux.HandleFunc("GET /internal/organizations/{org_id}/mailboxes/{mailbox_id}/messages/{message_id}", a.handleGetOrganizationMessage)
	mux.HandleFunc("POST /internal/grants", a.handleCreateGrant)
	mux.HandleFunc("POST /internal/owner-plan", a.handleUpsertOwnerPlan)
	mux.HandleFunc("GET /internal/owner-plan/quota", a.handleGetOwnerPlanQuota)
	mux.HandleFunc("POST /internal/messages/send", a.handleSendUnsupported)
	mux.HandleFunc("POST /internal/inbound", a.handleInbound)
	mux.HandleFunc("/", a.handleNotFound)
	return a.withRecovery(a.withInternalAuth(mux))
}

func (a *API) handleReady(w http.ResponseWriter, r *http.Request) {
	health.ReadinessHandler(internalServiceName, func(r *http.Request) []health.Check {
		ctx, cancel := context.WithTimeout(r.Context(), readinessPingTimeout)
		defer cancel()
		err := errors.New("database ping is not configured")
		if a.ping != nil {
			err = a.ping(ctx)
		}
		message := "ping ok"
		if err != nil {
			message = "ping failed"
		}
		return []health.Check{health.ComponentCheck("postgres", err == nil, message)}
	}).ServeHTTP(w, r)
}

func (a *API) handleClaim(w http.ResponseWriter, r *http.Request) {
	agentID, ok := ownerIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "missing authenticated agent", "")
		return
	}
	var request struct {
		Prefix string `json:"prefix"`
		Domain string `json:"domain"`
	}
	if !a.decodeJSON(w, r, &request) {
		return
	}
	result, err := a.app.Claim(r.Context(), agentID, request.Prefix, request.Domain)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mailbox": mailboxResponseFrom(result.Mailbox),
		"quota":   quotaResponseFrom(result.Quota),
	})
}

func (a *API) handleGetMailbox(w http.ResponseWriter, r *http.Request) {
	agentID, ok := ownerIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "missing authenticated agent", "")
		return
	}
	result, err := a.app.GetMailbox(r.Context(), agentID)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mailbox": mailboxResponseFrom(result.Mailbox),
		"quota":   quotaResponseFrom(result.Quota),
	})
}

func (a *API) handleListMailboxes(w http.ResponseWriter, r *http.Request) {
	agentID, ok := ownerIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "missing authenticated agent", "")
		return
	}
	result, err := a.app.ListMailboxes(r.Context(), agentID)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	mailboxes := make([]mailboxResponse, 0, len(result.Mailboxes))
	for _, mailbox := range result.Mailboxes {
		mailboxes = append(mailboxes, mailboxResponseFrom(mailbox))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mailboxes": mailboxes,
		"quota":     quotaResponseFrom(result.Quota),
	})
}

func (a *API) handleGetQuota(w http.ResponseWriter, r *http.Request) {
	agentID, ok := ownerIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "missing authenticated agent", "")
		return
	}
	quota, err := a.app.GetQuota(r.Context(), agentID)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"quota": quotaResponseFrom(quota)})
}

func (a *API) handleDomains(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.app.Domains())
}

func (a *API) handleInbox(w http.ResponseWriter, r *http.Request) {
	agentID, ok := ownerIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "missing authenticated agent", "")
		return
	}
	query := r.URL.Query()
	page, err := a.app.ListInbox(r.Context(), agentID, service.InboxQuery{
		Limit:      query.Get("limit"),
		Cursor:     query.Get("cursor"),
		UnreadOnly: query.Get("unread_only"),
		MailboxID:  query.Get("mailbox_id"),
	})
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inboxResponseFrom(page))
}

func (a *API) handleGetMessage(w http.ResponseWriter, r *http.Request) {
	agentID, ok := ownerIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "missing authenticated agent", "")
		return
	}
	message, err := a.app.GetMessage(r.Context(), agentID, r.PathValue("id"), r.URL.Query().Get("mailbox_id"))
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": messageResponseFrom(message)})
}

func (a *API) handleAssignMailboxOrganization(w http.ResponseWriter, r *http.Request) {
	agentID, ok := ownerIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "missing authenticated agent", "")
		return
	}
	var request struct {
		OrgID string `json:"org_id"`
	}
	if !a.decodeJSON(w, r, &request) {
		return
	}
	mailbox, err := a.app.AssignMailboxOrganization(r.Context(), agentID, r.PathValue("id"), request.OrgID)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mailbox": mailboxResponseFrom(mailbox)})
}

func (a *API) handleRemoveMailboxOrganization(w http.ResponseWriter, r *http.Request) {
	agentID, ok := ownerIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "missing authenticated agent", "")
		return
	}
	mailbox, err := a.app.RemoveMailboxOrganization(r.Context(), agentID, r.PathValue("id"))
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mailbox": mailboxResponseFrom(mailbox)})
}

func (a *API) handleListOrganizationMailboxes(w http.ResponseWriter, r *http.Request) {
	mailboxes, err := a.app.ListOrganizationMailboxes(r.Context(), r.PathValue("org_id"))
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	response := make([]mailboxResponse, 0, len(mailboxes))
	for _, mailbox := range mailboxes {
		response = append(response, mailboxResponseFrom(mailbox))
	}
	writeJSON(w, http.StatusOK, map[string]any{"mailboxes": response})
}

func (a *API) handleListOrganizationInbox(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	page, err := a.app.ListOrganizationInbox(r.Context(), r.PathValue("org_id"), r.PathValue("mailbox_id"), service.InboxQuery{
		Limit:      query.Get("limit"),
		Cursor:     query.Get("cursor"),
		UnreadOnly: query.Get("unread_only"),
		MailboxID:  r.PathValue("mailbox_id"),
	})
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inboxResponseFrom(page))
}

func (a *API) handleGetOrganizationMessage(w http.ResponseWriter, r *http.Request) {
	message, err := a.app.GetOrganizationMessage(r.Context(), r.PathValue("org_id"), r.PathValue("mailbox_id"), r.PathValue("message_id"))
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": messageResponseFrom(message)})
}

func (a *API) handleCreateGrant(w http.ResponseWriter, r *http.Request) {
	var request service.GrantRequest
	if !a.decodeJSON(w, r, &request) {
		return
	}
	result, err := a.app.CreateGrant(r.Context(), request)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"grant": grantResponseFrom(result.Grant),
		"quota": quotaResponseFrom(result.Quota),
	})
}

func (a *API) handleUpsertOwnerPlan(w http.ResponseWriter, r *http.Request) {
	var request service.OwnerPlanRequest
	if !a.decodeJSONStrict(w, r, &request) {
		return
	}
	result, err := a.app.UpsertOwnerPlan(r.Context(), request)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entitlement": ownerPlanEntitlementResponseFrom(result.Entitlement),
	})
}

func (a *API) handleGetOwnerPlanQuota(w http.ResponseWriter, r *http.Request) {
	quota, err := a.app.GetOwnerPlanQuota(r.Context(), r.URL.Query().Get("owner_account_id"))
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ownerPlanQuotaResponseFrom(quota))
}

func (a *API) handleSendUnsupported(w http.ResponseWriter, _ *http.Request) {
	writeAPIError(w, http.StatusNotImplemented, unsupportedSendCode, unsupportedSendMessage, "")
}

func (a *API) handleNotFound(w http.ResponseWriter, _ *http.Request) {
	writeAPIError(w, http.StatusNotFound, string(service.CodeNotFound), "not found", "")
}

func (a *API) decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	limited := http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	decoder := json.NewDecoder(limited)
	if err := decoder.Decode(dst); err != nil {
		a.writeDecodeError(w, err)
		return false
	}
	// Exactly one JSON value is allowed. Trailing whitespace ends in io.EOF.
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		a.writeDecodeError(w, err)
		return false
	}
	return true
}

// decodeJSONStrict is decodeJSON plus DisallowUnknownFields, used for the
// subscription-facing owner-plan endpoint so malformed/extra fields fail
// visibly instead of being silently ignored.
func (a *API) decodeJSONStrict(w http.ResponseWriter, r *http.Request, dst any) bool {
	limited := http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	decoder := json.NewDecoder(limited)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		a.writeDecodeError(w, err)
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		a.writeDecodeError(w, err)
		return false
	}
	return true
}

func (a *API) writeDecodeError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeAPIError(w, http.StatusRequestEntityTooLarge, string(service.CodeInvalidArgument), "request body too large", "")
		return
	}
	writeAPIError(w, http.StatusBadRequest, string(service.CodeInvalidArgument), "invalid JSON body", "")
}

func (a *API) writeServiceError(w http.ResponseWriter, err error) {
	var domainErr *service.Error
	if errors.As(err, &domainErr) {
		status := statusForCode(domainErr.Code)
		if domainErr.Code == service.CodeInternal || status == http.StatusInternalServerError {
			a.logger.Printf("mailbox: internal error: %v", err)
			writeAPIError(w, http.StatusInternalServerError, string(service.CodeInternal), "internal error", "")
			return
		}
		writeAPIError(w, status, string(domainErr.Code), domainErr.Message, domainErr.Field)
		return
	}
	a.logger.Printf("mailbox: internal error: %v", err)
	writeAPIError(w, http.StatusInternalServerError, string(service.CodeInternal), "internal error", "")
}

func statusForCode(code service.Code) int {
	switch code {
	case service.CodeInvalidArgument:
		return http.StatusBadRequest
	case service.CodeUnauthenticated:
		return http.StatusUnauthorized
	case service.CodeNotFound:
		return http.StatusNotFound
	case service.CodeAlreadyExists, service.CodeQuotaExceeded:
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

func (a *API) withInternalAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isInternalPath(r.URL.Path) && r.URL.Path != "/internal/inbound" {
			if r.URL.Path == "/internal/grants" || r.URL.Path == "/internal/owner-plan" {
				token := bearerToken(r.Header.Get("Authorization"))
				if a.grantToken == "" || token == "" || !secureEqualString(token, a.grantToken) {
					writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "missing or invalid grant token", "")
					return
				}
				// Grant and owner-plan routes never trust X-Mail-Owner-ID; the
				// owner or legacy Agent id comes from the validated JSON body.
				next.ServeHTTP(w, r)
				return
			}
			token := bearerToken(r.Header.Get("Authorization"))
			if a.internalToken == "" || token == "" || !secureEqualString(token, a.internalToken) {
				writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "missing or invalid internal token", "")
				return
			}
			if strings.HasPrefix(r.URL.Path, "/internal/organizations/") {
				// Organization-shared read routes are called by the BFF after it
				// has verified the requester's active organization membership.
				// They are not acting as the mailbox owner and do not require
				// X-Mail-Owner-ID.
				next.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == "/internal/owner-plan/quota" {
				// Owner-level quota is called by the BFF for the logged-in
				// human owner, not acting as a specific Agent: the internal
				// bearer token is sufficient and X-Mail-Owner-ID is not required.
				next.ServeHTTP(w, r)
				return
			}
			ownerID := strings.TrimSpace(r.Header.Get("X-Mail-Owner-ID"))
			if !service.ValidOwnerID(ownerID) {
				writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "invalid or missing X-Mail-Owner-ID", "")
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), ownerIDKey, ownerID))
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				a.logger.Printf("mailbox: panic serving %s %s", r.Method, r.URL.Path)
				writeAPIError(w, http.StatusInternalServerError, string(service.CodeInternal), "internal error", "")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func isInternalPath(path string) bool {
	return path == "/internal" || strings.HasPrefix(path, "/internal/")
}

func bearerToken(header string) string {
	scheme, token, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func mailboxResponseFrom(mailbox service.Mailbox) mailboxResponse {
	return mailboxResponse{
		ID:        mailbox.ID.String(),
		Address:   mailbox.Address,
		Prefix:    mailbox.Prefix,
		Domain:    mailbox.Domain,
		IsPrimary: mailbox.IsPrimary,
		OrgID:     mailbox.OrgID,
		Status:    mailbox.Status,
		CreatedAt: formatTime(mailbox.CreatedAt),
	}
}

func inboxResponseFrom(page service.InboxPage) inboxResponse {
	messages := make([]inboxMessageResponse, 0, len(page.Messages))
	for _, message := range page.Messages {
		messages = append(messages, inboxMessageResponse{
			ID:             service.ExternalMessageID(message.ID),
			From:           message.FromAddress,
			FromName:       message.FromName,
			To:             nonNilStrings(message.To),
			Subject:        message.Subject,
			Snippet:        message.Snippet,
			ReceivedAt:     formatTime(message.ReceivedAt),
			IsRead:         message.ReadAt != nil,
			HasAttachments: message.HasAttachments,
		})
	}
	return inboxResponse{Messages: messages, NextCursor: page.NextCursor}
}

func messageResponseFrom(message service.Message) messageResponse {
	attachments := message.Attachments
	if attachments == nil {
		attachments = []service.Attachment{}
	}
	return messageResponse{
		ID:          service.ExternalMessageID(message.ID),
		From:        message.FromAddress,
		FromName:    message.FromName,
		To:          nonNilStrings(message.To),
		Cc:          nonNilStrings(message.Cc),
		Subject:     message.Subject,
		TextBody:    message.TextBody,
		HTMLBody:    message.HTMLBody,
		ReceivedAt:  formatTime(message.ReceivedAt),
		IsRead:      message.ReadAt != nil,
		Attachments: attachments,
	}
}

func quotaResponseFrom(quota service.Quota) quotaResponse {
	grants := make([]quotaGrantResponse, 0, len(quota.Grants))
	for _, grant := range quota.Grants {
		grants = append(grants, quotaGrantResponse{
			GrantID:   grant.GrantID.String(),
			Quantity:  grant.Quantity,
			StartsAt:  formatTime(grant.StartsAt),
			ExpiresAt: formatTime(grant.ExpiresAt),
			Status:    grant.Status,
		})
	}
	return quotaResponse{
		BaseQuantity:       quota.BaseQuantity,
		PurchasedQuantity:  quota.PurchasedQuantity,
		UsedQuantity:       quota.UsedQuantity,
		AvailableQuantity:  quota.AvailableQuantity,
		ClaimCapacity:      quota.ClaimCapacity,
		ServiceCapacity:    quota.ServiceCapacity,
		OverQuota:          quota.OverQuota,
		Grants:             grants,
		OwnerPlanQuantity:  quota.OwnerPlanQuantity,
		OwnerPlanAllocated: quota.OwnerPlanAllocated,
	}
}

func ownerPlanEntitlementResponseFrom(entitlement service.OwnerPlanEntitlementView) ownerPlanEntitlementResponse {
	return ownerPlanEntitlementResponse{
		OwnerAccountID: entitlement.OwnerAccountID,
		SubscriptionID: entitlement.SubscriptionID,
		MailboxSeats:   entitlement.MailboxSeats,
		Status:         entitlement.Status,
		StartsAt:       formatTime(entitlement.StartsAt),
		ExpiresAt:      formatTime(entitlement.ExpiresAt),
		IdempotencyKey: entitlement.IdempotencyKey,
		UpdatedAt:      formatTime(entitlement.UpdatedAt),
	}
}

func ownerPlanQuotaResponseFrom(quota service.OwnerPlanQuota) ownerPlanQuotaResponse {
	expiresAt := ""
	if !quota.PlanExpiresAt.IsZero() {
		expiresAt = formatTime(quota.PlanExpiresAt)
	}
	return ownerPlanQuotaResponse{
		OwnerAccountID: quota.OwnerAccountID,
		Plan: ownerPlanStatusResponse{
			Seats:     quota.PlanSeats,
			Status:    quota.PlanStatus,
			ExpiresAt: expiresAt,
		},
		Quota: ownerQuotaSummaryResponse{
			BaseQuantity:      quota.BaseQuantity,
			PurchasedQuantity: quota.PurchasedQuantity,
			UsedQuantity:      quota.UsedQuantity,
			ServiceCapacity:   quota.ServiceCapacity,
			AvailableQuantity: quota.AvailableQuantity,
			OverQuota:         quota.OverQuota,
		},
	}
}

func grantResponseFrom(grant service.QuotaGrant) grantResponse {
	return grantResponse{
		GrantID:        grant.GrantID.String(),
		OwnerAccountID: grant.OwnerAccountID,
		Quantity:       grant.Quantity,
		Source:         grant.Source,
		OrderID:        grant.OrderID,
		OrderLineID:    grant.OrderLineID,
		BuyerAccountID: grant.BuyerAccountID,
		StartsAt:       formatTime(grant.StartsAt),
		ExpiresAt:      formatTime(grant.ExpiresAt),
		Status:         grant.Status,
		Reason:         grant.Reason,
		IdempotencyKey: grant.IdempotencyKey,
		CreatedAt:      formatTime(grant.CreatedAt),
	}
}

type mailboxResponse struct {
	ID        string `json:"id"`
	Address   string `json:"address"`
	Prefix    string `json:"prefix"`
	Domain    string `json:"domain"`
	IsPrimary bool   `json:"is_primary"`
	OrgID     string `json:"org_id,omitempty"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

type quotaGrantResponse struct {
	GrantID   string `json:"grant_id"`
	Quantity  int    `json:"quantity"`
	StartsAt  string `json:"starts_at"`
	ExpiresAt string `json:"expires_at"`
	Status    string `json:"status"`
}

type quotaResponse struct {
	BaseQuantity       int                  `json:"base_quantity"`
	PurchasedQuantity  int                  `json:"purchased_quantity"`
	UsedQuantity       int                  `json:"used_quantity"`
	AvailableQuantity  int                  `json:"available_quantity"`
	ClaimCapacity      int                  `json:"claim_capacity"`
	ServiceCapacity    int                  `json:"service_capacity"`
	OverQuota          int                  `json:"over_quota"`
	Grants             []quotaGrantResponse `json:"grants"`
	OwnerPlanQuantity  int                  `json:"owner_plan_quantity"`
	OwnerPlanAllocated int                  `json:"owner_plan_allocated"`
}

type ownerPlanEntitlementResponse struct {
	OwnerAccountID string `json:"owner_account_id"`
	SubscriptionID string `json:"subscription_id"`
	MailboxSeats   int    `json:"mailbox_seats"`
	Status         string `json:"status"`
	StartsAt       string `json:"starts_at"`
	ExpiresAt      string `json:"expires_at"`
	IdempotencyKey string `json:"idempotency_key"`
	UpdatedAt      string `json:"updated_at"`
}

type ownerPlanStatusResponse struct {
	Seats     int    `json:"seats"`
	Status    string `json:"status"`
	ExpiresAt string `json:"expires_at"`
}

type ownerQuotaSummaryResponse struct {
	BaseQuantity      int `json:"base_quantity"`
	PurchasedQuantity int `json:"purchased_quantity"`
	UsedQuantity      int `json:"used_quantity"`
	ServiceCapacity   int `json:"service_capacity"`
	AvailableQuantity int `json:"available_quantity"`
	OverQuota         int `json:"over_quota"`
}

type ownerPlanQuotaResponse struct {
	OwnerAccountID string                    `json:"owner_account_id"`
	Plan           ownerPlanStatusResponse   `json:"plan"`
	Quota          ownerQuotaSummaryResponse `json:"quota"`
}

type grantResponse struct {
	GrantID        string `json:"grant_id"`
	OwnerAccountID string `json:"owner_account_id"`
	Quantity       int    `json:"quantity"`
	Source         string `json:"source"`
	OrderID        string `json:"order_id"`
	OrderLineID    string `json:"order_line_id"`
	BuyerAccountID string `json:"buyer_account_id,omitempty"`
	StartsAt       string `json:"starts_at"`
	ExpiresAt      string `json:"expires_at"`
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
	IdempotencyKey string `json:"idempotency_key"`
	CreatedAt      string `json:"created_at"`
}

type inboxMessageResponse struct {
	ID             string   `json:"id"`
	From           string   `json:"from"`
	FromName       string   `json:"from_name"`
	To             []string `json:"to"`
	Subject        string   `json:"subject"`
	Snippet        string   `json:"snippet"`
	ReceivedAt     string   `json:"received_at"`
	IsRead         bool     `json:"is_read"`
	HasAttachments bool     `json:"has_attachments"`
}

type inboxResponse struct {
	Messages   []inboxMessageResponse `json:"messages"`
	NextCursor string                 `json:"next_cursor"`
}

type messageResponse struct {
	ID          string               `json:"id"`
	From        string               `json:"from"`
	FromName    string               `json:"from_name"`
	To          []string             `json:"to"`
	Cc          []string             `json:"cc"`
	Subject     string               `json:"subject"`
	TextBody    string               `json:"text_body"`
	HTMLBody    string               `json:"html_body"`
	ReceivedAt  string               `json:"received_at"`
	IsRead      bool                 `json:"is_read"`
	Attachments []service.Attachment `json:"attachments"`
}
