package service

import (
	"encoding/base64"
	"errors"
	"math"
	"os"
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
	for _, input := range invalid {
		_, err := NormalizePrefix(input)
		requireServiceError(t, err, CodeInvalidArgument, "prefix")
	}
}

func TestPublicReservedPrefixesAreExactlyAbuseAndPostmaster(t *testing.T) {
	want := []string{"abuse", "postmaster"}
	if len(publicReservedPrefixes) != len(want) {
		t.Fatalf("public reserved prefix count = %d, want %d (%v)", len(publicReservedPrefixes), len(want), want)
	}
	for _, prefix := range want {
		if _, ok := publicReservedPrefixes[prefix]; !ok {
			t.Errorf("public reserved prefixes missing %q", prefix)
		}
	}
	for prefix := range privateReservedPrefixes {
		if _, ok := publicReservedPrefixes[prefix]; ok {
			t.Errorf("private reserved prefix %q must not be in the public set", prefix)
		}
	}
}

func TestPrivateReservedPrefixesRetainExistingSystemNames(t *testing.T) {
	want := map[string]struct{}{
		"admin":         {},
		"administrator": {},
		"noreply":       {},
		"no-reply":      {},
		"root":          {},
		"support":       {},
		"mailer-daemon": {},
		"security":      {},
		"hostmaster":    {},
		"webmaster":     {},
		"www":           {},
		"mail":          {},
		"system":        {},
		"daemon":        {},
	}
	if len(privateReservedPrefixes) != len(want) {
		t.Fatalf("private reserved prefix count = %d, want %d", len(privateReservedPrefixes), len(want))
	}
	for prefix := range want {
		if _, ok := privateReservedPrefixes[prefix]; !ok {
			t.Errorf("private reserved prefixes missing existing system name %q", prefix)
		}
	}
	for prefix := range privateReservedPrefixes {
		if _, ok := want[prefix]; !ok {
			t.Errorf("unexpected private reserved prefix %q", prefix)
		}
	}
}

func TestNormalizePrefixRejectsPublicAndPrivateReservedPrefixes(t *testing.T) {
	for prefix := range publicReservedPrefixes {
		_, err := NormalizePrefix(prefix)
		domainErr := requireServiceError(t, err, CodeInvalidArgument, "prefix")
		if domainErr.Message != "prefix is reserved" {
			t.Errorf("NormalizePrefix(%q) message = %q, want %q", prefix, domainErr.Message, "prefix is reserved")
		}
	}
	for prefix := range privateReservedPrefixes {
		_, err := NormalizePrefix(prefix)
		domainErr := requireServiceError(t, err, CodeInvalidArgument, "prefix")
		if domainErr.Message != "prefix is reserved" {
			t.Errorf("NormalizePrefix(%q) message = %q, want %q", prefix, domainErr.Message, "prefix is reserved")
		}
	}
	// Trimming still happens before the reserved check, and case or separator
	// variants keep their existing semantics: uppercase is rejected by shape,
	// while other separators are ordinary characters that never alias a
	// reserved name.
	_, err := NormalizePrefix("  postmaster  ")
	domainErr := requireServiceError(t, err, CodeInvalidArgument, "prefix")
	if domainErr.Message != "prefix is reserved" {
		t.Errorf("trimmed reserved prefix message = %q, want %q", domainErr.Message, "prefix is reserved")
	}
	for _, input := range []string{"Abuse", "Postmaster", "ADMIN"} {
		domainErr := requireServiceError(t, normalizePrefixErr(input), CodeInvalidArgument, "prefix")
		if domainErr.Message == "prefix is reserved" {
			t.Errorf("NormalizePrefix(%q) should still reject uppercase by its shape rule", input)
		}
	}
	for _, accepted := range []string{"post-master", "post.master", "post_master", "no.reply", "no_reply", "abuse1", "my-postmaster"} {
		got, err := NormalizePrefix(accepted)
		if err != nil {
			t.Errorf("NormalizePrefix(%q) unexpectedly rejected: %v", accepted, err)
			continue
		}
		if got != accepted {
			t.Errorf("NormalizePrefix(%q) = %q, want %q", accepted, got, accepted)
		}
	}
	for _, reserved := range []string{"noreply", "no-reply"} {
		domainErr := requireServiceError(t, normalizePrefixErr(reserved), CodeInvalidArgument, "prefix")
		if domainErr.Message != "prefix is reserved" {
			t.Errorf("NormalizePrefix(%q) message = %q, want %q", reserved, domainErr.Message, "prefix is reserved")
		}
	}
}

func TestNoCountryOrBrandNamesWereAddedAsReservedPrefixes(t *testing.T) {
	for _, name := range []string{
		"usa", "chn", "china", "google", "gmail", "microsoft", "apple",
		"amazon", "meta", "alibaba", "tencent", "facebook",
	} {
		if _, ok := publicReservedPrefixes[name]; ok {
			t.Errorf("country/brand name %q must not be in public reserved prefixes", name)
		}
		if _, ok := privateReservedPrefixes[name]; ok {
			t.Errorf("country/brand name %q must not be in private reserved prefixes", name)
		}
		if got, err := NormalizePrefix(name); err != nil || got != name {
			t.Errorf("NormalizePrefix(%q) = %q, %v; want accepted", name, got, err)
		}
	}
}

func normalizePrefixErr(raw string) error {
	_, err := NormalizePrefix(raw)
	return err
}

func TestREADMEOnlyPublishesPublicReservedPrefixes(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatalf("read mailbox README: %v", err)
	}
	content := string(readme)
	const marker = "**Reserved-prefix policy.**"
	start := strings.Index(content, marker)
	if start < 0 {
		t.Fatal("mailbox README is missing the reserved-prefix policy section")
	}
	section := content[start:]
	if end := strings.Index(section, "\n\n"); end >= 0 {
		section = section[:end]
	}
	for _, public := range []string{"`abuse`", "`postmaster`"} {
		if !strings.Contains(section, public) {
			t.Errorf("README reserved-prefix policy must publish %s", public)
		}
	}
	if !strings.Contains(section, "Additional internal/system names") {
		t.Error("README reserved-prefix policy must mention additional internal/system names may be reserved")
	}
	for private := range privateReservedPrefixes {
		if strings.Contains(section, "`"+private+"`") {
			t.Errorf("README reserved-prefix policy must not enumerate private reserved prefix %q", private)
		}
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
