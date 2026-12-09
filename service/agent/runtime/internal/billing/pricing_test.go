package billing

import (
	"testing"
	"time"
)

func TestIsDeepSeekPeak(t *testing.T) {
	// 2026-12-09 is a Wednesday (Asia/Shanghai).
	day := func(hour, minute int) time.Time {
		return time.Date(2026, 12, 9, hour, minute, 0, 0, time.FixedZone("CST", 8*60*60))
	}
	cases := []struct {
		name string
		at   time.Time
		want bool
	}{
		{"peak-morning-start", day(9, 0), true},
		{"peak-morning-end", day(12, 0), false},
		{"midday-gap", day(13, 30), false},
		{"peak-afternoon-start", day(14, 0), true},
		{"peak-afternoon-end", day(18, 0), false},
		{"off-night", day(23, 0), false},
		{"weekend", time.Date(2026, 12, 12, 10, 0, 0, 0, time.FixedZone("CST", 8*60*60)), false},
	}
	for _, tc := range cases {
		if got := IsDeepSeekPeak(tc.at); got != tc.want {
			t.Fatalf("%s: IsDeepSeekPeak(%s) = %v, want %v", tc.name, tc.at, got, tc.want)
		}
	}
}

func TestDeepSeekRatesAndCachedCost(t *testing.T) {
	peakAt := time.Date(2026, 12, 9, 10, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	offAt := time.Date(2026, 12, 9, 20, 0, 0, 0, time.FixedZone("CST", 8*60*60))

	flash, ok := RatesFor("deepseek", "deepseek-flash", peakAt)
	if !ok || flash != deepSeekFlashPeak {
		t.Fatalf("flash peak = %+v, ok=%v", flash, ok)
	}
	if off, ok := RatesFor("deepseek", "deepseek-flash", offAt); !ok || off != deepSeekFlashOff {
		t.Fatalf("flash off = %+v, ok=%v", off, ok)
	}
	if pro, ok := RatesFor("deepseek", "deepseek-v4-pro", peakAt); !ok || pro != deepSeekProPeak {
		t.Fatalf("pro peak = %+v, ok=%v", pro, ok)
	}
	if _, ok := RatesFor("openai", "gpt-4o", peakAt); ok {
		t.Fatal("non-DeepSeek model must use the caller fallback rate")
	}

	// 122 prompt (no cache) + 22 completion at Flash peak:
	// 122*2386 + 22*9541 = 500994 -> ceil /1000 = 501 units.
	if got := flash.Cost(122, 22, 0); got != 501 {
		t.Fatalf("flash peak cost = %d, want 501", got)
	}
	// Cached 100 of 122 prompt: 22*2386 + 100*48 + 22*9541 = 267194 -> 268.
	if got := flash.Cost(122, 22, 100); got != 268 {
		t.Fatalf("flash cached cost = %d, want 268", got)
	}
	// One output token at Flash peak is 9.541 units, rounded up to 10.
	if got := flash.Cost(0, 1, 0); got != 10 {
		t.Fatalf("one completion token = %d, want 10", got)
	}
}
