package provider

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Waffo built-in webhook public keys published by Waffo's SDK (public material,
// not secrets). Deployments can override them with WAFFO_WEBHOOK_PUBLIC_KEY.
const waffoTestWebhookPublicKey = `-----BEGIN PUBLIC KEY-----
MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAxnmRY6yMMA3lVqmAU6ZG
b1sjL/+r/z6E+ZjkXaDAKiqOhk9rpazni0bNsGXwmftTPk9jy2wn+j6JHODD/WH/
SCnSfvKkLIjy4Hk7BuCgB174C0ydan7J+KgXLkOwgCAxxB68t2tezldwo74ZpXgn
F49opzMvQ9prEwIAWOE+kV9iK6gx/AckSMtHIHpUesoPDkldpmFHlB2qpf1vsFTZ
5kD6DmGl+2GIVK01aChy2lk8pLv0yUMu18v44sLkO5M44TkGPJD9qG09wrvVG2wp
OTVCn1n5pP8P+HRLcgzbUB3OlZVfdFurn6EZwtyL4ZD9kdkQ4EZE/9inKcp3c1h4
xwIDAQAB
-----END PUBLIC KEY-----`

const waffoProdWebhookPublicKey = `-----BEGIN PUBLIC KEY-----
MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAz+xApdTIb4ua+DgZKQ54
iBsD82ybyhGCLRETONW4Jgbb3A8DUM1LqBk6r/CmTOCHqLalTQHNigvP3R5zkDNX
iRJz6gA4MJ/+8K0+mnEE2RISQzN+Qu65TNd6svb+INm/kMaftY4uIXr6y6kchtTJ
dwnQhcKdAL2v7h7IFnkVelQsKxDdb2PqX8xX/qwd01iXvMcpCCaXovUwZsxH2QN5
ZKBTseJivbhUeyJCco4fdUyxOMHe2ybCVhyvim2uxAl1nkvL5L8RCWMCAV55LLo0
9OhmLahz/DYNu13YLVP6dvIT09ZFBYU6Owj1NxdinTynlJCFS9VYwBgmftosSE1U
dwIDAQAB
-----END PUBLIC KEY-----`

const (
	defaultWaffoAPIBaseURL = "https://api.waffo.ai"
	// waffoCheckoutTTLSeconds bounds the lifetime of an abandoned hosted
	// checkout session. Provider webhooks are the source of truth for payment.
	waffoCheckoutTTLSeconds = 3600
	waffoWebhookMaxSkew     = 5 * time.Minute
	maxProviderResponseBody = 1 << 20
	maxEventIDLength        = 200
)

// WaffoOptions configures the Waffo Pancake provider.
type WaffoOptions struct {
	MerchantID       string
	PrivateKey       string
	StoreID          string
	ProductID        string
	WebhookEnv       string // must be explicitly "prod" or "test"
	WebhookPublicKey string // optional override of the built-in env key
	APIBaseURL       string
	HTTPClient       *http.Client
	Now              func() time.Time
}

// Waffo implements Waffo Pancake's signed HTTP API and webhook protocol
// directly, without a sidecar.
type Waffo struct {
	merchantID    string
	privateKey    *rsa.PrivateKey
	storeID       string
	productID     string
	webhookEnv    string
	webhookPubKey *rsa.PublicKey
	baseURL       string
	client        *http.Client
	now           func() time.Time
}

// WaffoAPIError is a non-2xx or errors-envelope Waffo API response. Messages
// only contain provider-supplied error text, never request bodies or secrets.
type WaffoAPIError struct {
	Status  int
	Message string
}

func (e *WaffoAPIError) Error() string { return e.Message }

// NewWaffo validates the required Waffo configuration and builds the provider.
// A provider is only constructed when every credential is present, so callers
// can treat construction success as "available" in the catalog.
func NewWaffo(opts WaffoOptions) (*Waffo, error) {
	merchantID := strings.TrimSpace(opts.MerchantID)
	storeID := strings.TrimSpace(opts.StoreID)
	productID := strings.TrimSpace(opts.ProductID)
	missing := make([]string, 0, 5)
	if merchantID == "" {
		missing = append(missing, "MAILPAY_WAFFO_MERCHANT_ID")
	}
	if strings.TrimSpace(opts.PrivateKey) == "" {
		missing = append(missing, "MAILPAY_WAFFO_PRIVATE_KEY")
	}
	if storeID == "" {
		missing = append(missing, "MAILPAY_WAFFO_STORE_ID")
	}
	if productID == "" {
		missing = append(missing, "MAILPAY_WAFFO_MAIL_PRODUCT_ID")
	}
	env := strings.ToLower(strings.TrimSpace(opts.WebhookEnv))
	if env == "" {
		missing = append(missing, "MAILPAY_WAFFO_WEBHOOK_ENV")
	}
	if len(missing) > 0 {
		return nil, newConfigError("missing required Waffo configuration: %s", strings.Join(missing, ", "))
	}
	if env != "prod" && env != "test" {
		return nil, newConfigError("MAILPAY_WAFFO_WEBHOOK_ENV must be explicitly \"prod\" or \"test\"")
	}

	key, err := parseRSAPrivateKey(opts.PrivateKey)
	if err != nil {
		return nil, newConfigError("MAILPAY_WAFFO_PRIVATE_KEY is invalid")
	}

	pubRaw := strings.TrimSpace(opts.WebhookPublicKey)
	if pubRaw == "" {
		if env == "prod" {
			pubRaw = waffoProdWebhookPublicKey
		} else {
			pubRaw = waffoTestWebhookPublicKey
		}
	}
	pub, err := parseRSAPublicKey(pubRaw)
	if err != nil {
		return nil, newConfigError("MAILPAY_WAFFO_WEBHOOK_PUBLIC_KEY is invalid")
	}

	base := strings.TrimRight(strings.TrimSpace(opts.APIBaseURL), "/")
	if base == "" {
		base = defaultWaffoAPIBaseURL
	}
	if _, err := validateEndpoint(base, true); err != nil {
		return nil, newConfigError("MAILPAY_WAFFO_API_BASE_URL is invalid: %s", err.Error())
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Waffo{
		merchantID:    merchantID,
		privateKey:    key,
		storeID:       storeID,
		productID:     productID,
		webhookEnv:    env,
		webhookPubKey: pub,
		baseURL:       base,
		client:        client,
		now:           now,
	}, nil
}

// Name implements Provider.
func (w *Waffo) Name() Name { return NameWaffo }

type waffoPriceSnapshot struct {
	Amount      string `json:"amount"`
	TaxCategory string `json:"taxCategory"`
}

type waffoCreateSessionRequest struct {
	ProductID               string              `json:"productId"`
	Currency                string              `json:"currency"`
	PriceSnapshot           *waffoPriceSnapshot `json:"priceSnapshot,omitempty"`
	BuyerEmail              string              `json:"buyerEmail,omitempty"`
	Metadata                map[string]string   `json:"metadata,omitempty"`
	SuccessURL              string              `json:"successUrl,omitempty"`
	ExpiresInSeconds        int                 `json:"expiresInSeconds,omitempty"`
	OrderMerchantExternalID string              `json:"orderMerchantExternalId,omitempty"`
}

type waffoSessionResponse struct {
	SessionID   string `json:"sessionId"`
	CheckoutURL string `json:"checkoutUrl"`
	ExpiresAt   any    `json:"expiresAt"`
	Token       string `json:"token"`
}

// CreateCheckout creates a one-time Waffo checkout session whose price is
// overridden with priceSnapshot and whose metadata identifies the mailpay
// order. Waffo derives the store from productId; WAFFO_STORE_ID is checked on
// every webhook (the create-session API has no storeId field).
func (w *Waffo) CreateCheckout(ctx context.Context, in CheckoutRequest) (CheckoutSession, error) {
	if in.OrderID == "" || (in.OwnerAccountID == "" && in.AgentID == "") || in.Quantity <= 0 {
		return CheckoutSession{}, errors.New("waffo: invalid checkout order input")
	}
	if in.Currency != "USD" {
		return CheckoutSession{}, errors.New("waffo: unsupported currency")
	}
	if in.AmountCents <= 0 {
		return CheckoutSession{}, errors.New("waffo: amount must be positive")
	}
	if err := validateSuccessURL(in.SuccessURL); err != nil {
		return CheckoutSession{}, fmt.Errorf("waffo: success URL is invalid")
	}
	body := waffoCreateSessionRequest{
		ProductID: w.productID,
		Currency:  "USD",
		PriceSnapshot: &waffoPriceSnapshot{
			Amount:      FormatUSD(in.AmountCents),
			TaxCategory: "digital_goods",
		},
		Metadata: map[string]string{
			"mail_order_id": in.OrderID,
			"quantity":      strconv.Itoa(in.Quantity),
		},
		SuccessURL:              in.SuccessURL,
		ExpiresInSeconds:        waffoCheckoutTTLSeconds,
		OrderMerchantExternalID: in.OrderID,
	}
	if in.OwnerAccountID != "" {
		body.Metadata["owner_account_id"] = in.OwnerAccountID
	}
	if in.AgentID != "" {
		body.Metadata["agent_id"] = in.AgentID
	}
	// Waffo rejects buyerEmail values longer than 64 characters. Omitting the
	// prefill lets the buyer type it on the hosted page instead of failing.
	if email := strings.TrimSpace(in.BuyerEmail); email != "" && len(email) <= 64 {
		body.BuyerEmail = email
	}
	var session waffoSessionResponse
	if err := w.post(ctx, "/v1/actions/checkout/create-session", body, &session); err != nil {
		return CheckoutSession{}, err
	}
	checkoutURL := strings.TrimSpace(session.CheckoutURL)
	if checkoutURL == "" {
		return CheckoutSession{}, &WaffoAPIError{Status: 502, Message: "Waffo checkout response did not include checkoutUrl"}
	}
	if _, err := validateEndpoint(checkoutURL, true); err != nil {
		return CheckoutSession{}, &WaffoAPIError{Status: 502, Message: "Waffo checkout response included an invalid checkoutUrl"}
	}
	result := CheckoutSession{CheckoutURL: checkoutURL, SessionID: strings.TrimSpace(session.SessionID)}
	if session.ExpiresAt != nil {
		if text, ok := session.ExpiresAt.(string); ok && strings.TrimSpace(text) == "" {
			session.ExpiresAt = nil
		}
	}
	if session.ExpiresAt != nil {
		parsed, ok := parseJSONTime(session.ExpiresAt)
		if !ok {
			return CheckoutSession{}, &WaffoAPIError{Status: 502, Message: "Waffo checkout response included an invalid expiresAt"}
		}
		expires := parsed.UTC()
		result.ExpiresAt = &expires
	}
	return result, nil
}

// post signs and sends one Waffo API request. The exact bytes sent on the wire
// are the bytes covered by the signature and the idempotency key.
func (w *Waffo) post(ctx context.Context, path string, body any, out any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode waffo request: %w", err)
	}
	timestampSec := w.now().Unix()
	timestamp := strconv.FormatInt(timestampSec, 10)
	signature, err := waffoSignRequest(http.MethodPost, path, timestamp, encoded, w.privateKey)
	if err != nil {
		return fmt.Errorf("sign waffo request: %w", err)
	}
	// Matching the established Waffo SDK flow: the idempotency key is a hash of
	// merchant, path, body and the current one-minute window.
	windowed := fmt.Sprintf("%s:%s:%s:%d", w.merchantID, path, string(encoded), timestampSec/60)
	idempotencySum := sha256.Sum256([]byte(windowed))
	idempotencyKey := hex.EncodeToString(idempotencySum[:])

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.baseURL+path, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Merchant-Id", w.merchantID)
	req.Header.Set("X-Timestamp", timestamp)
	req.Header.Set("X-Signature", signature)
	req.Header.Set("X-Idempotency-Key", idempotencyKey)
	resp, err := w.client.Do(req)
	if err != nil {
		return fmt.Errorf("waffo request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderResponseBody))
	if err != nil {
		return fmt.Errorf("read waffo response: %w", err)
	}
	var envelope struct {
		Data   json.RawMessage   `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return &WaffoAPIError{Status: resp.StatusCode, Message: fmt.Sprintf("Waffo API returned invalid JSON (HTTP %d)", resp.StatusCode)}
	}
	if len(envelope.Errors) > 0 {
		message := "Waffo API returned an error"
		var first struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(envelope.Errors[0], &first) == nil && strings.TrimSpace(first.Message) != "" {
			message = strings.TrimSpace(first.Message)
		}
		return &WaffoAPIError{Status: resp.StatusCode, Message: truncateMessage(message)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &WaffoAPIError{Status: resp.StatusCode, Message: fmt.Sprintf("Waffo API request failed with HTTP %d", resp.StatusCode)}
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return &WaffoAPIError{Status: 502, Message: "Waffo API response did not include data"}
	}
	if out != nil {
		decoder := json.NewDecoder(bytes.NewReader(envelope.Data))
		decoder.UseNumber()
		if err := decoder.Decode(out); err != nil {
			return fmt.Errorf("decode waffo response data: %w", err)
		}
	}
	return nil
}

// ParseWebhook verifies X-Waffo-Signature over the raw body and normalizes
// order.completed. Other event types are acknowledged and ignored.
func (w *Waffo) ParseWebhook(rawBody []byte, headers http.Header) WebhookResult {
	signature := headerValue(headers, "X-Waffo-Signature")
	if signature == "" {
		return WebhookResult{Status: http.StatusUnauthorized, Error: "missing_signature"}
	}
	if !w.verifyWaffoSignature(rawBody, signature) {
		return WebhookResult{Status: http.StatusUnauthorized, Error: "invalid_signature"}
	}
	decoder := json.NewDecoder(bytes.NewReader(rawBody))
	decoder.UseNumber()
	var event struct {
		EventType string         `json:"eventType"`
		EventID   string         `json:"eventId"`
		StoreID   string         `json:"storeId"`
		Mode      string         `json:"mode"`
		Data      map[string]any `json:"data"`
	}
	if err := decoder.Decode(&event); err != nil {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_json"}
	}
	if event.StoreID != w.storeID || strings.ToLower(strings.TrimSpace(event.Mode)) != w.webhookEnv {
		return WebhookResult{Status: http.StatusForbidden, Error: "store_or_mode_mismatch"}
	}
	eventType := strings.TrimSpace(event.EventType)
	eventID := strings.TrimSpace(event.EventID)
	if eventType == "" || eventID == "" || len(eventID) > maxEventIDLength {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_event"}
	}
	if eventType != "order.completed" {
		return WebhookResult{OK: true, Ignored: true, Status: http.StatusOK, Event: WebhookEvent{Provider: NameWaffo, EventType: eventType, EventID: eventID}}
	}

	data := event.Data
	if data == nil {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_event"}
	}
	orderStatus := scalarString(data["orderStatus"])
	if orderStatus != "" && orderStatus != "completed" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_order_status"}
	}
	paymentStatus := scalarString(data["paymentStatus"])
	if paymentStatus != "" && paymentStatus != "succeeded" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_payment_status"}
	}
	metadata := asRecord(data["orderMetadata"])
	orderID := scalarString(metadata["mail_order_id"])
	externalID := scalarString(data["orderMerchantExternalId"])
	if orderID != "" && externalID != "" && orderID != externalID {
		return WebhookResult{Status: http.StatusBadRequest, Error: "order_id_mismatch"}
	}
	if orderID == "" {
		orderID = externalID
	}
	if orderID == "" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "missing_order_id"}
	}
	providerOrderID := scalarString(data["orderId"])
	if providerOrderID == "" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "missing_provider_order_id"}
	}
	ownerAccountID := scalarString(metadata["owner_account_id"])
	agentID := scalarString(metadata["agent_id"])
	quantity := 0
	if rawQuantity := scalarString(metadata["quantity"]); rawQuantity != "" {
		parsed, err := strconv.Atoi(rawQuantity)
		if err != nil || parsed <= 0 || parsed > 1_000_000 {
			return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_quantity"}
		}
		quantity = parsed
	}
	currency := strings.ToUpper(scalarString(data["currency"]))
	if currency == "" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "missing_currency"}
	}
	if currency != "USD" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "unsupported_currency"}
	}
	// chargedAmount is the amount the payment channel actually took (tax
	// included); amount is the documented fallback and is deprecated but still
	// carries the charged amount on order.completed.
	amountText := scalarString(data["chargedAmount"])
	if amountText == "" {
		amountText = scalarString(data["amount"])
	}
	if amountText == "" {
		return WebhookResult{Status: http.StatusBadRequest, Error: "missing_amount"}
	}
	amountCents, ok := parseUSDDisplayCents(amountText)
	if !ok {
		return WebhookResult{Status: http.StatusBadRequest, Error: "invalid_amount"}
	}
	return WebhookResult{OK: true, Status: http.StatusOK, Event: WebhookEvent{
		Provider:          NameWaffo,
		EventType:         eventType,
		EventID:           eventID,
		DedupeKey:         "waffo:order.completed:" + eventID,
		IdempotencyKey:    IdempotencyKey(NameWaffo, eventID),
		OrderID:           orderID,
		OwnerAccountID:    ownerAccountID,
		AgentID:           agentID,
		Quantity:          quantity,
		ProviderOrderID:   providerOrderID,
		ProviderPaymentID: scalarString(data["paymentId"]),
		AmountCents:       &amountCents,
		Currency:          currency,
	}}
}

func (w *Waffo) verifyWaffoSignature(payload []byte, signatureHeader string) bool {
	timestamp, v1 := "", ""
	for _, pair := range strings.Split(signatureHeader, ",") {
		key, value, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "t":
			timestamp = strings.TrimSpace(value)
		case "v1":
			v1 = strings.TrimSpace(value)
		}
	}
	if timestamp == "" || v1 == "" {
		return false
	}
	timestampMillis, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	diff := w.now().UnixMilli() - timestampMillis
	if diff < 0 {
		diff = -diff
	}
	if diff > waffoWebhookMaxSkew.Milliseconds() {
		return false
	}
	signatureBytes, err := base64.StdEncoding.DecodeString(v1)
	if err != nil {
		return false
	}
	digest := sha256.New()
	digest.Write([]byte(timestamp))
	digest.Write([]byte("."))
	digest.Write(payload)
	if err := rsa.VerifyPKCS1v15(w.webhookPubKey, crypto.SHA256, digest.Sum(nil), signatureBytes); err != nil {
		return false
	}
	return true
}

// waffoSignRequest implements Waffo's documented RSA-SHA256 request signature:
// base64(RSA-PKCS1v15-SHA256(method+"\n"+path+"\n"+timestamp+"\n"+base64(sha256(body)))).
func waffoSignRequest(method, path, timestamp string, body []byte, key *rsa.PrivateKey) (string, error) {
	bodyHash := sha256.Sum256(body)
	canonical := method + "\n" + path + "\n" + timestamp + "\n" + base64.StdEncoding.EncodeToString(bodyHash[:])
	digest := sha256.Sum256([]byte(canonical))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(signature), nil
}

func normalizePEM(raw, kind string) ([]byte, error) {
	text := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, `\n`, "\n"), "\r\n", "\n"))
	if text == "" {
		return nil, errors.New("key is empty")
	}
	if strings.Contains(text, "-----BEGIN") {
		return []byte(text), nil
	}
	base64Data := strings.Join(strings.Fields(text), "")
	header := "PRIVATE KEY"
	if kind == "public" {
		header = "PUBLIC KEY"
	}
	wrapped := "-----BEGIN " + header + "-----\n" + base64Data + "\n-----END " + header + "-----"
	return []byte(wrapped), nil
}

func parseRSAPrivateKey(raw string) (*rsa.PrivateKey, error) {
	pemBytes, err := normalizePEM(raw, "private")
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("not valid PEM")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("could not parse RSA private key")
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an RSA private key")
	}
	return key, nil
}

func parseRSAPublicKey(raw string) (*rsa.PublicKey, error) {
	pemBytes, err := normalizePEM(raw, "public")
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("not valid PEM")
	}
	if key, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, errors.New("could not parse RSA public key")
	}
	key, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("not an RSA public key")
	}
	return key, nil
}

func truncateMessage(message string) string {
	const limit = 300
	message = strings.TrimSpace(message)
	if len(message) <= limit {
		return message
	}
	return message[:limit]
}
