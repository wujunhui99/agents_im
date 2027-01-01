package payment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/service/payment/internal/mailpay/provider"
)

const (
	defaultSuccessTemplate = "https://mail.agtim.io/billing/success?order={order_id}"
	maxFailureReasonLength = 300
)

// Options configures the payment service.
type Options struct {
	Store           Store
	Grants          GrantClient
	Providers       map[provider.Name]provider.Provider
	UnitPriceCents  int64
	MinQuantity     int
	MaxQuantity     int
	TermMonths      int
	Currency        string
	SuccessURL      func(orderID string) string
	Now             func() time.Time
	GenerateOrderID func() (string, error)
}

// Service implements order creation/query and provider webhook fulfillment.
type Service struct {
	store       Store
	grants      GrantClient
	providers   map[provider.Name]provider.Provider
	unitPrice   int64
	minQuantity int
	maxQuantity int
	termMonths  int
	currency    string
	successURL  func(string) string
	now         func() time.Time
	generateID  func() (string, error)
}

// New validates the service wiring and builds the service.
func New(opts Options) (*Service, error) {
	if opts.Store == nil {
		return nil, errors.New("mailpay: store is required")
	}
	if opts.Grants == nil {
		return nil, errors.New("mailpay: mailbox grant client is required")
	}
	unitPrice := opts.UnitPriceCents
	if unitPrice == 0 {
		unitPrice = 20
	}
	minQuantity := opts.MinQuantity
	if minQuantity == 0 {
		minQuantity = 20
	}
	maxQuantity := opts.MaxQuantity
	if maxQuantity == 0 {
		maxQuantity = 10000
	}
	termMonths := opts.TermMonths
	if termMonths == 0 {
		termMonths = 12
	}
	currency := strings.ToUpper(strings.TrimSpace(opts.Currency))
	if currency == "" {
		currency = "USD"
	}
	if unitPrice < 1 || unitPrice > 10_000_000 {
		return nil, errors.New("mailpay: unit price is out of range")
	}
	if minQuantity < 1 || maxQuantity < minQuantity || maxQuantity > 1_000_000 {
		return nil, errors.New("mailpay: quantity limits are invalid")
	}
	if termMonths < 1 || termMonths > 120 {
		return nil, errors.New("mailpay: term months is out of range")
	}
	if currency != "USD" {
		return nil, errors.New("mailpay: only USD is supported")
	}
	providers := make(map[provider.Name]provider.Provider, len(opts.Providers))
	for name, p := range opts.Providers {
		if p != nil && name.Valid() {
			providers[name] = p
		}
	}
	successURL := opts.SuccessURL
	if successURL == nil {
		template := defaultSuccessTemplate
		successURL = func(orderID string) string {
			return strings.ReplaceAll(template, "{order_id}", url.QueryEscape(orderID))
		}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	generateID := opts.GenerateOrderID
	if generateID == nil {
		generateID = randomOrderID
	}
	return &Service{
		store:       opts.Store,
		grants:      opts.Grants,
		providers:   providers,
		unitPrice:   unitPrice,
		minQuantity: minQuantity,
		maxQuantity: maxQuantity,
		termMonths:  termMonths,
		currency:    currency,
		successURL:  successURL,
		now:         now,
		generateID:  generateID,
	}, nil
}

func randomOrderID() (string, error) {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return "", err
	}
	return "mord_" + hex.EncodeToString(buffer[:]), nil
}

// Catalog reports pricing and provider availability. Availability reflects
// successfully initialized providers and never performs network calls.
func (s *Service) Catalog() Catalog {
	catalog := Catalog{
		UnitPriceUSD: provider.FormatUSD(s.unitPrice),
		MinQuantity:  s.minQuantity,
		TermMonths:   s.termMonths,
		Currency:     s.currency,
		Providers:    make([]CatalogProvider, 0, len(provider.SupportedProviders)),
	}
	for _, name := range provider.SupportedProviders {
		p, ok := s.providers[name]
		available := ok && p != nil
		label := "Waffo"
		if name == provider.NameCreem {
			label = "Creem"
		}
		catalog.Providers = append(catalog.Providers, CatalogProvider{ID: string(name), Label: label, Available: available})
		if available && catalog.DefaultProvider == "" {
			catalog.DefaultProvider = string(name)
		}
	}
	return catalog
}

// ParseWebhook verifies a provider webhook signature and parses the body. The
// bool result reports whether the provider is configured.
func (s *Service) ParseWebhook(providerName string, rawBody []byte, headers http.Header) (provider.WebhookResult, bool) {
	p, ok := s.providers[provider.Name(strings.ToLower(strings.TrimSpace(providerName)))]
	if !ok || p == nil {
		return provider.WebhookResult{Status: http.StatusServiceUnavailable, Error: "provider_unavailable"}, false
	}
	return p.ParseWebhook(rawBody, headers), true
}

// GetOrder returns an order by id.
func (s *Service) GetOrder(ctx context.Context, id string) (Order, bool, error) {
	if strings.TrimSpace(id) == "" {
		return Order{}, false, nil
	}
	return s.store.GetOrder(ctx, id)
}

// CreateOrder validates the request, snapshots server-side pricing, creates a
// pending order, and asks the selected provider for a hosted checkout. A
// provider failure marks the order failed and never returns a checkout URL.
func (s *Service) CreateOrder(ctx context.Context, in CreateOrderInput) (Order, error) {
	buyerAccountID := strings.TrimSpace(in.BuyerAccountID)
	if !validPrefixedID("hum_", buyerAccountID) {
		return Order{}, badRequest("invalid_buyer_account_id", "buyer_account_id", "buyer_account_id must be a hum_ identifier")
	}
	ownerAccountID := strings.TrimSpace(in.OwnerAccountID)
	if ownerAccountID != "" && !validPrefixedID("hum_", ownerAccountID) {
		return Order{}, badRequest("invalid_owner_account_id", "owner_account_id", "owner_account_id must be a hum_ identifier")
	}
	agentID := strings.TrimSpace(in.AgentID)
	if agentID != "" && !validPrefixedID("agt_", agentID) {
		return Order{}, badRequest("invalid_agent_id", "agent_id", "agent_id must be an agt_ identifier")
	}
	if ownerAccountID == "" && agentID == "" {
		return Order{}, badRequest("missing_owner_or_agent", "owner_account_id", "owner_account_id or agent_id is required")
	}
	buyerEmail := strings.TrimSpace(in.BuyerEmail)
	if buyerEmail != "" && !validBuyerEmail(buyerEmail) {
		return Order{}, badRequest("invalid_buyer_email", "buyer_email", "buyer_email is not a valid email address")
	}
	if in.Quantity < s.minQuantity || in.Quantity > s.maxQuantity {
		return Order{}, badRequest("invalid_quantity", "quantity",
			fmt.Sprintf("quantity must be between %d and %d", s.minQuantity, s.maxQuantity))
	}
	providerName := provider.Name(strings.ToLower(strings.TrimSpace(in.Provider)))
	if !providerName.Valid() {
		return Order{}, badRequest("unsupported_provider", "provider", "provider must be waffo or creem")
	}
	p, ok := s.providers[providerName]
	if !ok || p == nil {
		return Order{}, unavailable(fmt.Sprintf("provider %s is not available", providerName))
	}
	if int64(in.Quantity) > math.MaxInt64/s.unitPrice {
		return Order{}, badRequest("invalid_quantity", "quantity", "quantity is too large")
	}
	amountCents := int64(in.Quantity) * s.unitPrice
	orderID, err := s.generateID()
	if err != nil {
		return Order{}, fmt.Errorf("mailpay: generate order id: %w", err)
	}
	if strings.TrimSpace(orderID) == "" {
		return Order{}, errors.New("mailpay: generate order id: empty id")
	}
	now := s.now().UTC()
	order := Order{
		ID:             orderID,
		BuyerAccountID: buyerAccountID,
		BuyerEmail:     buyerEmail,
		OwnerAccountID: ownerAccountID,
		AgentID:        agentID,
		Quantity:       in.Quantity,
		UnitPriceCents: s.unitPrice,
		AmountCents:    amountCents,
		Currency:       s.currency,
		TermMonths:     s.termMonths,
		Provider:       string(providerName),
		Status:         StatusPending,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.store.CreateOrder(ctx, order); err != nil {
		return Order{}, fmt.Errorf("mailpay: create order: %w", err)
	}
	session, err := p.CreateCheckout(ctx, provider.CheckoutRequest{
		OrderID:        order.ID,
		BuyerAccountID: order.BuyerAccountID,
		BuyerEmail:     order.BuyerEmail,
		OwnerAccountID: order.OwnerAccountID,
		AgentID:        order.AgentID,
		Quantity:       order.Quantity,
		AmountCents:    order.AmountCents,
		Currency:       order.Currency,
		SuccessURL:     s.successURL(order.ID),
	})
	if err != nil {
		s.markOrderFailed(ctx, order.ID, err.Error())
		if provider.IsConfigError(err) {
			return Order{}, unavailable(fmt.Sprintf("provider %s is not available", providerName))
		}
		return Order{}, &APIError{Status: http.StatusBadGateway, Code: "provider_checkout_failed", Message: "payment provider could not create a checkout"}
	}
	checkoutURL := strings.TrimSpace(session.CheckoutURL)
	if checkoutURL == "" {
		s.markOrderFailed(ctx, order.ID, "empty_checkout_url")
		return Order{}, &APIError{Status: http.StatusBadGateway, Code: "provider_checkout_failed", Message: "payment provider returned no checkout URL"}
	}
	now = s.now().UTC()
	if err := s.store.UpdateOrderCheckout(ctx, order.ID, session.SessionID, checkoutURL, session.ExpiresAt, now); err != nil {
		s.markOrderFailed(ctx, order.ID, "checkout_persist_failed")
		return Order{}, &APIError{Status: http.StatusInternalServerError, Code: "internal_error", Message: "could not persist the checkout session"}
	}
	order.CheckoutURL = checkoutURL
	order.ProviderSessionID = session.SessionID
	order.ExpiresAt = session.ExpiresAt
	order.UpdatedAt = now
	return order, nil
}

func (s *Service) markOrderFailed(ctx context.Context, orderID, reason string) {
	_ = s.store.MarkOrderFailed(ctx, orderID, truncate(reason, maxFailureReasonLength), s.now().UTC())
}

func (s *Service) markEventFailed(ctx context.Context, dedupeKey, reason string) {
	_ = s.store.MarkEventFailed(ctx, dedupeKey, truncate(reason, 200))
}

func (s *Service) finishEvent(ctx context.Context, dedupeKey string) error {
	if err := s.store.MarkEventProcessed(ctx, dedupeKey, s.now().UTC()); err != nil {
		return fmt.Errorf("mark webhook event processed: %w", err)
	}
	return nil
}

// HandleWebhook processes a verified completed-order event. It is idempotent:
// the event is claimed and deduplicated in mailpay.events, the order moves
// pending -> paid -> granted, and the event only becomes processed after the
// mailbox grant succeeds and the order is durably granted. Any grant/DB failure
// leaves the order paid and returns an error so the provider retries.
func (s *Service) HandleWebhook(ctx context.Context, event provider.WebhookEvent) error {
	if !event.Provider.Valid() || event.EventType == "" || event.EventID == "" || event.DedupeKey == "" ||
		event.IdempotencyKey == "" || event.OrderID == "" {
		return badRequest("invalid_event", "", "verified webhook event is incomplete")
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode webhook event: %w", err)
	}
	state, err := s.store.ClaimEvent(ctx, Event{
		DedupeKey: event.DedupeKey,
		Provider:  string(event.Provider),
		EventType: event.EventType,
		EventID:   event.EventID,
		OrderID:   event.OrderID,
		Payload:   payload,
	})
	if err != nil {
		return fmt.Errorf("claim webhook event: %w", err)
	}
	if state.Status == EventProcessed {
		return nil
	}
	order, ok, err := s.store.GetOrder(ctx, event.OrderID)
	if err != nil {
		return fmt.Errorf("load order for webhook: %w", err)
	}
	if !ok {
		s.markEventFailed(ctx, event.DedupeKey, "order_not_found")
		return &APIError{Status: http.StatusNotFound, Code: "order_not_found", Message: "order not found"}
	}
	if order.Provider != string(event.Provider) {
		s.markEventFailed(ctx, event.DedupeKey, "provider_mismatch")
		return badRequest("provider_mismatch", "", "webhook provider does not match the order")
	}
	if event.OwnerAccountID != "" && order.OwnerAccountID != "" && event.OwnerAccountID != order.OwnerAccountID {
		s.markEventFailed(ctx, event.DedupeKey, "metadata_mismatch")
		return badRequest("metadata_mismatch", "", "webhook metadata does not match the order")
	}
	if event.AgentID != "" && order.AgentID != "" && event.AgentID != order.AgentID {
		s.markEventFailed(ctx, event.DedupeKey, "metadata_mismatch")
		return badRequest("metadata_mismatch", "", "webhook metadata does not match the order")
	}
	if event.Quantity != 0 && event.Quantity != order.Quantity {
		s.markEventFailed(ctx, event.DedupeKey, "metadata_mismatch")
		return badRequest("metadata_mismatch", "", "webhook metadata does not match the order")
	}
	if event.Currency == "" {
		s.markEventFailed(ctx, event.DedupeKey, "missing_currency")
		return badRequest("currency_mismatch", "", "webhook currency is missing")
	}
	if !strings.EqualFold(event.Currency, order.Currency) {
		s.markEventFailed(ctx, event.DedupeKey, "currency_mismatch")
		return badRequest("currency_mismatch", "", "webhook currency does not match the order")
	}
	if event.AmountCents == nil {
		s.markEventFailed(ctx, event.DedupeKey, "missing_amount")
		return badRequest("amount_mismatch", "", "webhook amount is missing")
	}
	if *event.AmountCents < order.AmountCents {
		s.markEventFailed(ctx, event.DedupeKey, "amount_mismatch")
		return badRequest("amount_mismatch", "", "webhook amount is below the order amount")
	}
	if order.Status == StatusRefunded {
		s.markEventFailed(ctx, event.DedupeKey, "order_refunded")
		return &APIError{Status: http.StatusConflict, Code: "order_refunded", Message: "order is refunded; refund flow is not implemented"}
	}
	if order.ProviderOrderID != "" && event.ProviderOrderID != "" && order.ProviderOrderID != event.ProviderOrderID {
		s.markEventFailed(ctx, event.DedupeKey, "provider_order_mismatch")
		return &APIError{Status: http.StatusConflict, Code: "provider_order_mismatch", Message: "webhook provider order does not match the order"}
	}
	if order.Status == StatusGranted {
		return s.finishEvent(ctx, event.DedupeKey)
	}
	switch order.Status {
	case StatusPending, StatusPaid, StatusFailed, StatusExpired:
	default:
		s.markEventFailed(ctx, event.DedupeKey, "unexpected_order_status")
		return &APIError{Status: http.StatusConflict, Code: "order_state_conflict", Message: "order is not in a payable state"}
	}
	if event.ProviderOrderID == "" {
		s.markEventFailed(ctx, event.DedupeKey, "missing_provider_order_id")
		return badRequest("missing_provider_order_id", "", "webhook provider order id is missing")
	}
	// Always record/fill provider identifiers and the order's canonical grant
	// idempotency key (the first verified completion event). RecordProviderPayment
	// is idempotent for already-paid orders: it keeps the first paid_at, provider
	// ids and grant key.
	if err := s.store.RecordProviderPayment(ctx, order.ID, event.ProviderOrderID, event.ProviderPaymentID, event.IdempotencyKey, s.now().UTC()); err != nil {
		return fmt.Errorf("record provider payment: %w", err)
	}
	reloaded, ok, err := s.store.GetOrder(ctx, order.ID)
	if err != nil {
		return fmt.Errorf("reload paid order: %w", err)
	}
	if !ok {
		return fmt.Errorf("order disappeared after recording payment")
	}
	order = reloaded
	if order.Status == StatusGranted {
		return s.finishEvent(ctx, event.DedupeKey)
	}
	if order.Status != StatusPaid {
		s.markEventFailed(ctx, event.DedupeKey, "payment_not_recorded")
		return &APIError{Status: http.StatusConflict, Code: "order_state_conflict", Message: "payment could not be recorded for this order"}
	}

	// Grant from the fulfillment moment. Every fulfillment retry for this order
	// reuses the persisted first-event idempotency key, so neither a lost grant
	// response nor a different event id can create a second quota grant.
	grantKey := order.GrantIdempotencyKey
	if grantKey == "" {
		// Defensive fallback for a pre-existing paid row without a stored key.
		grantKey = event.IdempotencyKey
	}
	startsAt := s.now().UTC()
	expiresAt := startsAt.AddDate(0, s.termMonths, 0)
	grantOwnerAccountID := order.OwnerAccountID
	grantAgentID := ""
	if grantOwnerAccountID == "" {
		grantAgentID = order.AgentID
	}
	if err := s.grants.Grant(ctx, GrantRequest{
		OwnerAccountID: grantOwnerAccountID,
		AgentID:        grantAgentID,
		Quantity:       order.Quantity,
		OrderID:        order.ID,
		BuyerAccountID: order.BuyerAccountID,
		StartsAt:       startsAt,
		ExpiresAt:      expiresAt,
		IdempotencyKey: grantKey,
	}); err != nil {
		s.markEventFailed(ctx, event.DedupeKey, "grant_failed")
		return &APIError{Status: http.StatusServiceUnavailable, Code: "grant_failed", Message: "mailbox quota grant failed; retry expected"}
	}
	grantedAt := s.now().UTC()
	if err := s.store.MarkOrderGranted(ctx, order.ID, grantedAt); err != nil {
		return fmt.Errorf("mark order granted: %w", err)
	}
	reloaded, ok, err = s.store.GetOrder(ctx, order.ID)
	if err != nil {
		return fmt.Errorf("reload granted order: %w", err)
	}
	if !ok || reloaded.Status != StatusGranted {
		s.markEventFailed(ctx, event.DedupeKey, "grant_not_committed")
		return &APIError{Status: http.StatusServiceUnavailable, Code: "grant_failed", Message: "mailbox quota grant could not be committed; retry expected"}
	}
	if err := s.store.MarkEventProcessed(ctx, event.DedupeKey, grantedAt); err != nil {
		return fmt.Errorf("mark webhook event processed: %w", err)
	}
	return nil
}

func validPrefixedID(prefix, value string) bool {
	if !strings.HasPrefix(value, prefix) || len(value) > len(prefix)+64 {
		return false
	}
	rest := value[len(prefix):]
	if rest == "" {
		return false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func validBuyerEmail(value string) bool {
	if value == "" || len(value) > 254 {
		return false
	}
	if strings.ContainsAny(value, " \t\r\n") {
		return false
	}
	parsed, err := mail.ParseAddress(value)
	return err == nil && parsed.Address == value
}

func truncate(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[:limit]
}
