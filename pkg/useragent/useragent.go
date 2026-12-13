// Package useragent turns a User-Agent header into a short, human-readable
// device label ("macOS · Chrome") for the login-device list.
//
// The label is assembled exclusively from the fixed constants below: the raw
// header is never echoed into it, so a hostile User-Agent cannot inject markup
// into the UI. RawUserAgent sanitizes the header for optional display/debugging
// by stripping control characters and bounding the length.
package useragent

import (
	"strings"
	"unicode"
)

// MaxRawLength bounds the stored raw User-Agent (rune count).
const MaxRawLength = 256

// MetadataKey is the gRPC metadata key the API gateway uses to forward the
// browser User-Agent to identity-rpc when a login creates its session record.
// Metadata (not the request body) keeps the value client-unspoofable: only the
// BFF handler writes it, and the client cannot set it through the JSON body.
const MetadataKey = "x-client-user-agent"

// maxLabelLength bounds the derived label.
const maxLabelLength = 64

// Describe returns the display label, e.g. "macOS · Chrome", "iPhone · Safari".
// An empty or unrecognized header yields "" (callers localize their own
// fallback rather than showing a hardcoded English string).
func Describe(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	label := strings.Join(nonEmpty(operatingSystem(raw), browser(raw)), " · ")
	return truncate(label, maxLabelLength)
}

// Platform returns a short, stable device token used as the legacy `device_type`
// JWT claim. It mirrors the coarse platform families (never the raw header), so
// sessions from different OSes no longer share the hardcoded "web" device.
func Platform(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "web"
	}
	switch operatingSystem(raw) {
	case "iPhone", "iPad":
		return "ios"
	case "Android":
		return "android"
	case "Windows":
		return "windows"
	case "macOS":
		return "macos"
	case "ChromeOS":
		return "chromeos"
	case "Linux":
		return "linux"
	default:
		return "web"
	}
}

// RawUserAgent sanitizes a raw header for storage/echo: control characters are
// dropped, whitespace is collapsed and the result is bounded.
func RawUserAgent(raw string) string {
	var builder strings.Builder
	builder.Grow(len(raw))
	lastSpace := false
	for _, r := range raw {
		if unicode.IsSpace(r) {
			if builder.Len() > 0 && !lastSpace {
				builder.WriteByte(' ')
			}
			lastSpace = true
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		builder.WriteRune(r)
		lastSpace = false
	}
	return truncate(strings.TrimSpace(builder.String()), MaxRawLength)
}

func operatingSystem(ua string) string {
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPod"):
		return "iPhone"
	case strings.Contains(ua, "iPad"):
		return "iPad"
	case strings.Contains(ua, "Android"):
		return "Android"
	case strings.Contains(ua, "Windows"):
		return "Windows"
	case strings.Contains(ua, "CrOS"):
		return "ChromeOS"
	case strings.Contains(ua, "Mac OS X"), strings.Contains(ua, "Macintosh"):
		return "macOS"
	case strings.Contains(ua, "Linux"):
		return "Linux"
	default:
		return ""
	}
}

func browser(ua string) string {
	switch {
	case strings.Contains(ua, "Edg/"), strings.Contains(ua, "Edge/"):
		return "Edge"
	case strings.Contains(ua, "OPR/"), strings.Contains(ua, "Opera"):
		return "Opera"
	case strings.Contains(ua, "Firefox/"), strings.Contains(ua, "FxiOS/"):
		return "Firefox"
	case strings.Contains(ua, "CriOS/"):
		return "Chrome"
	case strings.Contains(ua, "Chrome/"):
		return "Chrome"
	case strings.Contains(ua, "Safari/"):
		return "Safari"
	default:
		return ""
	}
}

func nonEmpty(values ...string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value != "" {
			result = append(result, value)
		}
	}
	return result
}

func truncate(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
