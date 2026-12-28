package service

import (
	"encoding/base64"
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func requireServiceError(t *testing.T, err error, code Code, field string) *Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %s error, got nil", code)
	}
	var domainErr *Error
	if !errors.As(err, &domainErr) {
		t.Fatalf("error %v is not *service.Error", err)
	}
	if domainErr.Code != code {
		t.Fatalf("error code = %q, want %q (err: %v)", domainErr.Code, code, err)
	}
	if domainErr.Field != field {
		t.Fatalf("error field = %q, want %q (err: %v)", domainErr.Field, field, err)
	}
	return domainErr
}

func TestNormalizePrefixAcceptsValidPrefixes(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"clink-test", "clink-test"},
		{"  clink-test  ", "clink-test"},
		{"abc", "abc"},
		{"a1b", "a1b"},
		{"a.b", "a.b"},
		{"a_b", "a_b"},
		{"a-b", "a-b"},
		{"0a0", "0a0"},
		{"abc.def_ghi-123", "abc.def_ghi-123"},
		{strings.Repeat("a", 32), strings.Repeat("a", 32)},
	}
	for _, tc := range cases {
		got, err := NormalizePrefix(tc.input)
		if err != nil {
			t.Errorf("NormalizePrefix(%q): %v", tc.input, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizePrefix(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestNormalizePrefixRejectsInvalidPrefixes(t *testing.T) {
	invalid := []string{
		"",
		"   ",
		"ab",
		strings.Repeat("a", 33),
		"Abc",
		"abcDEF",
		"ab c",
		"ab@c",
		"ab/c",
		"ab+c",
		".abc",
		"abc.",
		"_abc",
		"abc_",
		"-abc",
		"abc-",
		"ab..c",
		"a..b..c",
		"aéé",
	}
	for reserved := range reservedPrefixes {
		invalid = append(invalid, reserved)
	}
	for _, input := range invalid {
		_, err := NormalizePrefix(input)
		requireServiceError(t, err, CodeInvalidArgument, "prefix")
	}
}

func TestValidAgentID(t *testing.T) {
	valid := []string{
		"agt_a",
		"agt_TESTPUBLICID000000000",
		"agt_abc-def_123",
		"agt_" + strings.Repeat("A", 64),
		"  agt_trimmed  ",
	}
	for _, id := range valid {
		if !ValidAgentID(id) {
			t.Errorf("ValidAgentID(%q) = false, want true", id)
		}
	}
	invalid := []string{
		"",
		"agt_",
		"hum_abc",
		"AGT_abc",
		"agt_" + strings.Repeat("a", 65),
		"agt_a b",
		"agt_a/b",
		"agt_a@b",
	}
	for _, id := range invalid {
		if ValidAgentID(id) {
			t.Errorf("ValidAgentID(%q) = true, want false", id)
		}
	}
}

func TestMessageIDRoundTrip(t *testing.T) {
	id := uuid.New()
	external := ExternalMessageID(id)
	if !strings.HasPrefix(external, messageIDPrefix) {
		t.Fatalf("external id %q has no msg_ prefix", external)
	}
	if len(external) != len(messageIDPrefix)+32 {
		t.Fatalf("external id %q length = %d", external, len(external))
	}
	if strings.Contains(external, "-") {
		t.Fatalf("external id %q unexpectedly contains hyphens", external)
	}
	parsed, ok := ParseMessageID(external)
	if !ok || parsed != id {
		t.Fatalf("ParseMessageID(%q) = %v, %v; want %v, true", external, parsed, ok, id)
	}
	if parsed, ok := ParseMessageID("msg_" + id.String()); !ok || parsed != id {
		t.Fatalf("hyphenated message id rejected")
	}
	for _, invalid := range []string{
		"",
		"msg_",
		id.String(),
		"msg_" + strings.Repeat("a", 31),
		"msg_" + strings.Repeat("a", 33),
		"msg_" + strings.Repeat("z", 32),
		"other_" + strings.Repeat("a", 32),
		"msg_" + id.String() + "x",
	} {
		if _, ok := ParseMessageID(invalid); ok {
			t.Errorf("ParseMessageID(%q) accepted an invalid id", invalid)
		}
	}
}

func TestCursorRoundTrip(t *testing.T) {
	for _, seq := range []int64{1, 2, 42, 1 << 40, math.MaxInt64} {
		cursor := encodeCursor(seq)
		got, err := decodeCursor(cursor)
		if err != nil {
			t.Fatalf("decodeCursor(%q): %v", cursor, err)
		}
		if got != seq {
			t.Fatalf("cursor round trip = %d, want %d", got, seq)
		}
	}
	padded := base64.URLEncoding.EncodeToString([]byte("seq:7"))
	if got, err := decodeCursor(padded); err != nil || got != 7 {
		t.Fatalf("padded cursor = %d, %v; want 7, nil", got, err)
	}
}

func TestCursorRejectsInvalidValues(t *testing.T) {
	encode := func(value string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(value))
	}
	invalid := []string{
		"",
		"not base64!",
		encode(""),
		encode("seq:"),
		encode("seq:0"),
		encode("seq:-1"),
		encode("seq:+1"),
		encode("seq:abc"),
		encode("seq: 1"),
		encode("seq:1x"),
		encode("other:1"),
		encode("seq:18446744073709551616"),
		strings.Repeat("a", maxCursorLength+1),
	}
	for _, cursor := range invalid {
		if _, err := decodeCursor(cursor); err == nil {
			t.Errorf("decodeCursor(%q) accepted an invalid cursor", cursor)
		}
	}
	if got, err := decodeCursor(encode("seq:" + strconv.FormatInt(math.MaxInt64, 10))); err != nil || got != math.MaxInt64 {
		t.Errorf("max int cursor = %d, %v", got, err)
	}
}
