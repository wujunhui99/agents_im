package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/rest"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/credit/internal/credit"
)

// CreditService is the subset of credit.Service the HTTP layer needs. It is an
// interface so handler tests can run without PostgreSQL.
type CreditService interface {
	Grant(ctx context.Context, in credit.GrantInput) (credit.GrantResult, error)
	Revoke(ctx context.Context, in credit.RevokeInput) (credit.RevokeResult, error)
	Spend(ctx context.Context, in credit.SpendInput) (credit.SpendResult, error)
	ForceExpire(ctx context.Context, in credit.ForceExpireInput) (credit.ForceExpireResult, error)
	Balance(ctx context.Context, in credit.BalanceInput) (credit.BalanceResult, error)
	Ledger(ctx context.Context, in credit.LedgerInput) (credit.LedgerPage, error)
	Reconcile(ctx context.Context, in credit.ReconcileInput) (credit.ReconcileResult, error)
	Ping(ctx context.Context) error
}

// Handler exposes the credit HTTP API.
type Handler struct {
	service CreditService
	auth    *Authenticator
}

// NewHandler wires the service and auth middleware.
func NewHandler(service CreditService, auth *Authenticator) *Handler {
	return &Handler{service: service, auth: auth}
}

// creditRoutes is the credit HTTP surface. Public business endpoints live under
// /c/credit/* to match the gateway route table and the other domain services;
// admin and health endpoints stay unprefixed for in-cluster callers.
func creditRoutes(handler *Handler) []rest.Route {
	return []rest.Route{
		{Method: http.MethodGet, Path: "/healthz", Handler: handler.Healthz()},
		{Method: http.MethodPost, Path: "/admin/credit/grant", Handler: handler.AdminGrant()},
		{Method: http.MethodPost, Path: "/admin/credit/revoke", Handler: handler.AdminRevoke()},
		{Method: http.MethodPost, Path: "/admin/credit/expire", Handler: handler.AdminForceExpire()},
		{Method: http.MethodPost, Path: "/admin/credit/reconcile", Handler: handler.AdminReconcile()},
		{Method: http.MethodPost, Path: "/c/credit/spend", Handler: handler.Spend()},
		{Method: http.MethodGet, Path: "/c/credit/balance", Handler: handler.Balance()},
		{Method: http.MethodGet, Path: "/c/credit/ledger", Handler: handler.Ledger()},
	}
}

// Register attaches all credit routes to the go-zero REST server.
func Register(server *rest.Server, handler *Handler) {
	server.AddRoutes(creditRoutes(handler))
}

type grantRequest struct {
	OwnerType      string `json:"owner_type"`
	OwnerID        string `json:"owner_id"`
	Amount         string `json:"amount"`
	GrantKind      string `json:"grant_kind"`
	ExpiresInDays  int    `json:"expires_in_days"`
	ExpiresAt      string `json:"expires_at"`
	Currency       string `json:"currency"`
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

type revokeRequest struct {
	OwnerType      string `json:"owner_type"`
	OwnerID        string `json:"owner_id"`
	Amount         string `json:"amount"`
	Currency       string `json:"currency"`
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

type forceExpireRequest struct {
	OwnerType      string `json:"owner_type"`
	OwnerID        string `json:"owner_id"`
	Currency       string `json:"currency"`
	GrantID        string `json:"grant_id"`
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

type reconcileRequest struct {
	OwnerType string `json:"owner_type"`
	OwnerID   string `json:"owner_id"`
	Currency  string `json:"currency"`
}

type spendRequest struct {
	OwnerType string `json:"owner_type"`
	OwnerID   string `json:"owner_id"`
	Amount    string `json:"amount"`
	Currency  string `json:"currency"`
	BizType   string `json:"biz_type"`
	BizID     string `json:"biz_id"`
	Reason    string `json:"reason"`
}

// Healthz reports service + database health. It is unauthenticated.
func (h *Handler) Healthz() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := h.service.Ping(ctx); err != nil {
			writeError(w, r, apperror.ServiceUnavailable("database unavailable"))
			return
		}
		writeOK(w, map[string]string{"status": "ok"})
	}
}

// AdminGrant implements POST /admin/credit/grant.
func (h *Handler) AdminGrant() http.HandlerFunc {
	return h.auth.Admin(func(w http.ResponseWriter, r *http.Request) {
		var req grantRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, r, err)
			return
		}
		var expiresAt *time.Time
		if strings.TrimSpace(req.ExpiresAt) != "" {
			parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(req.ExpiresAt))
			if err != nil {
				writeError(w, r, apperror.InvalidArgument("expires_at must be RFC3339"))
				return
			}
			expiresAt = &parsed
		}
		result, err := h.service.Grant(r.Context(), credit.GrantInput{
			OwnerType:      req.OwnerType,
			OwnerID:        req.OwnerID,
			Currency:       req.Currency,
			Amount:         req.Amount,
			GrantKind:      req.GrantKind,
			ExpiresInDays:  req.ExpiresInDays,
			ExpiresAt:      expiresAt,
			Reason:         req.Reason,
			IdempotencyKey: req.IdempotencyKey,
			OperatorID:     OperatorID(r, "admin"),
		})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeOK(w, result)
	})
}

// AdminRevoke implements POST /admin/credit/revoke.
func (h *Handler) AdminRevoke() http.HandlerFunc {
	return h.auth.Admin(func(w http.ResponseWriter, r *http.Request) {
		var req revokeRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, r, err)
			return
		}
		result, err := h.service.Revoke(r.Context(), credit.RevokeInput{
			OwnerType:      req.OwnerType,
			OwnerID:        req.OwnerID,
			Currency:       req.Currency,
			Amount:         req.Amount,
			Reason:         req.Reason,
			IdempotencyKey: req.IdempotencyKey,
			OperatorID:     OperatorID(r, "admin"),
		})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeOK(w, result)
	})
}

// AdminForceExpire implements POST /admin/credit/expire.
func (h *Handler) AdminForceExpire() http.HandlerFunc {
	return h.auth.Admin(func(w http.ResponseWriter, r *http.Request) {
		var req forceExpireRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, r, err)
			return
		}
		result, err := h.service.ForceExpire(r.Context(), credit.ForceExpireInput{
			OwnerType:      req.OwnerType,
			OwnerID:        req.OwnerID,
			Currency:       req.Currency,
			GrantID:        req.GrantID,
			Reason:         req.Reason,
			IdempotencyKey: req.IdempotencyKey,
			OperatorID:     OperatorID(r, "admin"),
		})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeOK(w, result)
	})
}

// AdminReconcile implements POST /admin/credit/reconcile (read-only).
func (h *Handler) AdminReconcile() http.HandlerFunc {
	return h.auth.Admin(func(w http.ResponseWriter, r *http.Request) {
		var req reconcileRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, r, err)
			return
		}
		result, err := h.service.Reconcile(r.Context(), credit.ReconcileInput{
			OwnerType: req.OwnerType,
			OwnerID:   req.OwnerID,
			Currency:  req.Currency,
		})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeOK(w, result)
	})
}

// Spend implements POST /c/credit/spend.
func (h *Handler) Spend() http.HandlerFunc {
	return h.auth.Business(func(w http.ResponseWriter, r *http.Request) {
		var req spendRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, r, err)
			return
		}
		if err := h.auth.AuthorizeOwner(r.Context(), req.OwnerType, req.OwnerID); err != nil {
			writeError(w, r, err)
			return
		}
		result, err := h.service.Spend(r.Context(), credit.SpendInput{
			OwnerType:  req.OwnerType,
			OwnerID:    req.OwnerID,
			Currency:   req.Currency,
			Amount:     req.Amount,
			BizType:    req.BizType,
			BizID:      req.BizID,
			Reason:     req.Reason,
			OperatorID: OperatorID(r, "internal"),
		})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeOK(w, result)
	})
}

// Balance implements GET /c/credit/balance.
func (h *Handler) Balance() http.HandlerFunc {
	return h.auth.Business(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if err := h.auth.AuthorizeOwner(r.Context(), query.Get("owner_type"), query.Get("owner_id")); err != nil {
			writeError(w, r, err)
			return
		}
		result, err := h.service.Balance(r.Context(), credit.BalanceInput{
			OwnerType: query.Get("owner_type"),
			OwnerID:   query.Get("owner_id"),
			Currency:  query.Get("currency"),
		})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeOK(w, result)
	})
}

// Ledger implements GET /c/credit/ledger.
func (h *Handler) Ledger() http.HandlerFunc {
	return h.auth.Business(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if err := h.auth.AuthorizeOwner(r.Context(), query.Get("owner_type"), query.Get("owner_id")); err != nil {
			writeError(w, r, err)
			return
		}
		limit := 0
		if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil {
				writeError(w, r, apperror.InvalidArgument("limit must be an integer"))
				return
			}
			limit = parsed
		}
		var cursor *credit.LedgerCursor
		if raw := strings.TrimSpace(query.Get("cursor")); raw != "" {
			decoded, err := credit.DecodeLedgerCursor(raw)
			if err != nil {
				writeError(w, r, apperror.InvalidArgument("invalid cursor: "+err.Error()))
				return
			}
			cursor = &decoded
		}
		result, err := h.service.Ledger(r.Context(), credit.LedgerInput{
			OwnerType: query.Get("owner_type"),
			OwnerID:   query.Get("owner_id"),
			Currency:  query.Get("currency"),
			Limit:     limit,
			Cursor:    cursor,
		})
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeOK(w, result)
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return apperror.InvalidArgument("request body is required")
		}
		return apperror.InvalidArgument(fmt.Sprintf("invalid JSON body: %v", err))
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return apperror.InvalidArgument("request body must contain exactly one JSON object")
	}
	return nil
}
