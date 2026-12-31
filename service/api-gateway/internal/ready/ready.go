// Package ready implements the api-gateway GET /readyz dependency checks.
//
// /healthz stays a pure process-liveness probe, while /readyz probes the
// configured domain HTTP endpoints and the Redis jti session store.
package ready

import (
	"context"
	"errors"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/zrpc"

	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/config"
)

const DefaultTimeout = 400 * time.Millisecond

type PingFunc func(context.Context) error

type Target struct {
	Name     string
	Addr     string
	Required bool
}

type Options struct {
	Targets       []Target
	Timeout       time.Duration
	RedisPing     PingFunc
	RedisOptional bool
	Dial          func(ctx context.Context, network, addr string) (net.Conn, error)
}

type Checker struct {
	targets       []Target
	timeout       time.Duration
	pingRedis     PingFunc
	redisRequired bool
	dial          func(ctx context.Context, network, addr string) (net.Conn, error)
}

func NewFromConfig(cfg config.Config, redisPing PingFunc) *Checker {
	timeout := time.Duration(cfg.Readiness.TimeoutMillis) * time.Millisecond
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Checker{
		targets:       TargetsFromConfig(cfg),
		timeout:       timeout,
		pingRedis:     redisPing,
		redisRequired: !isOptionalName(cfg.Readiness.OptionalDependencies, "redis"),
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, network, addr)
		},
	}
}

func newChecker(opts Options) *Checker {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	dial := opts.Dial
	if dial == nil {
		dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, network, addr)
		}
	}
	return &Checker{
		targets:       opts.Targets,
		timeout:       timeout,
		pingRedis:     opts.RedisPing,
		redisRequired: !opts.RedisOptional,
		dial:          dial,
	}
}

// TargetsFromConfig derives the deduplicated probe list from the configured
// domain HTTP base URLs.
func TargetsFromConfig(cfg config.Config) []Target {
	optional := make(map[string]bool, len(cfg.Readiness.OptionalDependencies))
	for _, name := range cfg.Readiness.OptionalDependencies {
		if name = strings.TrimSpace(name); name != "" {
			optional[strings.ToLower(name)] = true
		}
	}

	domains := make([]string, 0, len(cfg.Domains))
	for name := range cfg.Domains {
		domains = append(domains, name)
	}
	sort.Strings(domains)

	targets := make([]Target, 0, len(domains))
	for _, name := range domains {
		raw := strings.TrimSpace(cfg.Domains[name])
		if raw == "" {
			continue
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" {
			continue
		}
		targets = append(targets, Target{
			Name:     strings.ToLower(strings.TrimSpace(name)),
			Addr:     parsed.Host,
			Required: !optional[strings.ToLower(strings.TrimSpace(name))],
		})
	}
	return targets
}

// DialAddress extracts a dialable host:port from a go-zero RPC client config.
func DialAddress(conf zrpc.RpcClientConf) (string, bool) {
	for _, endpoint := range conf.Endpoints {
		if endpoint = strings.TrimSpace(endpoint); endpoint != "" {
			return endpoint, true
		}
	}
	target := strings.TrimSpace(conf.Target)
	for _, prefix := range []string{"dns:///", "passthrough:///", "direct:///"} {
		if strings.HasPrefix(target, prefix) {
			rest := strings.TrimPrefix(target, prefix)
			if rest != "" {
				return rest, true
			}
		}
	}
	return "", false
}

func (c *Checker) Checks(ctx context.Context) []health.Check {
	if c == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	checks := make([]health.Check, 0, len(c.targets)+1)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, target := range c.targets {
		target := target
		wg.Add(1)
		go func() {
			defer wg.Done()
			check := c.probeTarget(ctx, target)
			mu.Lock()
			checks = append(checks, check)
			mu.Unlock()
		}()
	}
	if c.pingRedis != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			check := c.probeRedis(ctx)
			mu.Lock()
			checks = append(checks, check)
			mu.Unlock()
		}()
	}
	wg.Wait()
	sort.Slice(checks, func(i, j int) bool {
		if checks[i].Name != checks[j].Name {
			return checks[i].Name < checks[j].Name
		}
		return checks[i].Message < checks[j].Message
	})
	return checks
}

func (c *Checker) probeTarget(ctx context.Context, target Target) health.Check {
	dialCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	conn, err := c.dial(dialCtx, "tcp", target.Addr)
	if err == nil {
		if conn != nil {
			_ = conn.Close()
		}
		return componentCheck("rpc:"+target.Name, target.Required, true, "tcp dial ok")
	}
	message := "tcp dial failed"
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(dialCtx.Err(), context.DeadlineExceeded) {
		message = "tcp dial timeout"
	}
	return componentCheck("rpc:"+target.Name, target.Required, false, message)
}

func (c *Checker) probeRedis(ctx context.Context) health.Check {
	pingCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if err := c.pingRedis(pingCtx); err != nil {
		message := "ping failed"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(pingCtx.Err(), context.DeadlineExceeded) {
			message = "ping timeout"
		}
		return componentCheck("redis", c.redisRequired, false, message)
	}
	return componentCheck("redis", c.redisRequired, true, "ping ok")
}

func componentCheck(name string, required, ready bool, message string) health.Check {
	if required {
		return health.ComponentCheck(name, ready, message)
	}
	return health.OptionalComponentCheck(name, ready, message)
}

func isOptionalName(names []string, target string) bool {
	for _, name := range names {
		if strings.EqualFold(strings.TrimSpace(name), target) {
			return true
		}
	}
	return false
}
