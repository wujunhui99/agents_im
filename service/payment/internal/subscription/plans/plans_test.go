package plans

import "testing"

func TestCatalogIsFixedAndOrdered(t *testing.T) {
	want := []Plan{
		{Code: "starter", Name: "Starter", PriceCents: 499, AgentSeats: 12, MailboxSeats: 12, Currency: "USD", Interval: "month", Rank: 1},
		{Code: "plus", Name: "Plus", PriceCents: 999, AgentSeats: 27, MailboxSeats: 27, Currency: "USD", Interval: "month", Rank: 2},
		{Code: "pro", Name: "Pro", PriceCents: 1999, AgentSeats: 60, MailboxSeats: 60, Currency: "USD", Interval: "month", Rank: 3},
		{Code: "max", Name: "Max", PriceCents: 5999, AgentSeats: 200, MailboxSeats: 200, Currency: "USD", Interval: "month", Rank: 4},
	}
	if len(Catalog) != len(want) {
		t.Fatalf("catalog length = %d, want %d", len(Catalog), len(want))
	}
	for i, plan := range want {
		if Catalog[i] != plan {
			t.Fatalf("catalog[%d] = %+v, want %+v", i, Catalog[i], plan)
		}
		if got, ok := Get(plan.Code); !ok || got != plan {
			t.Fatalf("Get(%q) = %+v/%v", plan.Code, got, ok)
		}
		if Rank(plan.Code) != plan.Rank {
			t.Fatalf("Rank(%q) = %d", plan.Code, Rank(plan.Code))
		}
		if !Valid(plan.Code) {
			t.Fatalf("Valid(%q) = false", plan.Code)
		}
	}
	if _, ok := Get("enterprise"); ok || Valid("enterprise") || Rank("enterprise") != 0 {
		t.Fatal("unknown plan must not be valid")
	}
	if Normalize(" PRO ") != "pro" {
		t.Fatal("Normalize must trim and lowercase")
	}
	if FormatUSD(499) != "4.99" || FormatUSD(5999) != "59.99" {
		t.Fatalf("FormatUSD = %q/%q", FormatUSD(499), FormatUSD(5999))
	}
}
