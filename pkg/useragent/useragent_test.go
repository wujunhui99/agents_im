package useragent

import (
	"strings"
	"testing"
)

const (
	chromeMac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	edgeWin   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 Edg/120.0.0.0"
	firefox   = "Mozilla/5.0 (X11; Linux x86_64; rv:121.0) Gecko/20100101 Firefox/121.0"
	iphone    = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.2 Mobile/15E148 Safari/604.1"
	android   = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36"
)

func TestDescribeDerivesStableLabels(t *testing.T) {
	cases := map[string]string{
		chromeMac:    "macOS · Chrome",
		edgeWin:      "Windows · Edge",
		firefox:      "Linux · Firefox",
		iphone:       "iPhone · Safari",
		android:      "Android · Chrome",
		"":           "",
		"curl/8.4.0": "",
	}
	for raw, want := range cases {
		if got := Describe(raw); got != want {
			t.Fatalf("Describe(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestDescribeNeverEchoesTheRawHeader(t *testing.T) {
	hostile := `<img src=x onerror=alert(1)> "quoted" 'single'`
	label := Describe(hostile + " Chrome/120.0.0.0")
	if strings.ContainsAny(label, "<>\"'") {
		t.Fatalf("label must not carry markup characters: %q", label)
	}
	if label != "Chrome" {
		t.Fatalf("label = %q, want Chrome", label)
	}
}

func TestPlatformReturnsCoarseToken(t *testing.T) {
	cases := map[string]string{
		chromeMac:     "macos",
		edgeWin:       "windows",
		firefox:       "linux",
		iphone:        "ios",
		android:       "android",
		"":            "web",
		"curl/8.4":    "web",
		"CrOS x86_64": "chromeos",
	}
	for raw, want := range cases {
		if got := Platform(raw); got != want {
			t.Fatalf("Platform(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestRawUserAgentStripsControlCharactersAndBoundsLength(t *testing.T) {
	sanitized := RawUserAgent("Mozilla/5.0\x00\x07 (Macintosh;\n Intel)\tChrome/120")
	if strings.ContainsAny(sanitized, "\x00\x07\n\t") {
		t.Fatalf("control characters survived: %q", sanitized)
	}
	if sanitized != "Mozilla/5.0 (Macintosh; Intel) Chrome/120" {
		t.Fatalf("sanitized = %q", sanitized)
	}
	long := strings.Repeat("a", MaxRawLength+50)
	if got := RawUserAgent(long); len([]rune(got)) != MaxRawLength {
		t.Fatalf("length = %d, want %d", len([]rune(got)), MaxRawLength)
	}
}
