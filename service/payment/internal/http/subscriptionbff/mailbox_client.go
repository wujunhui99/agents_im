package subscriptionbff

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// MailboxQuotaClient calls the mailbox service's owner-plan quota endpoint.
type MailboxQuotaClient struct {
	upstream *upstreamClient
}

func NewMailboxQuotaClient(baseURL, token string) *MailboxQuotaClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultMailboxURL
	}
	return &MailboxQuotaClient{
		upstream: newUpstreamClient(
			baseURL,
			token,
			"mailbox service is not configured",
			"mailbox service is unavailable",
		),
	}
}

// MailboxOwnerPlan is the owner-level paid plan entitlement projection.
type MailboxOwnerPlan struct {
	Seats     int     `json:"seats"`
	Status    string  `json:"status"`
	ExpiresAt *string `json:"expires_at"`
}

// MailboxQuota is the owner-level mailbox quota projection.
type MailboxQuota struct {
	BaseQuantity      int             `json:"base_quantity"`
	PurchasedQuantity int             `json:"purchased_quantity"`
	UsedQuantity      int             `json:"used_quantity"`
	ServiceCapacity   int             `json:"service_capacity"`
	AvailableQuantity int             `json:"available_quantity"`
	OverQuota         json.RawMessage `json:"over_quota"`
}

// OwnerPlanQuota is the response of GET /internal/owner-plan/quota.
type OwnerPlanQuota struct {
	OwnerAccountID string            `json:"owner_account_id"`
	Plan           *MailboxOwnerPlan `json:"plan"`
	Quota          *MailboxQuota     `json:"quota"`
}

// OwnerPlanQuota fetches the authenticated owner's mailbox plan quota. The
// mailbox service derives it from the owner plan entitlement; a missing quota
// object is surfaced as unavailable rather than zero usage.
func (c *MailboxQuotaClient) OwnerPlanQuota(ctx context.Context, ownerAccountID string) (*OwnerPlanQuota, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	query := url.Values{}
	query.Set("owner_account_id", ownerAccountID)
	var out OwnerPlanQuota
	if err := c.upstream.doJSON(ctx, http.MethodGet, "/internal/owner-plan/quota", query, nil, &out, subscriptionRequestTimeout); err != nil {
		return nil, err
	}
	if out.Quota == nil {
		return nil, newUpstreamUnavailable("mailbox service returned an invalid response")
	}
	return &out, nil
}
