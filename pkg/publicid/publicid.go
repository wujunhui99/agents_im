// Package publicid mints and validates the external, opaque identifiers that
// every API response carries. The database keeps its own internal snowflake
// primary keys (bigint, or a decimal string for the legacy text columns); those
// never leave a service. A public id is what the outside world sees:
//
//	<prefix>_<22 base62 characters>
//
// e.g. hum_3fK9... (22 chars). The 22 characters come from 16 crypto/rand bytes
// rendered in the package's base62 alphabet, so an id is unguessable and carries
// no timestamp, no machine id and no internal key. Uniqueness comes from the
// per-entity unique index on the column, not from the encoding.
//
// This package is the single registry of entity prefixes: business code must
// never hand-write "hum_" or "msg_". Ask the registry (Kind.Prefix) or mint with
// New(Kind).
package publicid

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strings"
)

// Kind is an entity class that has a public identifier. The prefix registry
// below is the only place mapping a Kind to its wire prefix.
type Kind string

const (
	// KindHum is a human account (accounts.public_id).
	KindHum Kind = "hum"
	// KindOrg is an organization (organizations.public_id).
	KindOrg Kind = "org"
	// KindGrp is a group (groups.public_id).
	KindGrp Kind = "grp"
	// KindMsg is a chat message (messages.public_id); the API field is
	// server_msg_id.
	KindMsg Kind = "msg"
	// KindMed is a media object (media_objects.public_id).
	KindMed Kind = "med"
	// KindAgt is an agent account. Reserved for Phase 2: the prefix is registered
	// so ids can be minted/parsed, but no table carries the column yet.
	KindAgt Kind = "agt"
	// KindBot is a bot account. Reserved for Phase 2, same as KindAgt.
	KindBot Kind = "bot"
	// KindCrd is a prepaid credit account (credit.credit_account.account_id).
	KindCrd Kind = "crd"
	// KindGrt is a credit grant (credit.credit_grant.grant_id).
	KindGrt Kind = "grt"
	// KindCtx is one credit ledger transaction (credit.credit_ledger.tx_id).
	KindCtx Kind = "ctx"
	// KindMom is one "朋友动态" (moments) post (moments.public_id).
	KindMom Kind = "mom"
	// KindCmt is one "朋友动态" comment (moment_comments.public_id).
	KindCmt Kind = "mcm"
)

// prefixLen is the fixed prefix length ("hum", "grp", ... all three letters).
const prefixLen = 3

// BodyLen is the fixed number of base62 characters after the underscore.
const BodyLen = 22

// alphabet is the base62 alphabet used by both Go and the SQL backfill
// function. It is deliberately case-sensitive: 0-9, A-Z, a-z. Changing the
// order would make every previously issued id unparseable, so treat it as a
// wire constant.
const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// registry maps every registered prefix to its entity Kind. A prefix missing
// here is not a public id even if it has the right shape.
var registry = map[string]Kind{
	string(KindHum): KindHum,
	string(KindOrg): KindOrg,
	string(KindGrp): KindGrp,
	string(KindMsg): KindMsg,
	string(KindMed): KindMed,
	string(KindAgt): KindAgt,
	string(KindBot): KindBot,
	string(KindCrd): KindCrd,
	string(KindGrt): KindGrt,
	string(KindCtx): KindCtx,
	string(KindMom): KindMom,
	string(KindCmt): KindCmt,
}

// ErrUnknownKind reports a Kind outside the registry.
var ErrUnknownKind = errors.New("publicid: unknown entity kind")

// ErrMalformed reports a value that is not a public id of any registered kind.
var ErrMalformed = errors.New("publicid: malformed public id")

// Kinds returns every registered Kind. Order follows the prefix table in the
// design doc (human-facing entities first, reserved ones last).
func Kinds() []Kind {
	return []Kind{KindHum, KindOrg, KindGrp, KindMsg, KindMed, KindAgt, KindBot, KindCrd, KindGrt, KindCtx, KindMom, KindCmt}
}

// Prefix returns the registry prefix for k, or an error when k is unregistered.
func (k Kind) Prefix() (string, error) {
	prefix := string(k)
	if registered, ok := registry[prefix]; !ok || registered != k {
		return "", fmt.Errorf("%w: %q", ErrUnknownKind, string(k))
	}
	return prefix, nil
}

// Valid reports whether k is a registered Kind.
func (k Kind) Valid() bool {
	_, err := k.Prefix()
	return err == nil
}

// New mints one public id of kind k. It reads 16 bytes from crypto/rand and
// renders them as lowercase-agnostic base62, left-padded to BodyLen characters
// with '0'. On a reader failure it returns the wrapped random error; it never
// falls back to a weaker source.
func New(kind Kind) (string, error) {
	return newWithRand(rand.Reader, kind)
}

// Derive returns a deterministic public id for a stable internal key:
//
//	<prefix>_<22 base62 chars of sha256(prefix + "\x00" + internal)>
//
// It exists for the benchmark/test memory backends, which must mint the same
// mapping on every run without a database. Production ids always come from New
// (crypto/rand): a derived id is stable and therefore guessable, so it must
// never be used for a real account.
func Derive(kind Kind, internal string) (string, error) {
	prefix, err := kind.Prefix()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(prefix + "\x00" + internal))
	encoded := encodeBase62(sum[:16])
	if pad := BodyLen - len(encoded); pad > 0 {
		encoded = strings.Repeat(string(alphabet[0]), pad) + encoded
	}
	return prefix + "_" + encoded, nil
}

// newWithRand is the testable seam. Production always passes crypto/rand.Reader.
func newWithRand(reader io.Reader, kind Kind) (string, error) {
	prefix, err := kind.Prefix()
	if err != nil {
		return "", err
	}
	body, err := newBody(reader)
	if err != nil {
		return "", err
	}
	return prefix + "_" + body, nil
}

// newBody turns 16 random bytes into exactly BodyLen base62 characters.
func newBody(reader io.Reader) (string, error) {
	var raw [16]byte
	if _, err := io.ReadFull(reader, raw[:]); err != nil {
		return "", fmt.Errorf("publicid: read random bytes: %w", err)
	}
	encoded := encodeBase62(raw[:])
	if len(encoded) > BodyLen {
		// 16 bytes cannot exceed 22 base62 digits; a longer string means the
		// encoder or the constant is wrong. Fail loudly rather than truncate.
		return "", fmt.Errorf("%w: encoded body is %d characters", ErrMalformed, len(encoded))
	}
	if pad := BodyLen - len(encoded); pad > 0 {
		encoded = strings.Repeat(string(alphabet[0]), pad) + encoded
	}
	return encoded, nil
}

// encodeBase62 renders big-endian bytes as a base62 string using the package
// alphabet (most significant digit first, no padding).
func encodeBase62(raw []byte) string {
	n := new(big.Int).SetBytes(raw)
	if n.Sign() == 0 {
		return string(alphabet[0])
	}
	base := big.NewInt(int64(len(alphabet)))
	quotient := new(big.Int)
	mod := new(big.Int)
	digits := make([]byte, 0, BodyLen)
	for n.Sign() > 0 {
		quotient.QuoRem(n, base, mod)
		digits = append(digits, alphabet[mod.Int64()])
		n.Set(quotient)
	}
	// digits are least-significant first; reverse in place.
	for i, j := 0, len(digits)-1; i < j; i, j = i+1, j-1 {
		digits[i], digits[j] = digits[j], digits[i]
	}
	return string(digits)
}

// Parse returns the Kind of a well-formed registered public id.
func Parse(value string) (Kind, error) {
	kind, _, err := split(value)
	return kind, err
}

// KindOf is the lenient variant of Parse: it reports the Kind and whether the
// value is a registered public id, without an error value.
func KindOf(value string) (Kind, bool) {
	kind, err := Parse(value)
	return kind, err == nil
}

// Validate reports whether value is a well-formed registered public id.
func Validate(value string) error {
	_, _, err := split(value)
	return err
}

// IsPublicID is the boolean form of Validate.
func IsPublicID(value string) bool {
	return Validate(value) == nil
}

// split validates the shape and registry membership and returns the Kind plus
// the 22-character body.
func split(value string) (Kind, string, error) {
	value = strings.TrimSpace(value)
	if len(value) != prefixLen+1+BodyLen {
		return "", "", fmt.Errorf("%w: want %d characters", ErrMalformed, prefixLen+1+BodyLen)
	}
	prefix, body, ok := strings.Cut(value, "_")
	if !ok || len(prefix) != prefixLen || len(body) != BodyLen {
		return "", "", fmt.Errorf("%w: want <prefix>_<22 base62>", ErrMalformed)
	}
	kind, ok := registry[prefix]
	if !ok {
		return "", "", fmt.Errorf("%w: unregistered prefix %q", ErrMalformed, prefix)
	}
	for i := 0; i < len(body); i++ {
		if !isBase62(body[i]) {
			return "", "", fmt.Errorf("%w: non-base62 character at %d", ErrMalformed, i)
		}
	}
	return kind, body, nil
}

func isBase62(c byte) bool {
	switch {
	case c >= '0' && c <= '9':
		return true
	case c >= 'A' && c <= 'Z':
		return true
	case c >= 'a' && c <= 'z':
		return true
	default:
		return false
	}
}

// LookupPrefix returns the registered Kind for a raw prefix (without the
// underscore). It exists for admin/tooling and for tests that need to prove a
// prefix is registered; business code should use Parse/New instead.
func LookupPrefix(prefix string) (Kind, bool) {
	kind, ok := registry[prefix]
	return kind, ok
}

// Prefixes returns a copy of the prefix→Kind registry for documentation/tests.
func Prefixes() map[string]Kind {
	out := make(map[string]Kind, len(registry))
	for prefix, kind := range registry {
		out[prefix] = kind
	}
	return out
}
