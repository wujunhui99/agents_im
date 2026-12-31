// Package legacyimport performs a read-only, idempotent import of the old
// Node BFF's topups.json and events.json into PostgreSQL when the UAT Go
// service starts with PAYMENT_IMPORT_LEGACY_DIR set.
//
// The JSON files are never written. The old PVC remains untouched for rollback;
// rows are inserted ON CONFLICT DO NOTHING so restarts are safe. Legacy dedupe
// keys (Waffo "eventType:eventId", Creem "creem:<eventId>") are preserved so
// webhook replays stay idempotent after cutover.
package legacyimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/topup/money"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/store"
)

type legacyTopup struct {
	ID                string            `json:"id"`
	Kind              string            `json:"kind"`
	Plan              string            `json:"plan"`
	BuyerIdentity     string            `json:"buyerIdentity"`
	BuyerEmail        string            `json:"buyerEmail"`
	AmountUSD         string            `json:"amountUsd"`
	CreditAmount      json.RawMessage   `json:"creditAmount"`
	Environment       string            `json:"environment"`
	Status            string            `json:"status"`
	CheckoutURL       string            `json:"checkoutUrl"`
	ExpiresAt         string            `json:"expiresAt"`
	OrderID           string            `json:"orderId"`
	PaymentID         string            `json:"paymentId"`
	Provider          string            `json:"provider"`
	ProviderSessionID string            `json:"providerSessionId"`
	ProviderMetadata  map[string]string `json:"providerMetadata"`
	CreatedAt         string            `json:"createdAt"`
	CompletedAt       string            `json:"completedAt"`
}

// Result is the import summary (never includes secrets).
type Result struct {
	TopupsInserted int
	TopupsSkipped  int
	EventsInserted int
}

// Run imports the two optional files. Missing files are a no-op.
func Run(ctx context.Context, repo *store.PostgresStore, dir string, pointsPerUSD int64, rate money.Rate, logger *slog.Logger) (Result, error) {
	if logger == nil {
		logger = slog.Default()
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return Result{}, nil
	}
	var result Result
	topupFile := filepath.Join(dir, "topups.json")
	if raw, err := os.ReadFile(topupFile); err == nil {
		var legacy []legacyTopup
		if err := json.Unmarshal(raw, &legacy); err != nil {
			return result, fmt.Errorf("legacy topups.json: %w", err)
		}
		for _, old := range legacy {
			inserted, err := importTopup(ctx, repo, old, pointsPerUSD, rate)
			if err != nil {
				logger.Warn("payment legacy topup skipped", "topup_id", old.ID, "error", err)
				result.TopupsSkipped++
				continue
			}
			if inserted {
				result.TopupsInserted++
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return result, fmt.Errorf("read legacy topups.json: %w", err)
	}

	eventsFile := filepath.Join(dir, "events.json")
	if raw, err := os.ReadFile(eventsFile); err == nil {
		var keys []string
		if err := json.Unmarshal(raw, &keys); err != nil {
			return result, fmt.Errorf("legacy events.json: %w", err)
		}
		for _, key := range keys {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			providerName, eventType, eventID := splitLegacyEventKey(key)
			if err := repo.InsertLegacyProcessedEvent(ctx, key, providerName, eventType, eventID); err != nil {
				return result, err
			}
			result.EventsInserted++
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return result, fmt.Errorf("read legacy events.json: %w", err)
	}
	if result.TopupsInserted > 0 || result.EventsInserted > 0 {
		logger.Info("payment legacy JSON import finished", "topups_inserted", result.TopupsInserted,
			"topups_skipped", result.TopupsSkipped, "events_imported", result.EventsInserted)
	}
	return result, nil
}

func importTopup(ctx context.Context, repo *store.PostgresStore, old legacyTopup, pointsPerUSD int64, rate money.Rate) (bool, error) {
	id := strings.TrimSpace(old.ID)
	if id == "" {
		return false, errors.New("missing id")
	}
	providerName := strings.ToLower(strings.TrimSpace(old.Provider))
	if providerName == "" {
		// Legacy records predate the provider field and were all Waffo.
		providerName = "waffo"
	}
	if providerName != "creem" && providerName != "waffo" && providerName != "alipay" {
		return false, fmt.Errorf("unsupported provider %q", providerName)
	}
	amount, _, ok := money.ParseUSD(strings.TrimSpace(old.AmountUSD), 1, 999_999_999_900, pointsPerUSD)
	if !ok {
		return false, fmt.Errorf("invalid amountUsd %q", old.AmountUSD)
	}
	cnyCents, err := rate.CNYFromUSDCents(amount.Cents)
	if err != nil {
		return false, err
	}
	creditAmount, err := parseCreditAmount(old.CreditAmount)
	if err != nil {
		return false, err
	}
	// Legacy credit-subscription records are retired and are not imported into
	// the merged service: only one-time credit top-ups remain served.
	if old.Kind == store.KindSubscription {
		return false, errors.New("legacy credit subscription is retired")
	}
	kind := old.Kind
	if kind != store.KindTopup && kind != store.KindSubscription {
		kind = store.KindTopup
	}
	status := old.Status
	if status != store.StatusCompleted {
		status = store.StatusPending
	}
	env := old.Environment
	if env != "uat" && env != "prod" {
		env = "prod"
	}
	currency := "USD"
	if providerName == "alipay" {
		currency = "CNY"
	}
	createdAt := parseLegacyTime(old.CreatedAt)
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	topup := &store.Topup{
		ID: id, Kind: kind, Plan: old.Plan, BuyerIdentity: old.BuyerIdentity, BuyerEmail: old.BuyerEmail,
		AmountUSD: amount.AmountUSD, AmountCNY: money.FormatCents(cnyCents), Currency: currency,
		PointsPerUSD: pointsPerUSD, USDToCNY: rate.String(), CreditAmount: creditAmount,
		Environment: env, Status: status, CheckoutURL: old.CheckoutURL,
		ExpiresAt: parseLegacyTimePtr(old.ExpiresAt), OrderID: old.OrderID, PaymentID: old.PaymentID,
		Provider: providerName, ProviderSessionID: old.ProviderSessionID, ProviderMetadata: old.ProviderMetadata,
		CreatedAt: createdAt, CompletedAt: parseLegacyTimePtr(old.CompletedAt),
	}
	return repo.InsertTopupIfAbsent(ctx, topup)
}

func parseCreditAmount(raw json.RawMessage) (int64, error) {
	text := strings.TrimSpace(string(raw))
	text = strings.Trim(text, `"`)
	if text == "" {
		return 0, errors.New("missing creditAmount")
	}
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return n, nil
	}
	// Old JSON sometimes stored numbers; accept an integral float value too.
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || f < 0 || f != float64(int64(f)) {
		return 0, fmt.Errorf("invalid creditAmount %q", text)
	}
	return int64(f), nil
}

func parseLegacyTime(raw string) time.Time {
	text := strings.TrimSpace(raw)
	if text == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000Z"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed.UTC()
		}
	}
	return time.Time{}
}

func parseLegacyTimePtr(raw string) *time.Time {
	t := parseLegacyTime(raw)
	if t.IsZero() {
		return nil
	}
	return &t
}

func splitLegacyEventKey(key string) (providerName, eventType, eventID string) {
	switch {
	case strings.HasPrefix(key, "creem:"):
		return "creem", "legacy.creem", strings.TrimPrefix(key, "creem:")
	case strings.HasPrefix(key, "alipay:"):
		return "alipay", "legacy.alipay", strings.TrimPrefix(key, "alipay:")
	default:
		eventType, eventID, _ = strings.Cut(key, ":")
		return "waffo", eventType, eventID
	}
}
