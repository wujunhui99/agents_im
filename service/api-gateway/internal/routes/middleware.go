package routes

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/rest/httpx"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/response"
)

// TimeoutError is the message rendered when a route exceeds its deadline.
const TimeoutError = "gateway route timeout"

// RoleResolver answers whether an authenticated user holds a route role.
type RoleResolver interface {
	HasRole(ctx context.Context, userID, role string) (bool, error)
}

func writeRouteError(r *http.Request, w http.ResponseWriter, err error) {
	httpx.ErrorCtx(r.Context(), w, err)
}

func rateLimitedError() error {
	return apperror.RateLimited("rate limit exceeded")
}

func timeoutError() error {
	return apperror.ServiceUnavailable(TimeoutError)
}

// requireRoles runs after authentication: at least one configured role must be
// held by the authenticated user, otherwise the request is rejected with 403.
func (t *Table) requireRoles(roles []string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, err := ctxuser.UserID(r.Context())
		if err != nil {
			writeRouteError(r, w, err)
			return
		}
		for _, role := range roles {
			ok, err := t.roles.HasRole(r.Context(), userID, role)
			if err != nil {
				writeRouteError(r, w, err)
				return
			}
			if ok {
				next(w, r)
				return
			}
		}
		writeRouteError(r, w, apperror.Forbidden("insufficient role: one of "+strings.Join(roles, ", ")+" is required"))
	}
}

// withTimeout bounds a route with its configured deadline. The handler runs
// against a buffered ResponseWriter, so a timed-out handler cannot leak a partial
// response after the 503 has been written.
func withTimeout(next http.HandlerFunc, timeout time.Duration) http.HandlerFunc {
	if timeout <= 0 {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()

		recorder := newBufferedResponse()
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer func() {
				if recovered := recover(); recovered != nil {
					log.Printf("gateway route panic: %v", recovered)
					recorder.reset()
					response.WriteJSON(recorder, http.StatusInternalServerError,
						string(apperror.CodeInternal), "internal server error", nil)
				}
			}()
			next(recorder, r.WithContext(ctx))
		}()

		select {
		case <-done:
			if ctx.Err() != nil {
				writeRouteError(r, w, timeoutError())
				return
			}
			recorder.flushTo(w)
		case <-ctx.Done():
			writeRouteError(r, w, timeoutError())
		}
	}
}

// bufferedResponse captures a handler response so it can be discarded when the
// route deadline fires first.
type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newBufferedResponse() *bufferedResponse {
	return &bufferedResponse{header: make(http.Header)}
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) WriteHeader(status int) {
	if b.status != 0 {
		return
	}
	b.status = status
}

func (b *bufferedResponse) Write(data []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(data)
}

func (b *bufferedResponse) reset() {
	b.header = make(http.Header)
	b.status = 0
	b.body.Reset()
}

func (b *bufferedResponse) flushTo(w http.ResponseWriter) {
	for key, values := range b.header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	status := b.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write(b.body.Bytes())
}

// LimiterStore keeps one token bucket per route id. Buckets survive hot reloads
// so a config change does not reset throttling state for unchanged limits.
type LimiterStore struct {
	mu      sync.Mutex
	buckets map[string]*tokenBucket
}

// NewLimiterStore returns an empty limiter store.
func NewLimiterStore() *LimiterStore {
	return &LimiterStore{buckets: make(map[string]*tokenBucket)}
}

// Allow consumes one token for key according to cfg.
func (s *LimiterStore) Allow(key string, cfg RateLimit) bool {
	if cfg.RPS <= 0 || cfg.Burst < 1 {
		return true
	}
	s.mu.Lock()
	bucket, ok := s.buckets[key]
	if !ok || bucket.rps != cfg.RPS || bucket.burst != float64(cfg.Burst) {
		bucket = newTokenBucket(cfg)
		s.buckets[key] = bucket
	}
	s.mu.Unlock()
	return bucket.allow(time.Now())
}

type tokenBucket struct {
	mu     sync.Mutex
	rps    float64
	burst  float64
	tokens float64
	last   time.Time
}

func newTokenBucket(cfg RateLimit) *tokenBucket {
	return &tokenBucket{
		rps:    cfg.RPS,
		burst:  float64(cfg.Burst),
		tokens: float64(cfg.Burst),
		last:   time.Now(),
	}
}

func (b *tokenBucket) allow(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * b.rps
		if b.tokens > b.burst {
			b.tokens = b.burst
		}
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
