package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
)

type internalErrorEnvelope struct {
	Error internalErrorBody `json:"error"`
}

type internalErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeInternalError(w http.ResponseWriter, status int, code, message string) {
	writeOAuthJSON(w, status, internalErrorEnvelope{Error: internalErrorBody{Code: code, Message: message}})
}

// requireInternalToken enforces the distinct IDENTITY_INTERNAL_TOKEN bearer
// secret on the internal entitlement API. An unconfigured token fails visibly
// (503) instead of accepting requests or faking success.
func (s *Server) requireInternalToken(w http.ResponseWriter, r *http.Request) bool {
	expected := strings.TrimSpace(s.cfg.IdentityInternalToken)
	if expected == "" {
		writeInternalError(w, http.StatusServiceUnavailable, "internal_endpoint_unconfigured", "identity internal token is not configured")
		return false
	}
	parts := strings.Fields(strings.TrimSpace(r.Header.Get("Authorization")))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") ||
		subtle.ConstantTimeCompare([]byte(parts[1]), []byte(expected)) != 1 {
		writeInternalError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token")
		return false
	}
	return true
}

type agentEntitlementRequest struct {
	OwnerAccountID string `json:"owner_account_id"`
	SubscriptionID string `json:"subscription_id"`
	AgentSeats     *int   `json:"agent_seats"`
	Status         string `json:"status"`
	StartsAt       string `json:"starts_at"`
	ExpiresAt      string `json:"expires_at"`
	IdempotencyKey string `json:"idempotency_key"`
}

type agentEntitlementView struct {
	OwnerAccountID string `json:"owner_account_id"`
	SubscriptionID string `json:"subscription_id"`
	AgentSeats     int    `json:"agent_seats"`
	Status         string `json:"status"`
	StartsAt       string `json:"starts_at"`
	ExpiresAt      string `json:"expires_at"`
	IdempotencyKey string `json:"idempotency_key"`
	UpdatedAt      string `json:"updated_at"`
}

type agentEntitlementResponse struct {
	Entitlement         *agentEntitlementView `json:"entitlement"`
	EffectiveAgentLimit int                   `json:"effective_agent_limit"`
	SuspendedAgents     []string              `json:"suspended_agents"`
}

func agentEntitlementResponseFrom(result *store.AgentEntitlementResult) agentEntitlementResponse {
	response := agentEntitlementResponse{
		EffectiveAgentLimit: result.EffectiveAgentLimit,
		SuspendedAgents:     result.SuspendedAgents,
	}
	if response.SuspendedAgents == nil {
		response.SuspendedAgents = []string{}
	}
	if result.Entitlement != nil {
		response.Entitlement = &agentEntitlementView{
			OwnerAccountID: result.OwnerPublicID,
			SubscriptionID: result.Entitlement.SubscriptionID,
			AgentSeats:     result.Entitlement.AgentSeats,
			Status:         result.Entitlement.Status,
			StartsAt:       result.Entitlement.StartsAt.UTC().Format(time.RFC3339),
			ExpiresAt:      result.Entitlement.ExpiresAt.UTC().Format(time.RFC3339),
			IdempotencyKey: result.Entitlement.IdempotencyKey,
			UpdatedAt:      result.Entitlement.UpdatedAt.UTC().Format(time.RFC3339),
		}
	}
	return response
}

func validOwnerPublicID(raw string) (string, bool) {
	id := strings.TrimSpace(raw)
	if id == "" || len(id) > 128 || !strings.HasPrefix(id, "hum_") || len(id) <= len("hum_") {
		return "", false
	}
	if strings.IndexFunc(id, unicode.IsSpace) >= 0 {
		return "", false
	}
	return id, true
}

func validateAgentEntitlementRequest(req agentEntitlementRequest) (store.AgentEntitlementInput, string) {
	ownerPublicID, ok := validOwnerPublicID(req.OwnerAccountID)
	if !ok {
		return store.AgentEntitlementInput{}, "owner_account_id must be a hum_ public id"
	}
	subscriptionID := strings.TrimSpace(req.SubscriptionID)
	if subscriptionID == "" || len([]rune(subscriptionID)) > 255 {
		return store.AgentEntitlementInput{}, "subscription_id is required and must be 255 characters or fewer"
	}
	if req.AgentSeats == nil {
		return store.AgentEntitlementInput{}, "agent_seats is required"
	}
	if *req.AgentSeats < store.MinAgentSeats || *req.AgentSeats > store.MaxAgentSeats {
		return store.AgentEntitlementInput{}, "agent_seats must be between 0 and 10000"
	}
	status := strings.TrimSpace(req.Status)
	if status != store.AgentEntitlementStatusActive && status != store.AgentEntitlementStatusRevoked {
		return store.AgentEntitlementInput{}, "status must be active or revoked"
	}
	startsRaw := strings.TrimSpace(req.StartsAt)
	if startsRaw == "" {
		return store.AgentEntitlementInput{}, "starts_at is required"
	}
	startsAt, err := time.Parse(time.RFC3339, startsRaw)
	if err != nil {
		return store.AgentEntitlementInput{}, "starts_at must be RFC3339"
	}
	expiresRaw := strings.TrimSpace(req.ExpiresAt)
	if expiresRaw == "" {
		return store.AgentEntitlementInput{}, "expires_at is required"
	}
	expiresAt, err := time.Parse(time.RFC3339, expiresRaw)
	if err != nil {
		return store.AgentEntitlementInput{}, "expires_at must be RFC3339"
	}
	if !expiresAt.After(startsAt) {
		return store.AgentEntitlementInput{}, "expires_at must be after starts_at"
	}
	idempotencyKey := strings.TrimSpace(req.IdempotencyKey)
	if idempotencyKey == "" || len([]rune(idempotencyKey)) > 255 {
		return store.AgentEntitlementInput{}, "idempotency_key is required and must be 255 characters or fewer"
	}
	return store.AgentEntitlementInput{
		OwnerPublicID:  ownerPublicID,
		SubscriptionID: subscriptionID,
		AgentSeats:     *req.AgentSeats,
		Status:         status,
		StartsAt:       startsAt.UTC(),
		ExpiresAt:      expiresAt.UTC(),
		IdempotencyKey: idempotencyKey,
	}, ""
}

// handleInternalPutAgentEntitlement implements POST /internal/entitlements/agents
// (subscription -> identity grant sync + suspension reconciliation).
func (s *Server) handleInternalPutAgentEntitlement(w http.ResponseWriter, r *http.Request) {
	if !s.requireInternalToken(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var req agentEntitlementRequest
	if err := decoder.Decode(&req); err != nil {
		writeInternalError(w, http.StatusBadRequest, "invalid_request", "request body must be a JSON object with only the documented fields")
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeInternalError(w, http.StatusBadRequest, "invalid_request", "request body must contain a single JSON object")
		return
	}
	input, message := validateAgentEntitlementRequest(req)
	if message != "" {
		writeInternalError(w, http.StatusBadRequest, "invalid_request", message)
		return
	}
	result, err := s.store.UpsertAgentOwnerEntitlementAndReconcile(r.Context(), input, s.cfg.AgentOwnerFreeQuota, s.now().UTC())
	if err != nil {
		s.writeInternalStoreError(w, "sync agent entitlement", err)
		return
	}
	writeOAuthJSON(w, http.StatusOK, agentEntitlementResponseFrom(result))
}

// handleInternalGetAgentEntitlement implements GET /internal/entitlements/agents
// for verification (read-only).
func (s *Server) handleInternalGetAgentEntitlement(w http.ResponseWriter, r *http.Request) {
	if !s.requireInternalToken(w, r) {
		return
	}
	ownerPublicID, ok := validOwnerPublicID(r.URL.Query().Get("owner_account_id"))
	if !ok {
		writeInternalError(w, http.StatusBadRequest, "invalid_request", "owner_account_id must be a hum_ public id")
		return
	}
	result, err := s.store.FindAgentOwnerEntitlement(r.Context(), ownerPublicID, s.cfg.AgentOwnerFreeQuota, s.now().UTC())
	if err != nil {
		s.writeInternalStoreError(w, "read agent entitlement", err)
		return
	}
	writeOAuthJSON(w, http.StatusOK, agentEntitlementResponseFrom(result))
}

func (s *Server) writeInternalStoreError(w http.ResponseWriter, action string, err error) {
	switch {
	case errors.Is(err, store.ErrOwnerNotFound):
		writeInternalError(w, http.StatusNotFound, "owner_not_found", "owner account was not found")
	case errors.Is(err, store.ErrIdempotencyConflict):
		writeInternalError(w, http.StatusConflict, "idempotency_conflict", "idempotency_key is already bound to another owner")
	default:
		s.logger.Printf("oauth: %s: %v", action, err)
		writeInternalError(w, http.StatusInternalServerError, "internal_error", "the authorization server failed to process the request")
	}
}
