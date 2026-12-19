// Package money contains the integer-cent pricing rules shared by the HTTP
// edge, the gRPC API and the tests. It never parses floats for money.
package money

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	TopUpMinUSDCents    int64 = 100
	DefaultMaxTopUpUSD  int64 = 500
	DefaultPointsPerUSD int64 = 200
	LegacyPointsPerUSD  int64 = 100
	TopUpValidityMonths       = 36
	// DefaultUSDToCNY is only a fallback for local runs; UAT/prod must supply
	// usd_to_cny from the ConfigMap (and the manifest does).
	DefaultUSDToCNY = "6.70"
)

var (
	usdPattern    = regexp.MustCompile(`^\d{1,12}(?:\.\d*)?$`)
	legacyPattern = regexp.MustCompile(`^\d{1,12}$`)
	ratePattern   = regexp.MustCompile(`^\d{1,6}(?:\.\d{1,6})?$`)
)

// AmountError is the reason a top-up amount was rejected. The strings match
// the existing Node BFF response field "reason".
type AmountError string

const (
	ReasonRequired  AmountError = "required"
	ReasonFormat    AmountError = "format"
	ReasonPrecision AmountError = "precision"
	ReasonMin       AmountError = "min"
	ReasonMax       AmountError = "max"
)

// Amount is a validated top-up amount.
type Amount struct {
	Cents     int64
	AmountUSD string
	Points    int64
}

// ParseUSD parses a user-supplied USD decimal string (at most two decimals).
func ParseUSD(raw string, minCents, maxCents, pointsPerUSD int64) (Amount, AmountError, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return Amount{}, ReasonRequired, false
	}
	if !usdPattern.MatchString(text) {
		return Amount{}, ReasonFormat, false
	}
	whole, fraction, _ := strings.Cut(text, ".")
	if len(fraction) > 2 {
		return Amount{}, ReasonPrecision, false
	}
	for len(fraction) < 2 {
		fraction += "0"
	}
	wholeCents, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return Amount{}, ReasonFormat, false
	}
	fracCents, err := strconv.ParseInt(fraction, 10, 64)
	if err != nil {
		return Amount{}, ReasonFormat, false
	}
	cents := wholeCents*100 + fracCents
	if cents < minCents {
		return Amount{}, ReasonMin, false
	}
	if cents > maxCents {
		return Amount{}, ReasonMax, false
	}
	points := roundMulDiv(cents, pointsPerUSD, 100)
	return Amount{Cents: cents, AmountUSD: FormatCents(cents), Points: points}, "", true
}

// ResolveTopUp resolves the checkout body. amount_usd wins; a legacy
// credit_amount (points at 100 points/USD) is still accepted for old browser
// bundles and re-priced at the current ratio.
func ResolveTopUp(amountUSD, creditAmount any, minCents, maxCents, pointsPerUSD int64) (Amount, AmountError, bool) {
	amountText, amountPresent := rawMoneyText(amountUSD)
	if !amountPresent || amountText == "" {
		legacyText, legacyPresent := rawMoneyText(creditAmount)
		if !legacyPresent || legacyText == "" {
			return Amount{}, ReasonRequired, false
		}
		legacyText = strings.TrimSpace(legacyText)
		if !legacyPattern.MatchString(legacyText) {
			return Amount{}, ReasonFormat, false
		}
		legacyPoints, err := strconv.ParseInt(legacyText, 10, 64)
		if err != nil {
			return Amount{}, ReasonFormat, false
		}
		if legacyPoints%LegacyPointsPerUSD != 0 {
			return Amount{}, ReasonPrecision, false
		}
		// Legacy 100 points == 1 USD; legacy points therefore equal USD cents.
		cents := legacyPoints
		if cents < minCents {
			return Amount{}, ReasonMin, false
		}
		if cents > maxCents {
			return Amount{}, ReasonMax, false
		}
		return Amount{Cents: cents, AmountUSD: FormatCents(cents), Points: roundMulDiv(cents, pointsPerUSD, 100)}, "", true
	}
	return ParseUSD(amountText, minCents, maxCents, pointsPerUSD)
}

// rawMoneyText accepts JSON strings and numbers (json.Number) because the
// legacy API accepted both. The bool is false when the field is absent/null.
func rawMoneyText(v any) (string, bool) {
	switch value := v.(type) {
	case nil:
		return "", false
	case string:
		return value, true
	case json.Number:
		return value.String(), true
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), true
	case int:
		return strconv.Itoa(value), true
	case int64:
		return strconv.FormatInt(value, 10), true
	default:
		return "", false
	}
}

func roundMulDiv(a, b, divisor int64) int64 {
	num := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	num.Add(num, big.NewInt(divisor/2))
	return num.Quo(num, big.NewInt(divisor)).Int64()
}

// FormatCents formats integer cents as a two-decimal string.
func FormatCents(cents int64) string {
	sign := ""
	if cents < 0 {
		sign = "-"
		cents = -cents
	}
	return fmt.Sprintf("%s%d.%02d", sign, cents/100, cents%100)
}

// Rate is the configurable USD -> CNY rate (exact rational arithmetic).
type Rate struct {
	raw   string
	value *big.Rat
}

// ParseRate validates a positive decimal rate such as "6.70".
func ParseRate(raw string) (Rate, error) {
	text := strings.TrimSpace(raw)
	if !ratePattern.MatchString(text) {
		return Rate{}, fmt.Errorf("usd_to_cny must be a positive decimal with at most 6 fraction digits, got %q", raw)
	}
	rat, ok := new(big.Rat).SetString(text)
	if !ok || rat.Sign() <= 0 {
		return Rate{}, fmt.Errorf("usd_to_cny must be positive, got %q", raw)
	}
	return Rate{raw: text, value: rat}, nil
}

// String returns the configured text (e.g. "6.70").
func (r Rate) String() string { return r.raw }

// CNYFromUSDCents converts USD cents to CNY cents applying half-up rounding
// to two decimal places. For 1 USD at 6.70 it returns 670 (¥6.70).
func (r Rate) CNYFromUSDCents(usdCents int64) (int64, error) {
	if r.value == nil {
		return 0, fmt.Errorf("usd_to_cny rate is not configured")
	}
	if usdCents < 0 {
		return 0, fmt.Errorf("usd amount must not be negative")
	}
	num := new(big.Int).Mul(big.NewInt(usdCents), r.value.Num())
	den := r.value.Denom()
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(num, den, rem)
	if rem.Sign() > 0 && new(big.Int).Mul(rem, big.NewInt(2)).Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, fmt.Errorf("CNY amount overflows int64")
	}
	return q.Int64(), nil
}

// PointsToUSD formats the credit ledger amount (USD) for a points grant. The
// credit ledger is always USD; points / configured ratio must round to cents.
func PointsToUSD(points int64, pointsPerUSD int64) (string, error) {
	if points < 0 || pointsPerUSD <= 0 {
		return "", fmt.Errorf("invalid points or points_per_usd")
	}
	num := new(big.Int).Mul(big.NewInt(points), big.NewInt(100))
	den := big.NewInt(pointsPerUSD)
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(num, den, rem)
	if rem.Sign() > 0 && new(big.Int).Mul(rem, big.NewInt(2)).Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return "", fmt.Errorf("credit USD amount overflows int64")
	}
	return FormatCents(q.Int64()), nil
}

// AddMonthsUTC adds whole calendar months and clamps the day to the target
// month's last day (e.g. Jan 31 + 1 month = Feb 28/29).
func AddMonthsUTC(from time.Time, months int) time.Time {
	u := from.UTC()
	y, m, d := u.Date()
	first := time.Date(y, m+time.Month(months), 1, u.Hour(), u.Minute(), u.Second(), u.Nanosecond(), time.UTC)
	lastDay := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if d > lastDay {
		d = lastDay
	}
	return time.Date(first.Year(), first.Month(), d, u.Hour(), u.Minute(), u.Second(), u.Nanosecond(), time.UTC)
}

// TopUpExpiresAt is the 36-month validity handed to the credit ledger for a
// completed one-time top-up.
func TopUpExpiresAt(now time.Time) time.Time {
	return AddMonthsUTC(now, TopUpValidityMonths)
}

// SubscriptionPlan is one supported recurring plan.
type SubscriptionPlan struct {
	ID            string
	Credits       int64
	PriceUSDCents int64
	PriceUSD      string
}

var subscriptionPlans = map[string]SubscriptionPlan{
	"starter": {ID: "starter", Credits: 4000, PriceUSDCents: 1990, PriceUSD: "19.90"},
	"pro":     {ID: "pro", Credits: 12000, PriceUSDCents: 5990, PriceUSD: "59.90"},
}

// ResolveSubscriptionPlan validates the plan id case-insensitively.
func ResolveSubscriptionPlan(raw string) (SubscriptionPlan, bool) {
	plan, ok := subscriptionPlans[strings.ToLower(strings.TrimSpace(raw))]
	return plan, ok
}
