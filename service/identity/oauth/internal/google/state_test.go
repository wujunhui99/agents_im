package google_test

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/google"
)

func newStateStore(t *testing.T) (*google.RedisStateStore, *miniredis.Miniredis) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return google.NewRedisStateStore(client), server
}

func TestStateStoreIsOneTime(t *testing.T) {
	store, _ := newStateStore(t)
	ctx := context.Background()
	state, err := google.NewState()
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	want := google.LoginState{Nonce: "nonce-1", CodeVerifier: "verifier-1"}
	if err := store.PutState(ctx, state, want, google.StateTTL); err != nil {
		t.Fatalf("PutState: %v", err)
	}

	got, ok, err := store.ConsumeState(ctx, state)
	if err != nil || !ok {
		t.Fatalf("ConsumeState = (%+v, %v, %v)", got, ok, err)
	}
	if got != want {
		t.Fatalf("state = %+v, want %+v", got, want)
	}

	if _, ok, err := store.ConsumeState(ctx, state); err != nil || ok {
		t.Fatalf("second ConsumeState = (ok=%v, err=%v), want missing", ok, err)
	}
}

func TestStateStoreTTL(t *testing.T) {
	store, server := newStateStore(t)
	ctx := context.Background()
	if err := store.PutState(ctx, "state-ttl", google.LoginState{Nonce: "n"}, google.StateTTL); err != nil {
		t.Fatalf("PutState: %v", err)
	}
	server.FastForward(google.StateTTL + time.Second)
	if _, ok, err := store.ConsumeState(ctx, "state-ttl"); err != nil || ok {
		t.Fatalf("expired state = (ok=%v, err=%v), want missing", ok, err)
	}
}

func TestLoginCodeStoreIsOneTimeAndKeepsPayload(t *testing.T) {
	store, _ := newStateStore(t)
	ctx := context.Background()
	code, err := google.NewLoginCode()
	if err != nil {
		t.Fatalf("NewLoginCode: %v", err)
	}
	payload := []byte(`{"user_id":"hum_test","token":"jwt"}`)
	if err := store.PutLoginCode(ctx, code, payload, google.LoginCodeTTL); err != nil {
		t.Fatalf("PutLoginCode: %v", err)
	}
	got, ok, err := store.ConsumeLoginCode(ctx, code)
	if err != nil || !ok {
		t.Fatalf("ConsumeLoginCode = (ok=%v, err=%v)", ok, err)
	}
	if string(got) != string(payload) {
		t.Fatalf("payload = %s", got)
	}
	if _, ok, err := store.ConsumeLoginCode(ctx, code); err != nil || ok {
		t.Fatalf("second ConsumeLoginCode = (ok=%v, err=%v), want missing", ok, err)
	}
}

func TestPKCEKnownVectorAndRandomLengths(t *testing.T) {
	// RFC 7636 Appendix B test vector.
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	const challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := google.CodeChallenge(verifier); got != challenge {
		t.Fatalf("CodeChallenge = %q, want %q", got, challenge)
	}

	state, err := google.NewState()
	if err != nil || len(state) != 43 {
		t.Fatalf("NewState = (%q, %v), want 43 chars", state, err)
	}
	nonce, err := google.NewNonce()
	if err != nil || len(nonce) != 43 || nonce == state {
		t.Fatalf("NewNonce = (%q, %v)", nonce, err)
	}
	v, c, err := google.NewPKCE()
	if err != nil || len(v) != 43 || len(c) != 43 {
		t.Fatalf("NewPKCE = (%q, %q, %v)", v, c, err)
	}
}
