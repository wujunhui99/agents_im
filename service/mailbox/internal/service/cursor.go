package service

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
)

const (
	cursorSeqPrefix = "seq:"
	maxCursorLength = 256
)

var errInvalidCursor = errors.New("invalid cursor")

// encodeCursor returns base64url("seq:<mail_seq>"). The encoding is opaque to
// clients; callers must pass next_cursor back verbatim.
func encodeCursor(seq int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(cursorSeqPrefix + strconv.FormatInt(seq, 10)))
}

func decodeCursor(cursor string) (int64, error) {
	if cursor == "" || len(cursor) > maxCursorLength {
		return 0, errInvalidCursor
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		// Tolerate padded base64url from clients that construct a cursor by
		// hand; the canonical form emitted by this service is unpadded.
		raw, err = base64.URLEncoding.DecodeString(cursor)
		if err != nil {
			return 0, errInvalidCursor
		}
	}
	value := string(raw)
	if !strings.HasPrefix(value, cursorSeqPrefix) {
		return 0, errInvalidCursor
	}
	digits := value[len(cursorSeqPrefix):]
	if digits == "" {
		return 0, errInvalidCursor
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return 0, errInvalidCursor
		}
	}
	seq, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || seq < 1 {
		return 0, errInvalidCursor
	}
	return seq, nil
}
