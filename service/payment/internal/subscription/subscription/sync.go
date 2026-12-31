package subscription

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxSyncResponseBody = 1 << 20

// Syncer pushes one desired entitlement state to identity or mailbox.
type Syncer interface {
	Sync(ctx context.Context, target string, desired SyncDesired) error
}

// SyncError is a bounded sync failure (never includes tokens, bodies or PII).
type SyncError struct {
	Target string
	Reason string
}

func (e *SyncError) Error() string { return e.Reason }

// EntitlementClient calls the identity and mailbox internal entitlement APIs.
type EntitlementClient struct {
	identityURL   string
	identityToken string
	mailboxURL    string
	mailboxToken  string
	client        *http.Client
}

// NewEntitlementClient validates URLs/tokens and builds the internal API client.
func NewEntitlementClient(identityURL, identityToken, mailboxURL, mailboxGrantToken string, client *http.Client) (*EntitlementClient, error) {
	identity, err := validateInternalURL(identityURL)
	if err != nil {
		return nil, fmt.Errorf("IDENTITY_INTERNAL_URL is invalid: %w", err)
	}
	mailbox, err := validateInternalURL(mailboxURL)
	if err != nil {
		return nil, fmt.Errorf("MAILBOX_URL is invalid: %w", err)
	}
	if strings.TrimSpace(identityToken) == "" {
		return nil, errors.New("IDENTITY_INTERNAL_TOKEN is missing")
	}
	if strings.TrimSpace(mailboxGrantToken) == "" {
		return nil, errors.New("MAILBOX_GRANT_TOKEN is missing")
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &EntitlementClient{
		identityURL:   strings.TrimRight(identity, "/"),
		identityToken: strings.TrimSpace(identityToken),
		mailboxURL:    strings.TrimRight(mailbox, "/"),
		mailboxToken:  strings.TrimSpace(mailboxGrantToken),
		client:        client,
	}, nil
}

func validateInternalURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return "", errors.New("must be an absolute URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New("must use http or https")
	}
	if parsed.User != nil {
		return "", errors.New("must not contain credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("must not contain a query or fragment")
	}
	return parsed.String(), nil
}

type identityPayload struct {
	OwnerAccountID string `json:"owner_account_id"`
	SubscriptionID string `json:"subscription_id"`
	AgentSeats     int    `json:"agent_seats"`
	Status         string `json:"status"`
	StartsAt       string `json:"starts_at"`
	ExpiresAt      string `json:"expires_at"`
	IdempotencyKey string `json:"idempotency_key"`
}

type mailboxPayload struct {
	OwnerAccountID string `json:"owner_account_id"`
	SubscriptionID string `json:"subscription_id"`
	MailboxSeats   int    `json:"mailbox_seats"`
	Status         string `json:"status"`
	StartsAt       string `json:"starts_at"`
	ExpiresAt      string `json:"expires_at"`
	IdempotencyKey string `json:"idempotency_key"`
}

// Sync implements Syncer. A non-2xx response, malformed JSON, or a 2xx without
// a real entitlement object is a failure, never success.
func (c *EntitlementClient) Sync(ctx context.Context, target string, desired SyncDesired) error {
	if desired.IdempotencyKey == "" || desired.OwnerAccountID == "" || desired.SubscriptionID == "" {
		return &SyncError{Target: target, Reason: target + " sync request is incomplete"}
	}
	if desired.Status != EntitlementActive && desired.Status != EntitlementRevoked {
		return &SyncError{Target: target, Reason: target + " sync status is invalid"}
	}
	startsAt := desired.StartsAt.UTC().Truncate(time.Second).Format(time.RFC3339)
	expiresAt := desired.ExpiresAt.UTC().Truncate(time.Second).Format(time.RFC3339)
	var (
		endpoint string
		token    string
		body     any
	)
	switch target {
	case TargetIdentity:
		endpoint = c.identityURL + "/internal/entitlements/agents"
		token = c.identityToken
		body = identityPayload{
			OwnerAccountID: desired.OwnerAccountID,
			SubscriptionID: desired.SubscriptionID,
			AgentSeats:     desired.Seats,
			Status:         desired.Status,
			StartsAt:       startsAt,
			ExpiresAt:      expiresAt,
			IdempotencyKey: desired.IdempotencyKey,
		}
	case TargetMailbox:
		endpoint = c.mailboxURL + "/internal/owner-plan"
		token = c.mailboxToken
		body = mailboxPayload{
			OwnerAccountID: desired.OwnerAccountID,
			SubscriptionID: desired.SubscriptionID,
			MailboxSeats:   desired.Seats,
			Status:         desired.Status,
			StartsAt:       startsAt,
			ExpiresAt:      expiresAt,
			IdempotencyKey: desired.IdempotencyKey,
		}
	default:
		return &SyncError{Target: target, Reason: "unknown sync target"}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return &SyncError{Target: target, Reason: target + " sync request could not be encoded"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return &SyncError{Target: target, Reason: target + " sync request could not be built"}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return &SyncError{Target: target, Reason: target + " sync request failed"}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxSyncResponseBody))
	if err != nil {
		return &SyncError{Target: target, Reason: target + " sync response could not be read"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &SyncError{Target: target, Reason: fmt.Sprintf(target+" sync failed with HTTP %d", resp.StatusCode)}
	}
	var parsed struct {
		Entitlement json.RawMessage `json:"entitlement"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return &SyncError{Target: target, Reason: target + " sync response is not valid JSON"}
	}
	if len(parsed.Entitlement) == 0 || string(parsed.Entitlement) == "null" {
		return &SyncError{Target: target, Reason: target + " sync response is missing entitlement"}
	}
	return nil
}
