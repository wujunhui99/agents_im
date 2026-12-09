// Package billing owns deterministic 4-decimal credit arithmetic.
//
// Amounts are integers in 1/10000 units (the credit service numeric(20,4)
// scale), never floats. Parsing/formatting and cost/settlement math live here
// so the orchestrator and its tests share one implementation.
package billing

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Scale is the fixed number of decimal places used by the credit service.
const Scale = 4

const units = int64(10_000)

// ParseAmount4 parses a non-negative decimal string with at most 4 decimal
// places into 1/10000 units.
func ParseAmount4(value string) (int64, error) {
	raw := strings.TrimSpace(value)
	if raw == "" {
		return 0, fmt.Errorf("amount is required")
	}
	if strings.HasPrefix(raw, "-") {
		return 0, fmt.Errorf("amount must be non-negative")
	}
	if strings.HasPrefix(raw, "+") {
		raw = raw[1:]
	}
	if raw == "" {
		return 0, fmt.Errorf("amount is required")
	}
	parts := strings.Split(raw, ".")
	if len(parts) > 2 {
		return 0, fmt.Errorf("amount %q has more than one decimal point", value)
	}
	whole := parts[0]
	if whole == "" {
		whole = "0"
	}
	if !allDigits(whole) {
		return 0, fmt.Errorf("amount %q is not numeric", value)
	}
	wholeValue, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("amount %q is too large", value)
	}
	if wholeValue > math.MaxInt64/units {
		return 0, fmt.Errorf("amount %q is too large", value)
	}
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	if len(fraction) > Scale {
		return 0, fmt.Errorf("amount %q has more than %d decimal places", value, Scale)
	}
	if fraction != "" && !allDigits(fraction) {
		return 0, fmt.Errorf("amount %q is not numeric", value)
	}
	for len(fraction) < Scale {
		fraction += "0"
	}
	fractionValue := int64(0)
	if fraction != "" {
		fractionValue, err = strconv.ParseInt(fraction, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("amount %q is not numeric", value)
		}
	}
	return wholeValue*units + fractionValue, nil
}

// ParseAmount4OrZero is ParseAmount4 for optional values: empty means zero.
func ParseAmount4OrZero(value string) (int64, error) {
	if strings.TrimSpace(value) == "" {
		return 0, nil
	}
	return ParseAmount4(value)
}

// FormatAmount4 renders 1/10000 units as the canonical 4-decimal string.
func FormatAmount4(amount int64) string {
	if amount < 0 {
		return "-" + FormatAmount4(-amount)
	}
	whole := amount / units
	fraction := amount % units
	return fmt.Sprintf("%d.%04d", whole, fraction)
}

// Cost returns the charge for a token usage in 1/10000 units.
//
// promptPricePer1K/completionPricePer1K are also in 1/10000 units per 1000
// tokens (e.g. "0.5000" -> 5000 means 0.5 credits per 1000 prompt tokens).
// Cost is rounded up so a non-zero usage never bills zero.
func Cost(promptTokens, completionTokens int, promptPricePer1K, completionPricePer1K int64) int64 {
	if promptTokens < 0 {
		promptTokens = 0
	}
	if completionTokens < 0 {
		completionTokens = 0
	}
	numerator := int64(promptTokens)*promptPricePer1K + int64(completionTokens)*completionPricePer1K
	if numerator <= 0 {
		return 0
	}
	return (numerator + 999) / 1000
}

// Settlement is the outcome of matching actual cost against the reservation.
type Settlement struct {
	// Charged is the amount kept from the reservation.
	Charged int64
	// Refund is the unused reservation to return to the payer.
	Refund int64
	// Extra is the amount still owed when the actual cost exceeded the
	// reservation. P0 charges it with a second spend; failure to do so must be
	// visible (under-billing) rather than silently dropping it.
	Extra int64
}

// Settle compares actual cost with the amount reserved before the model call.
func Settle(reserved, actual int64) Settlement {
	if reserved < 0 {
		reserved = 0
	}
	if actual < 0 {
		actual = 0
	}
	switch {
	case actual <= reserved:
		return Settlement{Charged: actual, Refund: reserved - actual}
	default:
		return Settlement{Charged: reserved, Extra: actual - reserved}
	}
}

func allDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
