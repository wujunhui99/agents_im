package money

import (
	"encoding/json"
	"testing"
	"time"
)

func TestParseUSDUsesIntegerCentsAndConfigurablePoints(t *testing.T) {
	cases := []struct {
		raw    string
		cents  int64
		amount string
		points int64
	}{
		{"1", 100, "1.00", 200},
		{"1.05", 105, "1.05", 210},
		{"19.90", 1990, "19.90", 3980},
		{"500", 50000, "500.00", 100000},
	}
	for _, tc := range cases {
		got, reason, ok := ParseUSD(tc.raw, 100, 50000, 200)
		if !ok {
			t.Fatalf("ParseUSD(%q) rejected: %s", tc.raw, reason)
		}
		if got.Cents != tc.cents || got.AmountUSD != tc.amount || got.Points != tc.points {
			t.Fatalf("ParseUSD(%q) = %+v", tc.raw, got)
		}
	}
}

func TestParseUSDRejectsInvalidAmounts(t *testing.T) {
	cases := []struct {
		raw    string
		reason AmountError
	}{
		{"", ReasonRequired},
		{"0.99", ReasonMin},
		{"500.01", ReasonMax},
		{"1.234", ReasonPrecision},
		{"-1", ReasonFormat},
		{"1e2", ReasonFormat},
		{"1,00", ReasonFormat},
		{"abc", ReasonFormat},
	}
	for _, tc := range cases {
		_, reason, ok := ParseUSD(tc.raw, 100, 50000, 200)
		if ok || reason != tc.reason {
			t.Fatalf("ParseUSD(%q) ok=%v reason=%q want %q", tc.raw, ok, reason, tc.reason)
		}
	}
}

func TestResolveTopUpLegacyCreditAmountIsRepricedAtCurrentRatio(t *testing.T) {
	// Old bundles sent points at 100 points/USD: 200 points == $2.00 -> 400 points at 200/USD.
	got, reason, ok := ResolveTopUp(nil, "200", 100, 50000, 200)
	if !ok {
		t.Fatalf("legacy amount rejected: %s", reason)
	}
	if got.Cents != 200 || got.AmountUSD != "2.00" || got.Points != 400 {
		t.Fatalf("legacy conversion = %+v", got)
	}
	if _, reason, ok := ResolveTopUp(nil, "120", 100, 50000, 200); ok || reason != ReasonPrecision {
		t.Fatalf("legacy 120 points must be precision error, got ok=%v %q", ok, reason)
	}
	numberAmount, reason, ok := ResolveTopUp(json.Number("1.05"), nil, 100, 50000, 200)
	if !ok || numberAmount.Cents != 105 {
		t.Fatalf("json.Number amount: %+v %q %v", numberAmount, reason, ok)
	}
	if got, _, ok := ResolveTopUp("1.00", "999", 100, 50000, 200); !ok || got.Cents != 100 {
		t.Fatalf("amount_usd must win over credit_amount: %+v %v", got, ok)
	}
}

func TestRateUSDToCNYAt670RoundsHalfUpToTwoDecimals(t *testing.T) {
	rate, err := ParseRate("6.70")
	if err != nil {
		t.Fatal(err)
	}
	if rate.String() != "6.70" {
		t.Fatalf("rate text = %q", rate.String())
	}
	cases := []struct {
		usdCents int64
		cnyCents int64
		text     string
	}{
		{100, 670, "6.70"},
		{105, 704, "7.04"}, // 7.035 -> 7.04 half-up
		{5, 34, "0.34"},    // 0.335 -> 0.34
		{1990, 13333, "133.33"},
		{5990, 40133, "401.33"},
	}
	for _, tc := range cases {
		got, err := rate.CNYFromUSDCents(tc.usdCents)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.cnyCents || FormatCents(got) != tc.text {
			t.Fatalf("CNY(%d) = %d (%s), want %d (%s)", tc.usdCents, got, FormatCents(got), tc.cnyCents, tc.text)
		}
	}
	if _, err := ParseRate("0"); err == nil {
		t.Fatal("zero rate must be rejected")
	}
	if _, err := ParseRate("abc"); err == nil {
		t.Fatal("non-numeric rate must be rejected")
	}
}

func TestRateIsConfigurableNotHardcoded(t *testing.T) {
	rate, err := ParseRate("7.10")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := rate.CNYFromUSDCents(100)
	if got != 710 || FormatCents(got) != "7.10" {
		t.Fatalf("configured rate not used: %d", got)
	}
}

func TestPointsToUSD(t *testing.T) {
	if got, err := PointsToUSD(1000, 200); err != nil || got != "5.00" {
		t.Fatalf("PointsToUSD(1000,200) = %q, %v", got, err)
	}
	if got, err := PointsToUSD(12000, 200); err != nil || got != "60.00" {
		t.Fatalf("PointsToUSD(12000,200) = %q, %v", got, err)
	}
	if _, err := PointsToUSD(1, 0); err == nil {
		t.Fatal("points_per_usd=0 must error")
	}
}

func TestTopUpExpiryAdds36MonthsWithUTCClamp(t *testing.T) {
	if got := AddMonthsUTC(time.Date(2023, 1, 31, 12, 0, 0, 0, time.UTC), 1); got.Format(time.RFC3339) != "2023-02-28T12:00:00Z" {
		t.Fatalf("addMonths clamp = %s", got)
	}
	if got := AddMonthsUTC(time.Date(2024, 1, 31, 0, 0, 0, 0, time.UTC), 1); got.Format(time.RFC3339) != "2024-02-29T00:00:00Z" {
		t.Fatalf("leap addMonths = %s", got)
	}
	now := time.Date(2026, 5, 10, 8, 30, 0, 0, time.UTC)
	if got := TopUpExpiresAt(now); got.Format(time.RFC3339) != "2029-05-10T08:30:00Z" {
		t.Fatalf("36 month expiry = %s", got)
	}
}

func TestSubscriptionPlansMatchLegacyPrices(t *testing.T) {
	starter, ok := ResolveSubscriptionPlan(" Starter ")
	if !ok || starter.PriceUSD != "19.90" || starter.PriceUSDCents != 1990 || starter.Credits != 4000 {
		t.Fatalf("starter = %+v %v", starter, ok)
	}
	pro, ok := ResolveSubscriptionPlan("pro")
	if !ok || pro.PriceUSD != "59.90" || pro.PriceUSDCents != 5990 || pro.Credits != 12000 {
		t.Fatalf("pro = %+v %v", pro, ok)
	}
	if _, ok := ResolveSubscriptionPlan("enterprise"); ok {
		t.Fatal("unknown plan accepted")
	}
}
