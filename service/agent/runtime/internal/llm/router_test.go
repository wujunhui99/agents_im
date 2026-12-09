package llm

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type fakeProvider struct {
	name  string
	calls atomic.Int32
	chat  func(call int) (Response, error)
}

func (f *fakeProvider) Name() string { return f.name }

func (f *fakeProvider) Chat(context.Context, Request) (Response, error) {
	call := int(f.calls.Add(1))
	return f.chat(call)
}

func (f *fakeProvider) Stream(context.Context, Request) (Stream, error) {
	return nil, errors.New("not implemented")
}

func newTestRouter(t *testing.T, opts Options) Router {
	t.Helper()
	opts.Sleep = func(context.Context, time.Duration) error { return nil }
	router, err := NewRouter(opts)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router
}

func TestRouterRetriesRetryableErrors(t *testing.T) {
	provider := &fakeProvider{name: "primary", chat: func(call int) (Response, error) {
		if call == 1 {
			return Response{}, &APIError{Provider: "primary", StatusCode: 503, Body: "unavailable"}
		}
		return Response{Text: "ok", Provider: "primary"}, nil
	}}
	router := newTestRouter(t, Options{
		DefaultProvider: "primary",
		Providers:       map[string]Provider{"primary": provider},
		MaxRetries:      1,
	})
	response, err := router.Chat(context.Background(), Route{}, Request{})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if response.Text != "ok" || provider.calls.Load() != 2 {
		t.Fatalf("response=%+v calls=%d, want retry then success", response, provider.calls.Load())
	}
}

func TestRouterFallsBackAfterRetryableFailure(t *testing.T) {
	primary := &fakeProvider{name: "primary", chat: func(int) (Response, error) {
		return Response{}, &APIError{Provider: "primary", StatusCode: 502, Body: "bad gateway"}
	}}
	fallback := &fakeProvider{name: "fallback", chat: func(int) (Response, error) {
		return Response{Text: "fallback ok", Provider: "fallback"}, nil
	}}
	router := newTestRouter(t, Options{
		DefaultProvider: "primary",
		Providers:       map[string]Provider{"primary": primary, "fallback": fallback},
		Fallbacks:       []string{"fallback"},
		MaxRetries:      0,
	})
	response, err := router.Chat(context.Background(), Route{Provider: "primary"}, Request{})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if response.Provider != "fallback" || response.Text != "fallback ok" {
		t.Fatalf("response = %+v, want fallback", response)
	}
	if primary.calls.Load() != 1 || fallback.calls.Load() != 1 {
		t.Fatalf("calls primary=%d fallback=%d", primary.calls.Load(), fallback.calls.Load())
	}
}

func TestRouterDoesNotFallbackOnTerminalError(t *testing.T) {
	primary := &fakeProvider{name: "primary", chat: func(int) (Response, error) {
		return Response{}, &APIError{Provider: "primary", StatusCode: 401, Body: "bad key"}
	}}
	fallback := &fakeProvider{name: "fallback", chat: func(int) (Response, error) {
		return Response{Text: "should not run", Provider: "fallback"}, nil
	}}
	router := newTestRouter(t, Options{
		DefaultProvider: "primary",
		Providers:       map[string]Provider{"primary": primary, "fallback": fallback},
		Fallbacks:       []string{"fallback"},
		MaxRetries:      2,
	})
	if _, err := router.Chat(context.Background(), Route{}, Request{}); err == nil {
		t.Fatal("expected terminal error")
	}
	if fallback.calls.Load() != 0 {
		t.Fatalf("fallback was called %d times for a terminal error", fallback.calls.Load())
	}
}

func TestRouterResolvesRouteAndModel(t *testing.T) {
	var seen Request
	primary := &fakeProvider{name: "primary", chat: func(int) (Response, error) {
		return Response{Text: "ok"}, nil
	}}
	router := newTestRouter(t, Options{
		DefaultProvider: "primary",
		DefaultModel:    "default-model",
		Providers:       map[string]Provider{"primary": primary},
	})
	response, err := router.Chat(context.Background(), Route{}, Request{})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if response.Model != "default-model" {
		t.Fatalf("response model = %q", response.Model)
	}
	_ = seen
	if _, err := router.Chat(context.Background(), Route{Provider: "missing"}, Request{}); err == nil {
		t.Fatal("expected unknown provider error")
	}
}
