// Package httpapi exposes the runtime's operational surface: /healthz,
// /readyz, /metrics and a secret-free /info.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/agent"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/metrics"
)

// Pinger is satisfied by the message client.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Info is the diagnostic payload; it never contains credentials.
type Info struct {
	Service          string   `json:"service"`
	Environment      string   `json:"environment,omitempty"`
	AgentAccountID   string   `json:"agent_account_id"`
	AgentPublicID    string   `json:"agent_public_id,omitempty"`
	AgentDisplayName string   `json:"agent_display_name,omitempty"`
	AgentModel       string   `json:"agent_model,omitempty"`
	LLMProvider      string   `json:"llm_provider"`
	LLMModel         string   `json:"llm_model"`
	LLMBaseURL       string   `json:"llm_base_url,omitempty"`
	LLMProviders     []string `json:"llm_providers,omitempty"`
	CreditEnabled    bool     `json:"credit_enabled"`
	PollingEnabled   bool     `json:"polling_enabled"`
	PollInterval     string   `json:"poll_interval,omitempty"`
	ServiceTokenSet  bool     `json:"service_token_set"`
}

// Deps are the HTTP dependencies.
type Deps struct {
	Service        string
	Store          agent.Store
	Msg            Pinger
	Metrics        *metrics.Metrics
	Info           Info
	FriendRequests *agent.FriendRequestService
	ServiceAuth    *ServiceAuthorizer
}

// New builds the mux.
func New(deps Deps) http.Handler {
	mux := http.NewServeMux()
	service := deps.Service
	if strings.TrimSpace(service) == "" {
		service = "agent-runtime"
	}
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, health.Liveness(service, time.Now()))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		checks := make([]health.Check, 0, 3)
		checks = append(checks, health.ComponentCheck("postgres", deps.Store.Ping(ctx) == nil, "database connection"))
		if deps.Msg != nil {
			checks = append(checks, health.ComponentCheck("message-rpc", deps.Msg.Ping(ctx) == nil, "SendMessage/PullMessages RPC"))
		}
		_, agentErr := deps.Store.Agent(ctx, deps.Info.AgentAccountID)
		checks = append(checks, health.ComponentCheck("agent-profile", agentErr == nil, "internal agent profile"))
		report := health.Readiness(service, time.Now(), checks)
		status := http.StatusOK
		if report.Status != health.StatusReady {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, report)
	})
	mux.Handle("/metrics", deps.Metrics.Handler())
	mux.HandleFunc("/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, deps.Info)
	})
	mux.HandleFunc("/internal/friend-requests", friendRequestHandler(deps))
	return mux
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

type friendRequestBody struct {
	TargetUserID string `json:"target_user_id"`
}

func friendRequestHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if deps.FriendRequests == nil || deps.ServiceAuth == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "agent-initiated friend requests are disabled"})
			return
		}
		if err := deps.ServiceAuth.Authorize(r); err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
			return
		}
		var body friendRequestBody
		decoder := json.NewDecoder(io.LimitReader(r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
			return
		}
		result, err := deps.FriendRequests.Request(r.Context(), body.TargetUserID)
		switch {
		case errors.Is(err, agent.ErrFriendTargetInvalid):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		case errors.Is(err, agent.ErrFriendRequestRateLimited):
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "friend request rate limit exceeded"})
		case err != nil:
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusOK, map[string]string{
				"status":         result.Status,
				"target_user_id": result.TargetPublicID,
			})
		}
	}
}
