package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

const maxTimestampSkewSeconds = 300

var errPayloadTooLarge = errors.New("request body too large")

func (a *API) handleInbound(w http.ResponseWriter, r *http.Request) {
	timestamp, timestampOK := a.validTimestamp(r.Header.Get("X-Mailbox-Timestamp"))
	signatureHex := strings.TrimSpace(r.Header.Get("X-Mailbox-Signature"))
	signature, signatureOK := decodeSignature(signatureHex)
	if !timestampOK || !signatureOK {
		writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "invalid or expired inbound signature", "")
		return
	}

	raw, err := readInboundBody(w, r.Body, a.maxRawBytes)
	if err != nil {
		if errors.Is(err, errPayloadTooLarge) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, string(service.CodeInvalidArgument), "request body too large", "")
			return
		}
		writeAPIError(w, http.StatusBadRequest, string(service.CodeInvalidArgument), "unable to read request body", "")
		return
	}
	if !a.validSignature(timestamp, signature, raw) {
		writeAPIError(w, http.StatusUnauthorized, string(service.CodeUnauthenticated), "invalid or expired inbound signature", "")
		return
	}
	if len(raw) == 0 {
		writeAPIError(w, http.StatusBadRequest, string(service.CodeInvalidArgument), "empty message body", "")
		return
	}

	result, err := a.app.Inbound(r.Context(), raw)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, inboundResponse{
		Accepted:  true,
		Delivered: result.Delivered,
		Ignored:   result.Ignored,
	})
}

// validTimestamp checks the Unix-seconds timestamp and returns the exact
// trimmed string that must be covered by the HMAC. Abs(now-timestamp) <= 300s.
func (a *API) validTimestamp(raw string) (string, bool) {
	timestamp := strings.TrimSpace(raw)
	if timestamp == "" {
		return "", false
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return "", false
	}
	now := a.now().Unix()
	if seconds < now-maxTimestampSkewSeconds || seconds > now+maxTimestampSkewSeconds {
		return "", false
	}
	return timestamp, true
}

func decodeSignature(signatureHex string) ([]byte, bool) {
	if signatureHex == "" {
		return nil, false
	}
	decoded, err := hex.DecodeString(signatureHex)
	if err != nil || len(decoded) != sha256.Size {
		return nil, false
	}
	return decoded, true
}

// validSignature computes HMAC-SHA256(secret, timestamp + "." + rawBody) and
// compares it in constant time. The rawBody is never re-encoded or re-serialized.
func (a *API) validSignature(timestamp string, signature, raw []byte) bool {
	if len(a.inboundSecret) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, a.inboundSecret)
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(raw)
	return hmac.Equal(mac.Sum(nil), signature)
}

// readInboundBody reads at most maxBytes while teaching net/http to reject
// oversized streaming bodies. A successful read of maxBytes+1 is also rejected.
func readInboundBody(w http.ResponseWriter, body io.ReadCloser, maxBytes int64) ([]byte, error) {
	limited := http.MaxBytesReader(w, body, maxBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, errPayloadTooLarge
		}
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, errPayloadTooLarge
	}
	return raw, nil
}

type inboundResponse struct {
	Accepted  bool `json:"accepted"`
	Delivered int  `json:"delivered"`
	Ignored   int  `json:"ignored"`
}
