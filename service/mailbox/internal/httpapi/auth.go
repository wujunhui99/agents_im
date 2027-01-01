package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
)

type contextKey string

const ownerIDKey contextKey = "mailbox.owner_account_id"

func ownerIDFromContext(ctx context.Context) (string, bool) {
	ownerID, ok := ctx.Value(ownerIDKey).(string)
	return ownerID, ok && ownerID != ""
}

// secureEqualString compares fixed-size digests in constant time so the token
// comparison does not short-circuit on the first differing byte and does not
// expose the expected token length.
func secureEqualString(got, want string) bool {
	gotDigest := sha256.Sum256([]byte(got))
	wantDigest := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(gotDigest[:], wantDigest[:]) == 1
}
