package signupattr

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"google.golang.org/grpc/metadata"
)

func TestNormalizeSanitizesTokensOriginAndReferrer(t *testing.T) {
	got := Attribution{
		SignupOrigin: " HTTPS://WWW.AGTIM.IO/register?x=1 ",
		UTMSource:    " Hacker News ",
		UTMMedium:    "launch",
		UTMCampaign:  "First-Users-2027-01",
		UTMContent:   "Show HN: 'agtim' -- agent mail!",
		UTMTerm:      "agent email",
		Referrer:     "https://user:pass@news.ycombinator.com/item?id=1&token=secret#frag",
	}.Normalize()

	if got.SignupOrigin != OriginAgtim {
		t.Fatalf("origin = %q, want %q", got.SignupOrigin, OriginAgtim)
	}
	if got.UTMSource != "hacker-news" || got.UTMCampaign != "first-users-2027-01" || got.UTMTerm != "agent-email" {
		t.Fatalf("tokens not normalized: %+v", got)
	}
	if strings.ContainsAny(got.UTMContent, "!") || strings.Contains(got.UTMContent, " ") || strings.ContainsAny(got.UTMTerm, " ") {
		t.Fatalf("tokens still contain unsafe characters: %+v", got)
	}
	if got.Referrer != "https://news.ycombinator.com/item" {
		t.Fatalf("referrer = %q, want credentials/query/fragment stripped", got.Referrer)
	}
	if len(got.UTMContent) > maxTokenLen || len(got.Referrer) > maxReferrerLen {
		t.Fatalf("length limits not enforced: %+v", got)
	}
}

func TestNormalizeOriginOnlyAcceptsKnownSignupOrigins(t *testing.T) {
	cases := map[string]string{
		"agtim.io":                      "agtim.io",
		"www.agtim.io":                  "agtim.io",
		"https://agtim.io":              "agtim.io",
		"mail.agtim.io":                 "mail.agtim.io",
		"https://mail.agtim.io/login":   "mail.agtim.io",
		"evil.example":                  "",
		"https://agtim.io.evil.example": "",
		"":                              "",
		"javascript:alert(1)":           "",
		"https://user@mail.agtim.io":    "mail.agtim.io",
	}
	for raw, want := range cases {
		if got := NormalizeOrigin(raw); got != want {
			t.Errorf("NormalizeOrigin(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestSanitizeReferrerRejectsNonHTTPAndStripsPII(t *testing.T) {
	for _, raw := range []string{
		"",
		"javascript:alert(1)",
		"mailto:alice@example.test",
		"not a url",
	} {
		if got := SanitizeReferrer(raw); got != "" {
			t.Errorf("SanitizeReferrer(%q) = %q, want empty", raw, got)
		}
	}
	long := "https://example.test/" + strings.Repeat("a", 400)
	if got := SanitizeReferrer(long); len(got) > maxReferrerLen {
		t.Fatalf("referrer length = %d, want <= %d", len(got), maxReferrerLen)
	}
}

func TestFromQueryReadsAndNormalizesAttribution(t *testing.T) {
	values := url.Values{}
	values.Set("utm_source", "Reddit")
	values.Set("utm_medium", "Community")
	values.Set("utm_campaign", "first-users-2027-01")
	values.Set("utm_content", "post 1")
	values.Set("utm_term", "ai agent email")
	values.Set("referrer", "https://www.reddit.com/r/selfhosted/comments/abc?utm_term=ignored#x")
	got := FromQuery(values)
	if got.UTMSource != "reddit" || got.UTMMedium != "community" || got.UTMContent != "post-1" || got.UTMTerm != "ai-agent-email" {
		t.Fatalf("FromQuery = %+v", got)
	}
	if got.Referrer != "https://www.reddit.com/r/selfhosted/comments/abc" {
		t.Fatalf("referrer = %q", got.Referrer)
	}
	if got.SignupOrigin != "" {
		t.Fatalf("FromQuery must not trust a client origin: %q", got.SignupOrigin)
	}
}

func TestContextValueAndOutgoingMetadataRoundTrip(t *testing.T) {
	attr := Attribution{
		SignupOrigin: "mail.agtim.io",
		UTMSource:    "youtube",
		UTMMedium:    "launch",
		UTMCampaign:  "first-users-2027-01",
		Referrer:     "https://example.test/video?id=1",
	}
	fromValue, ok := FromContext(WithContext(context.Background(), attr))
	if !ok || fromValue.SignupOrigin != "mail.agtim.io" || fromValue.UTMSource != "youtube" {
		t.Fatalf("context value round trip = %+v, ok=%v", fromValue, ok)
	}
	outgoing := WithOutgoingMetadata(context.Background(), attr)
	md, ok := metadata.FromOutgoingContext(outgoing)
	if !ok {
		t.Fatal("outgoing metadata missing")
	}
	incoming := metadata.NewIncomingContext(context.Background(), md)
	fromMetadata, ok := FromContext(incoming)
	if !ok || fromMetadata.UTMCampaign != "first-users-2027-01" || fromMetadata.Referrer != "https://example.test/video" {
		t.Fatalf("metadata round trip = %+v, ok=%v", fromMetadata, ok)
	}
	if _, ok := FromContext(context.Background()); ok {
		t.Fatal("empty context must not report attribution")
	}
}

func TestNormalizeIdempotentAndEmpty(t *testing.T) {
	if !(Attribution{}).Normalize().Empty() {
		t.Fatal("zero attribution must stay empty")
	}
	once := Attribution{UTMSource: "Hacker News", SignupOrigin: "mail.agtim.io"}.Normalize()
	if twice := once.Normalize(); twice != once {
		t.Fatalf("Normalize is not idempotent: %+v vs %+v", once, twice)
	}
}
