package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Options configures a Router.
type Options struct {
	// DefaultProvider is used when a Route names no provider.
	DefaultProvider string
	// DefaultModel is used when neither Route nor Request names a model.
	DefaultModel string
	// Providers maps provider id -> configured provider.
	Providers map[string]Provider
	// Fallbacks are provider ids tried in order after the routed provider fails
	// with a retryable, non-terminal error.
	Fallbacks []string
	// Timeout bounds each single attempt (including the fallback attempts).
	Timeout time.Duration
	// MaxRetries is the number of additional attempts per provider.
	MaxRetries int
	// RetryBackoff is the base delay; attempt N waits backoff * 2^(N-1), capped.
	RetryBackoff time.Duration
	// Sleep is injectable for tests; defaults to time.Sleep respecting ctx.
	Sleep func(ctx context.Context, d time.Duration) error
}

// NewRouter validates and builds a router.
func NewRouter(opts Options) (Router, error) {
	if len(opts.Providers) == 0 {
		return nil, errors.New("llm: at least one provider is required")
	}
	defaultProvider := strings.ToLower(strings.TrimSpace(opts.DefaultProvider))
	if defaultProvider == "" {
		for id := range opts.Providers {
			defaultProvider = id
			break
		}
	}
	if _, ok := opts.Providers[defaultProvider]; !ok {
		return nil, fmt.Errorf("llm: default provider %q is not configured", defaultProvider)
	}
	fallbacks := make([]string, 0, len(opts.Fallbacks))
	for _, id := range opts.Fallbacks {
		id = strings.ToLower(strings.TrimSpace(id))
		if id == "" || id == defaultProvider {
			continue
		}
		if _, ok := opts.Providers[id]; !ok {
			return nil, fmt.Errorf("llm: fallback provider %q is not configured", id)
		}
		fallbacks = append(fallbacks, id)
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 45 * time.Second
	}
	if opts.MaxRetries < 0 {
		opts.MaxRetries = 0
	}
	if opts.RetryBackoff <= 0 {
		opts.RetryBackoff = 300 * time.Millisecond
	}
	if opts.Sleep == nil {
		opts.Sleep = sleepContext
	}
	return &router{
		defaultProvider: defaultProvider,
		defaultModel:    strings.TrimSpace(opts.DefaultModel),
		providers:       opts.Providers,
		fallbacks:       fallbacks,
		timeout:         opts.Timeout,
		maxRetries:      opts.MaxRetries,
		retryBackoff:    opts.RetryBackoff,
		sleep:           opts.Sleep,
	}, nil
}

type router struct {
	defaultProvider string
	defaultModel    string
	providers       map[string]Provider
	fallbacks       []string
	timeout         time.Duration
	maxRetries      int
	retryBackoff    time.Duration
	sleep           func(context.Context, time.Duration) error
}

func (r *router) Providers() []string {
	out := make([]string, 0, len(r.providers))
	for id := range r.providers {
		out = append(out, id)
	}
	return out
}

// resolve turns a Route + Request into an ordered attempt list.
func (r *router) resolve(route Route, req Request) ([]Route, error) {
	providerID := strings.ToLower(strings.TrimSpace(route.Provider))
	model := strings.TrimSpace(route.Model)
	if model == "" {
		model = strings.TrimSpace(req.Model)
	}
	if providerID == "" {
		providerID = r.defaultProvider
	}
	if model == "" {
		model = r.defaultModel
	}
	if _, ok := r.providers[providerID]; !ok {
		return nil, fmt.Errorf("llm: provider %q is not configured", providerID)
	}
	ordered := []Route{{Provider: providerID, Model: model}}
	seen := map[string]struct{}{providerID: {}}
	for _, fallback := range r.fallbacks {
		if _, ok := seen[fallback]; ok {
			continue
		}
		seen[fallback] = struct{}{}
		ordered = append(ordered, Route{Provider: fallback, Model: model})
	}
	return ordered, nil
}

func (r *router) Chat(ctx context.Context, route Route, req Request) (Response, error) {
	routes, err := r.resolve(route, req)
	if err != nil {
		return Response{}, err
	}
	var lastErr error
	for _, attemptRoute := range routes {
		provider := r.providers[attemptRoute.Provider]
		response, err := r.chatWithRetry(ctx, provider, attemptRoute, req)
		if err == nil {
			return response, nil
		}
		lastErr = err
		if IsTerminal(err) || ctx.Err() != nil {
			break
		}
	}
	return Response{}, lastErr
}

func (r *router) chatWithRetry(ctx context.Context, provider Provider, route Route, req Request) (Response, error) {
	attempts := r.maxRetries + 1
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, r.timeout)
		response, err := provider.Chat(attemptCtx, req)
		cancel()
		if err == nil {
			if response.Provider == "" {
				response.Provider = provider.Name()
			}
			if response.Model == "" {
				response.Model = route.Model
			}
			return response, nil
		}
		lastErr = err
		if ctx.Err() != nil || !Retryable(err) || attempt == attempts-1 {
			break
		}
		if err := r.sleep(ctx, r.backoff(attempt)); err != nil {
			return Response{}, err
		}
	}
	return Response{}, lastErr
}

func (r *router) Stream(ctx context.Context, route Route, req Request) (Stream, error) {
	routes, err := r.resolve(route, req)
	if err != nil {
		return nil, err
	}
	// Streaming cannot replay partial output, so only the first provider is
	// tried; a fallback would duplicate a partially delivered stream.
	route = routes[0]
	attemptCtx, cancel := context.WithTimeout(ctx, r.timeout)
	stream, err := r.providers[route.Provider].Stream(attemptCtx, req)
	if err != nil {
		cancel()
		return nil, err
	}
	return &cancelStream{Stream: stream, cancel: cancel}, nil
}

func (r *router) backoff(attempt int) time.Duration {
	delay := r.retryBackoff
	for i := 0; i < attempt; i++ {
		delay *= 2
		if delay > 10*time.Second {
			return 10 * time.Second
		}
	}
	return delay
}

type cancelStream struct {
	Stream
	cancel context.CancelFunc
}

func (s *cancelStream) Close() error {
	err := s.Stream.Close()
	s.cancel()
	return err
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
