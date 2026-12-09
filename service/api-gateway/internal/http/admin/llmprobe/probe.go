// Package llmprobe performs a read-only, admin-triggered model discovery call
// against an OpenAI-compatible provider.
//
// Security contract:
//   - the API key is used only in the outbound Authorization header; it is never
//     logged, persisted, or included in an error/response;
//   - upstream response bodies are never echoed: only a bounded model id list
//     and a status-derived error are returned;
//   - base URLs must be absolute https URLs and may not point at loopback or
//     private/link-local IP literals (basic SSRF guard).
package llmprobe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the DeepSeek OpenAI-compatible endpoint.
	DefaultBaseURL = "https://api.deepseek.com"
	// DefaultModel is the model selected when the provider advertises it.
	DefaultModel = "deepseek-chat"
	maxResponse  = 1 << 20
)

// ErrInvalidBaseURL is returned before any network call.
var ErrInvalidBaseURL = errors.New("invalid base URL")

// StatusError is a non-2xx upstream response. It deliberately carries only the
// status code: upstream bodies may contain request echoes and are not surfaced.
type StatusError struct {
	StatusCode int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("model list request failed with HTTP %d", e.StatusCode)
}

// Result is the parsed /models response.
type Result struct {
	Models       []string
	DefaultModel string
	BaseURL      string
}

// Prober lists models for a provider credential.
type Prober interface {
	ListModels(ctx context.Context, baseURL, apiKey string) (Result, error)
}

// HTTPProber is the default HTTP implementation.
type HTTPProber struct {
	Client *http.Client
}

// NewHTTP builds a prober with a bounded timeout. The timeout is intentionally
// short: an Admin UI request should fail visibly rather than hang.
func NewHTTP() *HTTPProber {
	return &HTTPProber{Client: &http.Client{Timeout: 10 * time.Second}}
}

// ListModels calls GET {baseURL}/models with the supplied bearer token.
func (p *HTTPProber) ListModels(ctx context.Context, baseURL, apiKey string) (Result, error) {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if strings.TrimSpace(apiKey) == "" {
		return Result{}, errors.New("api key is required")
	}
	endpoint, err := modelsEndpoint(baseURL)
	if err != nil {
		return Result{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Result{}, fmt.Errorf("build model list request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+apiKey)
	request.Header.Set("Accept", "application/json")
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	response, err := client.Do(request)
	if err != nil {
		return Result{}, fmt.Errorf("model list request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return Result{}, &StatusError{StatusCode: response.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil {
		return Result{}, fmt.Errorf("read model list response: %w", err)
	}
	if len(body) > maxResponse {
		return Result{}, errors.New("model list response is too large")
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Result{}, errors.New("model list response is not valid JSON")
	}
	seen := make(map[string]struct{}, len(payload.Data))
	models := make([]string, 0, len(payload.Data))
	for _, item := range payload.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		models = append(models, id)
	}
	if len(models) == 0 {
		return Result{}, errors.New("provider returned no models")
	}
	sort.Strings(models)
	defaultModel := models[0]
	for _, id := range models {
		if id == DefaultModel {
			defaultModel = DefaultModel
			break
		}
	}
	return Result{Models: models, DefaultModel: defaultModel, BaseURL: baseURL}, nil
}

// modelsEndpoint validates the admin-supplied base URL and appends /models.
func modelsEndpoint(baseURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return "", ErrInvalidBaseURL
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "", ErrInvalidBaseURL
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
			return "", ErrInvalidBaseURL
		}
	}
	path := strings.TrimRight(parsed.Path, "/")
	parsed.Path = path + "/models"
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}
