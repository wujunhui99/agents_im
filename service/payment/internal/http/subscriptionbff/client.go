package subscriptionbff

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// maxUpstreamResponseBytes bounds what one browser request can pull into the
	// gateway from an internal service.
	maxUpstreamResponseBytes = 8 << 20
	// maxWebhookBodyBytes bounds the raw Creem webhook payload (1 MiB).
	maxWebhookBodyBytes        = 1 << 20
	subscriptionRequestTimeout = 10 * time.Second
	// Checkout/upgrade/portal calls may synchronously call the provider.
	subscriptionActionTimeout = 15 * time.Second
)

// upstreamClient is the shared transport for the internal subscription and
// mailbox HTTP APIs.
type upstreamClient struct {
	baseURL             string
	token               string
	unconfiguredMessage string
	unavailableMessage  string
	httpClient          *http.Client
}

func newUpstreamClient(baseURL, token, unconfiguredMessage, unavailableMessage string) *upstreamClient {
	return &upstreamClient{
		baseURL:             strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:               strings.TrimSpace(token),
		unconfiguredMessage: unconfiguredMessage,
		unavailableMessage:  unavailableMessage,
		httpClient: &http.Client{
			// Internal services never redirect; following one could forward the
			// Authorization header somewhere unintended.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// doJSON calls an authenticated internal JSON endpoint.
func (c *upstreamClient) doJSON(
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	input any,
	output any,
	timeout time.Duration,
) error {
	if c == nil || c.baseURL == "" || c.token == "" {
		message := "upstream service is not configured"
		if c != nil && c.unconfiguredMessage != "" {
			message = c.unconfiguredMessage
		}
		return newUpstreamUnavailable(message)
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	endpoint, err := url.Parse(c.baseURL)
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return newUpstreamUnavailable(c.unavailableMessage)
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path
	if len(query) > 0 {
		endpoint.RawQuery = query.Encode()
	}

	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return newUpstreamUnavailable(c.unavailableMessage)
		}
		body = bytes.NewReader(encoded)
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, endpoint.String(), body)
	if err != nil {
		return newUpstreamUnavailable(c.unavailableMessage)
	}
	req.Header.Set("Accept", "application/json")
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return newUpstreamUnavailable(c.unavailableMessage)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamResponseBytes+1))
	if err != nil {
		return newUpstreamUnavailable(c.unavailableMessage)
	}
	if len(raw) > maxUpstreamResponseBytes {
		return newUpstreamUnavailable(c.unavailableMessage)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return mapUpstreamHTTPError(resp.StatusCode, raw, c.unavailableMessage)
	}
	if output == nil {
		return nil
	}
	if err := json.Unmarshal(raw, output); err != nil {
		return newUpstreamUnavailable(c.unavailableMessage)
	}
	return nil
}

// doRaw forwards a raw body to an internal endpoint without an internal bearer
// token (the subscription webhook authenticates by its own signature) and
// returns the upstream status, raw response body and content type unchanged.
func (c *upstreamClient) doRaw(
	ctx context.Context,
	method string,
	path string,
	body []byte,
	headers http.Header,
	timeout time.Duration,
) (int, []byte, string, error) {
	if c == nil || c.baseURL == "" {
		message := "upstream service is not configured"
		if c != nil && c.unconfiguredMessage != "" {
			message = c.unconfiguredMessage
		}
		return 0, nil, "", newUpstreamUnavailable(message)
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	endpoint, err := url.Parse(c.baseURL)
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return 0, nil, "", newUpstreamUnavailable(c.unavailableMessage)
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return 0, nil, "", newUpstreamUnavailable(c.unavailableMessage)
	}
	for key, values := range headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, "", newUpstreamUnavailable(c.unavailableMessage)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamResponseBytes+1))
	if err != nil {
		return 0, nil, "", newUpstreamUnavailable(c.unavailableMessage)
	}
	if len(raw) > maxUpstreamResponseBytes {
		return 0, nil, "", newUpstreamUnavailable(c.unavailableMessage)
	}
	return resp.StatusCode, raw, resp.Header.Get("Content-Type"), nil
}
