package publicid

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestNewProducesRegisteredPublicIDs(t *testing.T) {
	for _, kind := range Kinds() {
		id, err := New(kind)
		if err != nil {
			t.Fatalf("New(%s): %v", kind, err)
		}
		gotKind, err := Parse(id)
		if err != nil {
			t.Fatalf("Parse(%q): %v", id, err)
		}
		if gotKind != kind {
			t.Fatalf("Parse(%q) kind = %q, want %q", id, gotKind, kind)
		}
		wantPrefix := string(kind) + "_"
		if !strings.HasPrefix(id, wantPrefix) {
			t.Fatalf("New(%s) = %q, want prefix %q", kind, id, wantPrefix)
		}
		if len(id) != prefixLen+1+BodyLen {
			t.Fatalf("New(%s) length = %d, want %d", kind, len(id), prefixLen+1+BodyLen)
		}
	}
}

func TestNewIsUniqueAndHighEntropy(t *testing.T) {
	const n = 10000
	seen := make(map[string]struct{}, n)
	for i := 0; i < n; i++ {
		id, err := New(KindMsg)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate public id after %d draws: %s", i, id)
		}
		seen[id] = struct{}{}
	}

	// Coarse entropy check: 22 base62 chars carry ~130 bits. A broken generator
	// (constant, counter, truncated) collapses the distinct body count.
	bodies := make(map[string]struct{}, n)
	for id := range seen {
		bodies[id[len(string(KindMsg))+1:]] = struct{}{}
	}
	if len(bodies) != n {
		t.Fatalf("distinct bodies = %d, want %d", len(bodies), n)
	}
}

func TestNewRejectsUnknownKind(t *testing.T) {
	if _, err := New(Kind("xyz")); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("New(xyz) error = %v, want ErrUnknownKind", err)
	}
}

func TestParseAndValidate(t *testing.T) {
	valid := "hum_" + strings.Repeat("0", 21) + "Z"
	if err := Validate(valid); err != nil {
		t.Fatalf("Validate(%q): %v", valid, err)
	}
	if kind, err := Parse(valid); err != nil || kind != KindHum {
		t.Fatalf("Parse(%q) = %q, %v", valid, kind, err)
	}

	invalid := []struct {
		name  string
		value string
	}{
		{"empty", ""},
		{"no underscore", "hum" + strings.Repeat("A", 22)},
		{"unknown prefix", "xyz_" + strings.Repeat("A", 22)},
		{"two-char prefix", "hu_" + strings.Repeat("A", 22)},
		{"four-char prefix", "humx_" + strings.Repeat("A", 22)},
		{"short body", "hum_" + strings.Repeat("A", 21)},
		{"long body", "hum_" + strings.Repeat("A", 23)},
		{"non base62 body", "hum_" + strings.Repeat("A", 21) + "-"},
		{"space in body", "hum_" + strings.Repeat("A", 21) + " "},
		{"uuid style", "hum_550e8400-e29b-41d4-a716-446655440000"},
		{"internal numeric", "1234567890"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if err := Validate(tc.value); !errors.Is(err, ErrMalformed) {
				t.Fatalf("Validate(%q) error = %v, want ErrMalformed", tc.value, err)
			}
			if _, err := Parse(tc.value); !errors.Is(err, ErrMalformed) {
				t.Fatalf("Parse(%q) error = %v, want ErrMalformed", tc.value, err)
			}
		})
	}
}

func TestParseIsCaseSensitive(t *testing.T) {
	valid := "hum_" + strings.Repeat("a", 22)
	if err := Validate(valid); err != nil {
		t.Fatalf("lowercase body must be valid: %v", err)
	}
	if err := Validate("HUM_" + strings.Repeat("a", 22)); !errors.Is(err, ErrMalformed) {
		t.Fatalf("uppercase prefix must be rejected, got %v", err)
	}
	if err := Validate("Hum_" + strings.Repeat("a", 22)); !errors.Is(err, ErrMalformed) {
		t.Fatalf("mixed-case prefix must be rejected, got %v", err)
	}

	// Same body, different case is a different id (no case folding anywhere).
	lower, err := newWithRand(bytes.NewReader(make([]byte, 16)), KindMsg)
	if err != nil {
		t.Fatalf("newWithRand: %v", err)
	}
	if err := Validate(strings.ToUpper(lower)); !errors.Is(err, ErrMalformed) {
		t.Fatalf("uppercase form of %q must be rejected, got %v", lower, err)
	}
}

// TestBase62MatchesSQLBackfill pins the Go encoder to migration 031's
// agents_im_base62_uuid output for the same 16 bytes. If either alphabet/order
// changes, ids minted by the app and ids backfilled by SQL would disagree.
func TestBase62MatchesSQLBackfill(t *testing.T) {
	if got, err := newBody(bytes.NewReader(make([]byte, 16))); err != nil || got != strings.Repeat("0", BodyLen) {
		t.Fatalf("base62(0) = %q, %v, want 22 zeros", got, err)
	}
	// SELECT agents_im_base62_uuid('ffffffff-ffff-ffff-ffff-ffffffffffff');
	if got, want := encodeBase62(bytes.Repeat([]byte{0xff}, 16)), "7n42DGM5Tflk9n8mt7Fhc7"; got != want {
		t.Fatalf("base62(0xff*16) = %q, want %q", got, want)
	}
	if got, err := newBody(bytes.NewReader(bytes.Repeat([]byte{0xff}, 16))); err != nil || got != "7n42DGM5Tflk9n8mt7Fhc7" {
		t.Fatalf("padded base62(0xff*16) = %q, %v", got, err)
	}
	// SELECT agents_im_base62_uuid('00000000-0000-0000-0000-000000000001');
	one := make([]byte, 16)
	one[15] = 1
	if got, err := newBody(bytes.NewReader(one)); err != nil || got != "0000000000000000000001" {
		t.Fatalf("base62(1) = %q, %v, want 0000000000000000000001", got, err)
	}
}

func TestNewBodyIsDeterministicAndPadded(t *testing.T) {
	// An all-zero 16-byte draw is a legal (though astronomically rare) random
	// value; it must still produce a fixed-width 22-character body.
	zero, err := newWithRand(bytes.NewReader(make([]byte, 16)), KindGrp)
	if err != nil {
		t.Fatalf("newWithRand(zero): %v", err)
	}
	if zero != "grp_"+strings.Repeat("0", BodyLen) {
		t.Fatalf("zero body = %q, want %q", zero, "grp_"+strings.Repeat("0", BodyLen))
	}

	// All-0xff is the maximum 16-byte value; it must fit in exactly 22 chars.
	maxBytes := bytes.Repeat([]byte{0xff}, 16)
	full, err := newWithRand(bytes.NewReader(maxBytes), KindMed)
	if err != nil {
		t.Fatalf("newWithRand(max): %v", err)
	}
	if len(full) != prefixLen+1+BodyLen {
		t.Fatalf("max body length = %d, want %d", len(full), prefixLen+1+BodyLen)
	}
	if strings.Contains(full, "_"+strings.Repeat("0", BodyLen)) {
		t.Fatalf("max body was padded: %q", full)
	}
}

func TestNewBodyRejectsShortRandomRead(t *testing.T) {
	if _, err := newWithRand(bytes.NewReader(make([]byte, 8)), KindHum); err == nil {
		t.Fatal("a short random read must fail")
	}
}

func TestRegistry(t *testing.T) {
	want := map[string]Kind{
		"hum": KindHum,
		"org": KindOrg,
		"grp": KindGrp,
		"msg": KindMsg,
		"med": KindMed,
		"agt": KindAgt,
		"bot": KindBot,
		"crd": KindCrd,
		"grt": KindGrt,
		"ctx": KindCtx,
		"mom": KindMom,
		"mcm": KindCmt,
	}
	got := Prefixes()
	if len(got) != len(want) {
		t.Fatalf("registry size = %d, want %d (%v)", len(got), len(want), got)
	}
	for prefix, kind := range want {
		if got[prefix] != kind {
			t.Fatalf("registry[%q] = %q, want %q", prefix, got[prefix], kind)
		}
		if registered, ok := LookupPrefix(prefix); !ok || registered != kind {
			t.Fatalf("LookupPrefix(%q) = %q, %v", prefix, registered, ok)
		}
	}
	if _, ok := LookupPrefix("conv"); ok {
		t.Fatal("conv_ must not be registered in Phase 1")
	}
}

func TestDeriveIsStableAndValid(t *testing.T) {
	first, err := Derive(KindHum, "1001")
	if err != nil {
		t.Fatalf("Derive: %v", err)
	}
	second, err := Derive(KindHum, "1001")
	if err != nil || second != first {
		t.Fatalf("Derive not deterministic: %q vs %q (err %v)", first, second, err)
	}
	if !IsPublicID(first) {
		t.Fatalf("derived id %q is not a valid public id", first)
	}
	if kind, err := Parse(first); err != nil || kind != KindHum {
		t.Fatalf("Parse(%q) = %q, %v", first, kind, err)
	}
	// Same body length and prefix contract as a crypto/rand id.
	if len(first) != prefixLen+1+BodyLen {
		t.Fatalf("derived length = %d, want %d", len(first), prefixLen+1+BodyLen)
	}
	// Different internal keys / kinds must not collide.
	other, err := Derive(KindHum, "1002")
	if err != nil || other == first {
		t.Fatalf("Derive(1002) = %q, %v; want a different id", other, err)
	}
	group, err := Derive(KindGrp, "1001")
	if err != nil || group == first {
		t.Fatalf("Derive(grp,1001) = %q, %v; want a different id", group, err)
	}
	if _, err := Derive(Kind("unknown"), "1"); err == nil {
		t.Fatal("an unregistered kind must fail")
	}
}
