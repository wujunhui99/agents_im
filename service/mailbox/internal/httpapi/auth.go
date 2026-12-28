package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
)

type contextKey string

const agentIDKey contextKey = "mailbox.agent_id"

func agentIDFromContext(ctx context.Context) (string, bool) {
	agentID, ok := ctx.Value(agentIDKey).(string)
	return agentID, ok && agentID != ""
}

// secureEqualString compares fixed-size digests in constant time so the token
// comparison does not short-circuit on the first differing byte and does not
// expose the expected token length.
func secureEqualString(got, want string) bool {
	gotDigest := sha256.Sum256([]byte(got))
	wantDigest := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(gotDigest[:], wantDigest[:]) == 1
}
