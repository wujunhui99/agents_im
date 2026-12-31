// Package plans is the fixed server-side subscription plan catalog. Plan
// prices, seats and rank are constants shared by every service (see PRD
// "跨服务契约"); clients can only choose a plan code.
package plans

import (
	"fmt"
	"strings"
)

// Plan is one monthly subscription tier.
type Plan struct {
	Code         string
	Name         string
	PriceCents   int64
	AgentSeats   int
	MailboxSeats int
	Currency     string
	Interval     string
	Rank         int
}

const (
	CodeStarter = "starter"
	CodePlus    = "plus"
	CodePro     = "pro"
	CodeMax     = "max"

	CurrencyUSD = "USD"
	Interval    = "month"
)

// Catalog is the fixed plan order (ascending rank). Every service uses the
// same four tiers: starter 499/12/12, plus 999/27/27, pro 1999/60/60,
// max 5999/200/200 (USD, monthly).
var Catalog = []Plan{
	{Code: CodeStarter, Name: "Starter", PriceCents: 499, AgentSeats: 12, MailboxSeats: 12, Currency: CurrencyUSD, Interval: Interval, Rank: 1},
	{Code: CodePlus, Name: "Plus", PriceCents: 999, AgentSeats: 27, MailboxSeats: 27, Currency: CurrencyUSD, Interval: Interval, Rank: 2},
	{Code: CodePro, Name: "Pro", PriceCents: 1999, AgentSeats: 60, MailboxSeats: 60, Currency: CurrencyUSD, Interval: Interval, Rank: 3},
	{Code: CodeMax, Name: "Max", PriceCents: 5999, AgentSeats: 200, MailboxSeats: 200, Currency: CurrencyUSD, Interval: Interval, Rank: 4},
}

// Normalize lowercases and trims a plan code.
func Normalize(code string) string {
	return strings.ToLower(strings.TrimSpace(code))
}

// Get returns the plan for a code.
func Get(code string) (Plan, bool) {
	normalized := Normalize(code)
	for _, plan := range Catalog {
		if plan.Code == normalized {
			return plan, true
		}
	}
	return Plan{}, false
}

// Valid reports whether code is a known plan code.
func Valid(code string) bool {
	_, ok := Get(code)
	return ok
}

// Rank returns the plan rank (1..4), or 0 for an unknown plan.
func Rank(code string) int {
	if plan, ok := Get(code); ok {
		return plan.Rank
	}
	return 0
}

// FormatUSD renders integer cents as a plain USD display string ("4.99").
func FormatUSD(cents int64) string {
	if cents < 0 {
		return "-" + FormatUSD(-cents)
	}
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}
