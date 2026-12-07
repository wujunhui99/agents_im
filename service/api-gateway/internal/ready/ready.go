// Package ready implements the api-gateway GET /readyz dependency checks.
//
// Issue #704 L6: /healthz stays a pure process-liveness probe, while /readyz
// actually probes what the process depends on:
//
//   - one TCP dial per distinct downstream RPC address (identity / social /
//     messages / admin / resource) with a short timeout;
//   - a Redis PING for the jti session store used by the JWT middleware.
//
// The api-gateway is a stateless BFF and never opens PostgreSQL itself, so PG is
// deliberately not probed here (the RPC owners probe their own PG in /readyz).
//
// Every check is classified required or optional. A failing required dependency
// makes the report not_ready, which health.ReadinessHandler serves as 503; a
// failing optional dependency is still reported with optional=true but keeps the
// report ready, so one non-critical upstream cannot take the whole BFF out of
// the load balancer.
package ready

import (
	"context"
	"errors"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/zrpc"

	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/config"
)

// DefaultTimeout is the per-dependency probe budget. It is deliberately short:
// readiness is sampled by the kubelet every few seconds and a slow probe must
// not queue up behind a dead upstream.
const DefaultTimeout = 400 * time.Millisecond

// PingFunc is the Redis PING the checker uses. main passes a wrapper around
// go-redis so this package does not depend on the Redis client type.
type PingFunc func(context.Context) error

// Target is one dependency to probe. Required targets fail readiness; optional
// targets are reported but do not change the overall status.
type Target struct {
	Name     string
	Addr     string
	Required bool
}

// Options is the dependency set plus injectable probing hooks (tests use them to
// simulate a timeout without depending on network behaviour).
type Options struct {
	Targets       []Target
	Timeout       time.Duration
	RedisPing     PingFunc
	RedisOptional bool
	// Dial defaults to net.Dialer.DialContext.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Checker probes the api-gateway dependencies and renders health checks.
type Checker struct {
	targets       []Target
	timeout       time.Duration
	pingRedis     PingFunc
	redisRequired bool
	dial          func(ctx context.Context, network, addr string) (net.Conn, error)
}

// NewFromConfig builds the production checker from the api-gateway config.
// redisPing may be nil, in which case Redis is not probed.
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

// TargetsFromConfig derives the deduplicated probe list from the configured RPC
// clients, so a new domain RPC does not silently go unprobed. The logical names
// map to the route-table upstream aliases documented in deploy/k8s/routes.yaml.
func TargetsFromConfig(cfg config.Config) []Target {
	type dependency struct {
		name string
		conf zrpc.RpcClientConf
	}
	dependencies := []dependency{
		{name: "identity", conf: cfg.User.UserRPC},
		{name: "identity", conf: cfg.AuthAPI.AuthRPC},
		{name: "social", conf: cfg.Friends.FriendsRPC},
		{name: "identity", conf: cfg.Friends.UserRPC},
		{name: "social", conf: cfg.Groups.GroupsRPC},
		{name: "identity", conf: cfg.Groups.UserRPC},
		{name: "social", conf: cfg.Organizations.OrganizationsRPC},
		{name: "identity", conf: cfg.Organizations.UserRPC},
		{name: "messages", conf: cfg.Msg.MsgRPC},
		{name: "admin", conf: cfg.Msg.AdminRPC},
		{name: "admin", conf: cfg.Admin.AdminRPC},
		{name: "identity", conf: cfg.Admin.UserRPC},
		{name: "identity", conf: cfg.Admin.AuthRPC},
		{name: "resource", conf: cfg.Media.ResourceRPC},
		{name: "messages", conf: cfg.Media.MsgRPC},
		{name: "social", conf: cfg.Media.FriendsRPC},
		{name: "social", conf: cfg.Media.GroupsRPC},
		{name: "social", conf: cfg.Moments.MomentsRPC},
		{name: "identity", conf: cfg.Moments.UserRPC},
		{name: "resource", conf: cfg.Moments.ResourceRPC},
	}

	optional := make(map[string]bool, len(cfg.Readiness.OptionalDependencies))
	for _, name := range cfg.Readiness.OptionalDependencies {
		if name = strings.TrimSpace(name); name != "" {
			optional[strings.ToLower(name)] = true
		}
	}

	targets := make([]Target, 0, len(dependencies))
	seen := make(map[string]bool, len(dependencies))
	for _, dep := range dependencies {
		addr, ok := DialAddress(dep.conf)
		if !ok {
			continue
		}
		key := dep.name + "|" + addr
		if seen[key] {
			continue
		}
		seen[key] = true
		targets = append(targets, Target{
			Name:     dep.name,
			Addr:     addr,
			Required: !optional[dep.name],
		})
	}
	sort.Slice(targets, func(i, j int) bool {
		if targets[i].Name != targets[j].Name {
			return targets[i].Name < targets[j].Name
		}
		return targets[i].Addr < targets[j].Addr
	})
	return targets
}

// DialAddress extracts a dialable host:port from a go-zero RPC client config.
// Endpoints win over Target; a Target that is resolved through etcd (or any
// other non-dialable scheme) is not statically probeable and is skipped rather
// than reported as a false failure.
func DialAddress(conf zrpc.RpcClientConf) (string, bool) {
	for _, endpoint := range conf.Endpoints {
		if endpoint = strings.TrimSpace(endpoint); endpoint != "" {
			return endpoint, true
		}
	}
	target := strings.TrimSpace(conf.Target)
	if target == "" || len(conf.Etcd.Hosts) > 0 {
		return "", false
	}
	for _, prefix := range []string{"dns:///", "dns://", "passthrough:///", "static:///", "direct:///"} {
		if strings.HasPrefix(target, prefix) {
			target = strings.TrimPrefix(target, prefix)
			break
		}
	}
	// Anything still carrying a scheme is etcd/consul/... and not statically
	// dialable. A comma-separated address list is probed via its first entry.
	if strings.Contains(target, "://") {
		return "", false
	}
	if index := strings.IndexByte(target, ','); index >= 0 {
		target = strings.TrimSpace(target[:index])
	}
	if target == "" {
		return "", false
	}
	return target, true
}

// Checks probes every dependency concurrently and returns one health check per
// target plus the Redis check. The order is stable so /readyz output does not
// flap between polls.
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

func isOptionalName(names []string, want string) bool {
	for _, name := range names {
		if strings.EqualFold(strings.TrimSpace(name), want) {
			return true
		}
	}
	return false
}
