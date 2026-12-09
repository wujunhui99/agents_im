package billing

import "testing"

func TestParseAmount4(t *testing.T) {
	cases := []struct {
		value string
		want  int64
		ok    bool
	}{
		{"5", 50000, true},
		{"5.5", 55000, true},
		{"5.0001", 50001, true},
		{"0", 0, true},
		{"0.0000", 0, true},
		{" 1.2345 ", 12345, true},
		{"", 0, false},
		{"-1", 0, false},
		{"1.23456", 0, false},
		{"abc", 0, false},
		{"1.2.3", 0, false},
	}
	for _, tc := range cases {
		got, err := ParseAmount4(tc.value)
		if tc.ok && err != nil {
			t.Fatalf("ParseAmount4(%q) error: %v", tc.value, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("ParseAmount4(%q) = %d, want error", tc.value, got)
		}
		if tc.ok && got != tc.want {
			t.Fatalf("ParseAmount4(%q) = %d, want %d", tc.value, got, tc.want)
		}
	}
}

func TestFormatAmount4(t *testing.T) {
	cases := map[int64]string{
		0: "0.0000", 1: "0.0001", 12345: "1.2345", 50000: "5.0000", 1000000: "100.0000",
	}
	for input, want := range cases {
		if got := FormatAmount4(input); got != want {
			t.Fatalf("FormatAmount4(%d) = %q, want %q", input, got, want)
		}
	}
}

func TestCostRoundsUpAndHandlesZeroUsage(t *testing.T) {
	// 0.5 credits / 1K prompt, 1.5 / 1K completion in 4-decimal units.
	promptPrice := int64(5000)
	completionPrice := int64(15000)
	if got := Cost(0, 0, promptPrice, completionPrice); got != 0 {
		t.Fatalf("zero usage cost = %d, want 0", got)
	}
	// 1 token at 0.5/1K = 0.0005 credits = 5 units of 1/10000.
	if got := Cost(1, 0, promptPrice, completionPrice); got != 5 {
		t.Fatalf("one prompt token cost = %d, want 5", got)
	}
	if got := Cost(1000, 0, promptPrice, completionPrice); got != 5000 {
		t.Fatalf("1000 prompt tokens cost = %d, want 5000", got)
	}
	if got := Cost(500, 1000, promptPrice, completionPrice); got != 17500 {
		t.Fatalf("mixed cost = %d, want 17500", got)
	}
}

func TestSettle(t *testing.T) {
	cases := []struct {
		reserved, actual, charged, refund, extra int64
	}{
		{50000, 0, 0, 50000, 0},
		{50000, 12345, 12345, 37655, 0},
		{50000, 50000, 50000, 0, 0},
		{50000, 60000, 50000, 0, 10000},
	}
	for _, tc := range cases {
		got := Settle(tc.reserved, tc.actual)
		if got.Charged != tc.charged || got.Refund != tc.refund || got.Extra != tc.extra {
			t.Fatalf("Settle(%d, %d) = %+v, want charged=%d refund=%d extra=%d",
				tc.reserved, tc.actual, got, tc.charged, tc.refund, tc.extra)
		}
	}
}
