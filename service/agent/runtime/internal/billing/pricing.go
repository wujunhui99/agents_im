package billing

import (
	"fmt"
	"strings"
	"time"
)

// DeepSeek list prices are denominated in CNY per 1M tokens. The platform sells
// credits at roughly 200 credits per USD, and targets provider cost at 25% of
// revenue. Rates below are the resulting 1/10000-credit price per 1K tokens,
// rounded up so a non-zero call can never be billed below the target.
//
// Source prices (2026-12-09, DeepSeek V4.1 pricing):
//
//	deepseek-flash: cache hit 0.04/0.02, cache miss 2/1, output 8/4 CNY per 1M
//	deepseek-v4-pro: cache hit 0.30/0.15, cache miss 9/4.5, output 27/13.5 CNY per 1M
//
// FX 6.7081 CNY/USD; off-peak is 50% of peak. The rounded rates below use the
// 25% target and 200 credits/USD. Keep these in sync with the billing doc.
type Rate struct {
	CacheHitPer1K   int64
	CacheMissPer1K  int64
	CompletionPer1K int64
}

var (
	deepSeekFlashPeak = Rate{CacheHitPer1K: 48, CacheMissPer1K: 2386, CompletionPer1K: 9541}
	deepSeekFlashOff  = Rate{CacheHitPer1K: 24, CacheMissPer1K: 1193, CompletionPer1K: 4771}
	deepSeekProPeak   = Rate{CacheHitPer1K: 358, CacheMissPer1K: 10734, CompletionPer1K: 32200}
	deepSeekProOff    = Rate{CacheHitPer1K: 179, CacheMissPer1K: 5367, CompletionPer1K: 16100}
)

// PriceTable is the configurable DeepSeek rate card. Values are
// 1/10000-credit units per 1K tokens. The zero value is invalid; use
// DefaultPriceTable or PriceTableFromEnv.
type PriceTable struct {
	FlashPeak Rate
	FlashOff  Rate
	ProPeak   Rate
	ProOff    Rate
}

// DefaultPriceTable returns the 25%-cost card shipped with the runtime.
func DefaultPriceTable() PriceTable {
	return PriceTable{
		FlashPeak: deepSeekFlashPeak,
		FlashOff:  deepSeekFlashOff,
		ProPeak:   deepSeekProPeak,
		ProOff:    deepSeekProOff,
	}
}

// PriceTableFromEnv reads the twelve optional rate overrides from env. Missing
// or invalid values keep their default, so a partial ConfigMap is safe. Each
// value is 1/10000-credit units per 1K tokens.
func PriceTableFromEnv(getenv func(string) string) PriceTable {
	t := DefaultPriceTable()
	read := func(name string, dst *int64) {
		if getenv == nil {
			return
		}
		raw := getenv(name)
		if raw == "" {
			return
		}
		var v int64
		if _, err := fmt.Sscan(raw, &v); err == nil && v >= 0 && v <= 1_000_000_000 {
			*dst = v
		}
	}
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_FLASH_PEAK_CACHE_HIT", &t.FlashPeak.CacheHitPer1K)
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_FLASH_PEAK_CACHE_MISS", &t.FlashPeak.CacheMissPer1K)
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_FLASH_PEAK_COMPLETION", &t.FlashPeak.CompletionPer1K)
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_FLASH_OFF_CACHE_HIT", &t.FlashOff.CacheHitPer1K)
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_FLASH_OFF_CACHE_MISS", &t.FlashOff.CacheMissPer1K)
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_FLASH_OFF_COMPLETION", &t.FlashOff.CompletionPer1K)
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_PRO_PEAK_CACHE_HIT", &t.ProPeak.CacheHitPer1K)
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_PRO_PEAK_CACHE_MISS", &t.ProPeak.CacheMissPer1K)
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_PRO_PEAK_COMPLETION", &t.ProPeak.CompletionPer1K)
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_PRO_OFF_CACHE_HIT", &t.ProOff.CacheHitPer1K)
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_PRO_OFF_CACHE_MISS", &t.ProOff.CacheMissPer1K)
	read("AGENT_RUNTIME_PRICE_DEEPSEEK_PRO_OFF_COMPLETION", &t.ProOff.CompletionPer1K)
	return t
}

// Cost returns the charge in 1/10000-credit units for a usage split. cached is a
// subset of promptTokens and receives the cache-hit rate; the remainder uses
// the cache-miss rate. Rounding is up, as in Cost.
func (r Rate) Cost(promptTokens, completionTokens, cachedTokens int) int64 {
	if promptTokens < 0 {
		promptTokens = 0
	}
	if completionTokens < 0 {
		completionTokens = 0
	}
	if cachedTokens < 0 {
		cachedTokens = 0
	}
	if cachedTokens > promptTokens {
		cachedTokens = promptTokens
	}
	miss := promptTokens - cachedTokens
	numerator := int64(miss)*r.CacheMissPer1K +
		int64(cachedTokens)*r.CacheHitPer1K +
		int64(completionTokens)*r.CompletionPer1K
	if numerator <= 0 {
		return 0
	}
	return (numerator + 999) / 1000
}

// RatesFor returns the provider/model rate for at. Models outside the known
// DeepSeek table fall back to the caller's configured two-price rate.
func RatesFor(provider, model string, at time.Time) (Rate, bool) {
	return DefaultPriceTable().RatesFor(provider, model, at)
}

// RatesFor resolves a model against this table.
func (t PriceTable) RatesFor(provider, model string, at time.Time) (Rate, bool) {
	name := strings.ToLower(strings.TrimSpace(model))
	if !strings.Contains(name, "deepseek") {
		return Rate{}, false
	}
	peak := IsDeepSeekPeak(at)
	switch {
	case strings.Contains(name, "pro"):
		if peak {
			return t.ProPeak, true
		}
		return t.ProOff, true
	case strings.Contains(name, "flash"), strings.Contains(name, "chat"):
		if peak {
			return t.FlashPeak, true
		}
		return t.FlashOff, true
	default:
		// Unknown DeepSeek model: use Flash pricing rather than silently
		// charging a different provider's fallback.
		if peak {
			return t.FlashPeak, true
		}
		return t.FlashOff, true
	}
}

// IsDeepSeekPeak reports DeepSeek's peak window: 09:00-12:00 and 14:00-18:00
// Asia/Shanghai, Monday-Friday. Chinese public holidays are not modelled yet;
// weekend and off-hours are off-peak. Billing this as peak would be the safe
// direction for the 25% floor, so callers may opt into flat peak if needed.
func IsDeepSeekPeak(at time.Time) bool {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("CST", 8*60*60)
	}
	t := at.In(loc)
	if t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
		return false
	}
	h := t.Hour()
	return (h >= 9 && h < 12) || (h >= 14 && h < 18)
}
