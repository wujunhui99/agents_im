package github

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func newTestRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return server, client
}

func TestStateIsConsumedExactlyOnce(t *testing.T) {
	_, client := newTestRedis(t)
	store := NewRedisStateStore(client)
	ctx := context.Background()

	state, err := NewState()
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	other, err := NewState()
	if err != nil || other == state {
		t.Fatalf("NewState must be random: %q %q err=%v", state, other, err)
	}
	if len(state) < 32 {
		t.Fatalf("state is too short: %q", state)
	}
	wantState := StateData{ReturnOrigin: "https://mail.agtim.io"}
	if err := store.PutState(ctx, state, wantState, StateTTL); err != nil {
		t.Fatalf("PutState: %v", err)
	}
	consumed, ok, err := store.ConsumeState(ctx, state)
	if err != nil || !ok || consumed != wantState {
		t.Fatalf("ConsumeState = %+v, %v, %v", consumed, ok, err)
	}
	if _, ok, err := store.ConsumeState(ctx, state); err != nil || ok {
		t.Fatalf("replayed ConsumeState = %v, %v", ok, err)
	}
}

func TestStateExpires(t *testing.T) {
	server, client := newTestRedis(t)
	store := NewRedisStateStore(client)
	ctx := context.Background()

	state, err := NewState()
	if err != nil {
		t.Fatalf("NewState: %v", err)
	}
	if err := store.PutState(ctx, state, StateData{}, time.Minute); err != nil {
		t.Fatalf("PutState: %v", err)
	}
	server.FastForward(2 * time.Minute)
	if _, ok, err := store.ConsumeState(ctx, state); err != nil || ok {
		t.Fatalf("expired ConsumeState = %v, %v", ok, err)
	}
}

func TestLoginCodeIsConsumedExactlyOnce(t *testing.T) {
	_, client := newTestRedis(t)
	store := NewRedisStateStore(client)
	ctx := context.Background()

	code, err := NewLoginCode()
	if err != nil {
		t.Fatalf("NewLoginCode: %v", err)
	}
	if len(code) < 32 {
		t.Fatalf("unexpected login code: %q", code)
	}
	if err := store.PutLoginCode(ctx, code, []byte(`{"code":"OK"}`), LoginCodeTTL); err != nil {
		t.Fatalf("PutLoginCode: %v", err)
	}
	payload, ok, err := store.ConsumeLoginCode(ctx, code)
	if err != nil || !ok || string(payload) != `{"code":"OK"}` {
		t.Fatalf("ConsumeLoginCode = %q, %v, %v", payload, ok, err)
	}
	if _, ok, err := store.ConsumeLoginCode(ctx, code); err != nil || ok {
		t.Fatalf("replayed ConsumeLoginCode = %v, %v", ok, err)
	}
}

func TestNilRedisStateStoreFailsClosed(t *testing.T) {
	store := NewRedisStateStore(nil)
	ctx := context.Background()
	if err := store.PutState(ctx, "state", StateData{}, time.Minute); err == nil {
		t.Fatal("PutState must fail without a Redis client")
	}
	if _, _, err := store.ConsumeState(ctx, "state"); err == nil {
		t.Fatal("ConsumeState must fail without a Redis client")
	}
}
