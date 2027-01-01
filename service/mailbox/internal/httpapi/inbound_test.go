package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

func signInbound(t *testing.T, secret, timestamp string, raw []byte) string {
	t.Helper()
	mac := hmac.New(sha256.New, []byte(secret))
	if _, err := mac.Write([]byte(timestamp)); err != nil {
		t.Fatalf("hmac write timestamp: %v", err)
	}
	if _, err := mac.Write([]byte(".")); err != nil {
		t.Fatalf("hmac write separator: %v", err)
	}
	if _, err := mac.Write(raw); err != nil {
		t.Fatalf("hmac write body: %v", err)
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func inboundRequest(raw []byte) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/internal/inbound", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "message/rfc822")
	return req
}

func addValidSignature(t *testing.T, req *http.Request, timestamp string, raw []byte) {
	t.Helper()
	req.Header.Set("X-Mailbox-Timestamp", timestamp)
	req.Header.Set("X-Mailbox-Signature", signInbound(t, testInboundSecret, timestamp, raw))
}

func fixedTimestamp() string {
	return strconv.FormatInt(testHTTPNow.Unix(), 10)
}

type inboundTestResponse struct {
	Accepted  bool `json:"accepted"`
	Delivered int  `json:"delivered"`
	Ignored   int  `json:"ignored"`
}

func TestInboundValidSignatureStoresExactRawBytes(t *testing.T) {
	raw := append(
		[]byte("From: sender@example.com\r\nTo: alice@agtim.xyz\r\nSubject: exact\r\n\r\n"),
		0x00, 0xff, '\r', '\n', '\n', 'b', 'i', 'n', 'a', 'r', 'y',
	)
	app := &stubApp{
		inboundFn: func(context.Context, []byte) (service.InboundResult, error) {
			return service.InboundResult{Delivered: 2, Ignored: 1}, nil
		},
	}
	handler := newTestAPI(app, nil, nil).Handler()
	req := inboundRequest(raw)
	req.Header.Set("Content-Type", "application/octet-stream")
	// Deliberately omit Authorization and X-Mail-Owner-ID: only the HMAC protects
	// /internal/inbound.
	addValidSignature(t, req, fixedTimestamp(), raw)

	recorder := perform(handler, req)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d %s", recorder.Code, recorder.Body.String())
	}
	var response inboundTestResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode inbound response: %v", err)
	}
	if !response.Accepted || response.Delivered != 2 || response.Ignored != 1 {
		t.Fatalf("response = %#v", response)
	}
	if app.inboundCalls != 1 {
		t.Fatalf("inbound calls = %d, want 1", app.inboundCalls)
	}
	if !bytes.Equal(app.lastInboundRaw, raw) {
		t.Fatalf("application received %x, want exact raw bytes %x", app.lastInboundRaw, raw)
	}
	if strings.Contains(recorder.Body.String(), "alice@agtim.xyz") {
		t.Fatalf("inbound response leaked recipient addresses: %s", recorder.Body.String())
	}
}

func TestInboundTimestampWhitespaceIsTrimmedForHMAC(t *testing.T) {
	raw := []byte("From: sender@example.com\r\nTo: alice@agtim.xyz\r\nSubject: whitespace\r\n\r\nbody")
	timestamp := fixedTimestamp()
	app := &stubApp{}
	handler := newTestAPI(app, nil, nil).Handler()

	req := inboundRequest(raw)
	req.Header.Set("X-Mailbox-Timestamp", "  "+timestamp+"  ")
	// The signed message is strings.TrimSpace(timestamp) + "." + rawBody.
	req.Header.Set("X-Mailbox-Signature", signInbound(t, testInboundSecret, timestamp, raw))
	recorder := perform(handler, req)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d %s", recorder.Code, recorder.Body.String())
	}
	if app.inboundCalls != 1 {
		t.Fatalf("inbound calls = %d", app.inboundCalls)
	}
}

func TestInboundSignatureAndTimestampFailures(t *testing.T) {
	now := testHTTPNow.Unix()
	raw := []byte("From: sender@example.com\r\nTo: alice@agtim.xyz\r\n\r\nbody")
	timestamp := strconv.FormatInt(now, 10)

	cases := []struct {
		name      string
		timestamp string
		signature func() string
		wantCode  int
	}{
		{
			name:      "missing timestamp",
			signature: func() string { return signInbound(t, testInboundSecret, timestamp, raw) },
			wantCode:  http.StatusUnauthorized,
		},
		{
			name:      "missing signature",
			timestamp: timestamp,
			signature: func() string { return "" },
			wantCode:  http.StatusUnauthorized,
		},
		{
			name:      "empty timestamp",
			timestamp: "   ",
			signature: func() string { return signInbound(t, testInboundSecret, "", raw) },
			wantCode:  http.StatusUnauthorized,
		},
		{
			name:      "non-numeric timestamp",
			timestamp: "not-unix-seconds",
			signature: func() string { return signInbound(t, testInboundSecret, "not-unix-seconds", raw) },
			wantCode:  http.StatusUnauthorized,
		},
		{
			name:      "expired timestamp",
			timestamp: strconv.FormatInt(now-301, 10),
			signature: func() string {
				return signInbound(t, testInboundSecret, strconv.FormatInt(now-301, 10), raw)
			},
			wantCode: http.StatusUnauthorized,
		},
		{
			name:      "future timestamp",
			timestamp: strconv.FormatInt(now+301, 10),
			signature: func() string {
				return signInbound(t, testInboundSecret, strconv.FormatInt(now+301, 10), raw)
			},
			wantCode: http.StatusUnauthorized,
		},
		{
			name:      "wrong secret",
			timestamp: timestamp,
			signature: func() string { return signInbound(t, "different-test-secret", timestamp, raw) },
			wantCode:  http.StatusUnauthorized,
		},
		{
			name:      "tampered body",
			timestamp: timestamp,
			signature: func() string {
				return signInbound(t, testInboundSecret, timestamp, append(append([]byte{}, raw...), 'x'))
			},
			wantCode: http.StatusUnauthorized,
		},
		{
			name:      "invalid hex",
			timestamp: timestamp,
			signature: func() string { return "zz-not-hex" },
			wantCode:  http.StatusUnauthorized,
		},
		{
			name:      "too short hex",
			timestamp: timestamp,
			signature: func() string { return strings.Repeat("a", 62) },
			wantCode:  http.StatusUnauthorized,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := &stubApp{}
			handler := newTestAPI(app, nil, nil).Handler()
			req := inboundRequest(raw)
			if tc.timestamp != "" {
				req.Header.Set("X-Mailbox-Timestamp", tc.timestamp)
			}
			if signature := tc.signature(); signature != "" {
				req.Header.Set("X-Mailbox-Signature", signature)
			}
			recorder := perform(handler, req)
			if recorder.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (%s)", recorder.Code, tc.wantCode, recorder.Body.String())
			}
			envelope := decodeErrorEnvelope(t, recorder)
			if envelope.Error.Code != string(service.CodeUnauthenticated) {
				t.Fatalf("code = %q", envelope.Error.Code)
			}
			if app.inboundCalls != 0 {
				t.Fatalf("unauthorized webhook reached the application %d time(s)", app.inboundCalls)
			}
		})
	}
}

func TestInboundAcceptsTimestampAtSkewBoundary(t *testing.T) {
	raw := []byte("From: sender@example.com\r\nTo: alice@agtim.xyz\r\n\r\nbody")
	now := testHTTPNow.Unix()
	for _, offset := range []int64{-300, 300} {
		timestamp := strconv.FormatInt(now+offset, 10)
		app := &stubApp{}
		handler := newTestAPI(app, nil, nil).Handler()
		req := inboundRequest(raw)
		addValidSignature(t, req, timestamp, raw)
		recorder := perform(handler, req)
		if recorder.Code != http.StatusAccepted {
			t.Fatalf("offset %d status = %d %s", offset, recorder.Code, recorder.Body.String())
		}
		if app.inboundCalls != 1 {
			t.Fatalf("offset %d inbound calls = %d", offset, app.inboundCalls)
		}
	}
}

func TestInboundRequiresHMACEvenWithInternalBearer(t *testing.T) {
	raw := []byte("From: sender@example.com\r\nTo: alice@agtim.xyz\r\n\r\nbody")
	app := &stubApp{}
	handler := newTestAPI(app, nil, nil).Handler()
	req := authedRequest(http.MethodPost, "/internal/inbound", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "message/rfc822")
	recorder := perform(handler, req)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
	if app.inboundCalls != 0 {
		t.Fatal("inbound without HMAC reached the application")
	}
}

func TestInboundMaxRawBytesAndEmptyBody(t *testing.T) {
	t.Run("oversized", func(t *testing.T) {
		app := &stubApp{}
		handler := newTestAPI(app, nil, func(opts *Options) { opts.MaxRawBytes = 32 }).Handler()
		large := bytes.Repeat([]byte("x"), 33)
		req := inboundRequest(large)
		addValidSignature(t, req, fixedTimestamp(), large)
		recorder := perform(handler, req)
		if recorder.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413 (%s)", recorder.Code, recorder.Body.String())
		}
		if app.inboundCalls != 0 {
			t.Fatal("oversized body reached the application")
		}
	})

	t.Run("exactly at limit", func(t *testing.T) {
		app := &stubApp{}
		handler := newTestAPI(app, nil, func(opts *Options) { opts.MaxRawBytes = 32 }).Handler()
		atLimit := bytes.Repeat([]byte("x"), 32)
		req := inboundRequest(atLimit)
		addValidSignature(t, req, fixedTimestamp(), atLimit)
		recorder := perform(handler, req)
		if recorder.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want 202 (%s)", recorder.Code, recorder.Body.String())
		}
		if app.inboundCalls != 1 {
			t.Fatalf("inbound calls = %d", app.inboundCalls)
		}
	})

	t.Run("empty body with valid signature", func(t *testing.T) {
		app := &stubApp{}
		handler := newTestAPI(app, nil, nil).Handler()
		req := inboundRequest(nil)
		addValidSignature(t, req, fixedTimestamp(), nil)
		recorder := perform(handler, req)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (%s)", recorder.Code, recorder.Body.String())
		}
		if envelope := decodeErrorEnvelope(t, recorder); envelope.Error.Code != "INVALID_ARGUMENT" {
			t.Fatalf("code = %q", envelope.Error.Code)
		}
		if app.inboundCalls != 0 {
			t.Fatal("empty body reached the application")
		}
	})

	t.Run("empty body without signature", func(t *testing.T) {
		app := &stubApp{}
		handler := newTestAPI(app, nil, nil).Handler()
		req := inboundRequest(nil)
		req.Header.Set("X-Mailbox-Timestamp", fixedTimestamp())
		recorder := perform(handler, req)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", recorder.Code)
		}
	})
}

func TestInboundServiceErrorsMapToUnifiedEnvelope(t *testing.T) {
	raw := []byte("unreadable")

	t.Run("unreadable headers", func(t *testing.T) {
		app := &stubApp{
			inboundFn: func(context.Context, []byte) (service.InboundResult, error) {
				return service.InboundResult{}, &service.Error{
					Code:    service.CodeInvalidArgument,
					Message: "unable to parse message headers",
				}
			},
		}
		handler := newTestAPI(app, nil, nil).Handler()
		req := inboundRequest(raw)
		addValidSignature(t, req, fixedTimestamp(), raw)
		recorder := perform(handler, req)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", recorder.Code)
		}
		envelope := decodeErrorEnvelope(t, recorder)
		if envelope.Error.Code != "INVALID_ARGUMENT" || envelope.Error.Message != "unable to parse message headers" {
			t.Fatalf("envelope = %#v", envelope)
		}
	})

	t.Run("storage error hidden", func(t *testing.T) {
		app := &stubApp{
			inboundFn: func(context.Context, []byte) (service.InboundResult, error) {
				return service.InboundResult{}, errors.New("private database detail")
			},
		}
		handler := newTestAPI(app, nil, nil).Handler()
		req := inboundRequest(raw)
		addValidSignature(t, req, fixedTimestamp(), raw)
		recorder := perform(handler, req)
		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", recorder.Code)
		}
		if strings.Contains(recorder.Body.String(), "private database detail") {
			t.Fatalf("storage error leaked: %s", recorder.Body.String())
		}
	})
}

func TestInboundSignatureVerifierFailsClosedWithoutSecret(t *testing.T) {
	raw := []byte("body")
	timestamp := fixedTimestamp()
	api := newTestAPI(&stubApp{}, nil, func(opts *Options) { opts.InboundSecret = "" })
	if api.validSignature(timestamp, []byte(strings.Repeat("a", 32)), raw) {
		t.Fatal("empty inbound secret must never verify a signature")
	}
}
