package server

import (
	"net/http/httptest"
	"testing"

	"github.com/wujunhui99/agents_im/service/auth/internal/http/config"
)

func TestSocialSignupAttributionDerivesOriginFromValidatedReturnOrigin(t *testing.T) {
	s := &Server{cfg: config.Config{WebBaseURL: "https://agtim.io", MailWebBaseURL: "https://mail.agtim.io"}}

	req := httptest.NewRequest("GET", "/c/auth/google/start?utm_source=YouTube&utm_medium=launch&utm_campaign=first-users-2027-01&referrer=https%3A%2F%2Fexample.test%2Fvideo%3Ftoken%3Dsecret&signup_origin=evil.example", nil)
	attr := s.socialSignupAttribution(req, "https://mail.agtim.io")
	if attr.SignupOrigin != "mail.agtim.io" {
		t.Fatalf("origin = %q, want mail.agtim.io (derived from validated return origin)", attr.SignupOrigin)
	}
	if attr.UTMSource != "youtube" || attr.UTMMedium != "launch" || attr.UTMCampaign != "first-users-2027-01" {
		t.Fatalf("utm fields = %+v", attr)
	}
	if attr.Referrer != "https://example.test/video" {
		t.Fatalf("referrer = %q, want stripped", attr.Referrer)
	}
}

func TestSocialSignupAttributionDefaultsToMainWebOrigin(t *testing.T) {
	s := &Server{cfg: config.Config{WebBaseURL: "https://agtim.io"}}
	req := httptest.NewRequest("GET", "/c/auth/github/start", nil)
	if got := s.socialSignupAttribution(req, "").SignupOrigin; got != "agtim.io" {
		t.Fatalf("default origin = %q, want agtim.io", got)
	}
}
