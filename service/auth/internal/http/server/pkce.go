package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strings"
)

// PKCE (RFC 7636) with S256 only. The authorization server rejects plain and
// missing challenges: agents are confidential clients, but the one-time code
// still travels through a browser redirect.

const (
	pkceMethodS256 = "S256"
	// RFC 7636 §4.1 verifier bounds.
	pkceVerifierMinLen = 43
	pkceVerifierMaxLen = 128
)

// validCodeChallenge reports whether challenge looks like a S256 challenge:
// base64url(sha256(verifier)) is always 43 characters without padding.
func validCodeChallenge(challenge string) bool {
	if len(challenge) != 43 {
		return false
	}
	for _, r := range challenge {
		if !isBase64URLChar(r) {
			return false
		}
	}
	return true
}

// validCodeVerifier checks the RFC 7636 §4.1 character set and length.
func validCodeVerifier(verifier string) bool {
	if len(verifier) < pkceVerifierMinLen || len(verifier) > pkceVerifierMaxLen {
		return false
	}
	for _, r := range verifier {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '.', r == '_', r == '~':
		default:
			return false
		}
	}
	return true
}

// verifyPKCE compares S256(verifier) with the stored challenge in constant time.
func verifyPKCE(verifier, challenge string) bool {
	if !validCodeVerifier(verifier) || !validCodeChallenge(challenge) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

func isBase64URLChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
}

// hashOpaqueToken hashes a code/token before it is stored.
func hashOpaqueToken(value string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(value)))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
