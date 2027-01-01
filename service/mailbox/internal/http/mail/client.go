package mail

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
	// maxUpstreamResponseBytes leaves headroom for a full HTML message plus its
	// attachment metadata while still bounding what one browser request can pull
	// into the gateway.
	maxUpstreamResponseBytes = 8 << 20
	mailboxRequestTimeout    = 8 * time.Second
	mailpayRequestTimeout    = 8 * time.Second
	// Creating an order may synchronously call the payment provider to create a
	// checkout session, so it gets a longer budget than the read endpoints.
	mailpayOrderTimeout = 15 * time.Second
)

// upstreamClient is the shared transport for the two internal HTTP APIs. The
// bearer token is only ever placed on the outbound request header.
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

func (c *upstreamClient) do(
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	ownerID string,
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
	if ownerID != "" {
		req.Header.Set("X-Mail-Owner-ID", ownerID)
	}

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
