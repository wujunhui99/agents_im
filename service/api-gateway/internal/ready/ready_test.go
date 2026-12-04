package ready

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/core/discov"
	"github.com/zeromicro/go-zero/zrpc"

	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/config"
)

func listen(t *testing.T) (net.Listener, string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener, listener.Addr().String()
}

func statusOf(checks []health.Check) string {
	for _, check := range checks {
		if check.Status != health.StatusReady && !check.Optional {
			return health.StatusNotReady
		}
	}
	return health.StatusReady
}

func TestChecksReportReachableDependencies(t *testing.T) {
	listener, addr := listen(t)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	checker := newChecker(Options{
		Targets:   []Target{{Name: "identity", Addr: addr, Required: true}},
		Timeout:   300 * time.Millisecond,
		RedisPing: func(context.Context) error { return nil },
	})
	checks := checker.Checks(context.Background())
	if got := statusOf(checks); got != health.StatusReady {
		t.Fatalf("status = %s, checks = %+v", got, checks)
	}
	if len(checks) != 2 {
		t.Fatalf("checks = %+v, want rpc:identity + redis", checks)
	}
	for _, check := range checks {
		if check.Status != health.StatusReady {
			t.Fatalf("check %s = %+v", check.Name, check)
		}
	}

	rec := httptest.NewRecorder()
	health.ReadinessHandler("api-gateway", func(*http.Request) []health.Check {
		return checker.Checks(context.Background())
	}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("readyz status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestChecksReportUnreachableDependency(t *testing.T) {
	listener, addr := listen(t)
	_ = listener.Close() // nothing listens on addr any more

	checker := newChecker(Options{
		Targets: []Target{{Name: "social", Addr: addr, Required: true}},
		Timeout: 300 * time.Millisecond,
	})
	checks := checker.Checks(context.Background())
	if checks[0].Status != health.StatusNotReady {
		t.Fatalf("unreachable dependency must be not_ready: %+v", checks[0])
	}
	if checks[0].Name != "rpc:social" {
		t.Fatalf("check name = %q", checks[0].Name)
	}

	rec := httptest.NewRecorder()
	health.ReadinessHandler("api-gateway", func(*http.Request) []health.Check {
		return checker.Checks(context.Background())
	}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz status = %d, want 503", rec.Code)
	}
	var report health.Report
	if err := json.NewDecoder(rec.Body).Decode(&report); err != nil {
		t.Fatalf("decode readyz: %v", err)
	}
	if report.Status != health.StatusNotReady || len(report.Checks) != 1 {
		t.Fatalf("report = %+v", report)
	}
	if report.Checks[0].Message != "tcp dial failed" {
		t.Fatalf("message = %q", report.Checks[0].Message)
	}
}

func TestChecksReportDialTimeout(t *testing.T) {
	checker := newChecker(Options{
		Targets: []Target{{Name: "messages", Addr: "192.0.2.1:9098", Required: true}},
		Timeout: 50 * time.Millisecond,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	checks := checker.Checks(context.Background())
	if checks[0].Status != health.StatusNotReady {
		t.Fatalf("timeout must be not_ready: %+v", checks[0])
	}
	if checks[0].Message != "tcp dial timeout" {
		t.Fatalf("message = %q, want tcp dial timeout", checks[0].Message)
	}
}

func TestOptionalDependencyFailureKeepsReady(t *testing.T) {
	checker := newChecker(Options{
		Targets: []Target{{Name: "resource", Addr: "192.0.2.1:9096", Required: false}},
		Timeout: 50 * time.Millisecond,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("connection refused")
		},
		RedisPing: func(context.Context) error { return nil },
	})
	checks := checker.Checks(context.Background())
	if got := statusOf(checks); got != health.StatusReady {
		t.Fatalf("optional failure changed readiness: %+v", checks)
	}
	var optional *health.Check
	for i := range checks {
		if checks[i].Name == "rpc:resource" {
			optional = &checks[i]
		}
	}
	if optional == nil || !optional.Optional || optional.Status != health.StatusNotReady {
		t.Fatalf("optional check = %+v", optional)
	}
}

func TestRequiredRedisFailureFailsReadiness(t *testing.T) {
	checker := newChecker(Options{
		Timeout:   50 * time.Millisecond,
		RedisPing: func(context.Context) error { return errors.New("dial tcp: connection refused") },
	})
	checks := checker.Checks(context.Background())
	if len(checks) != 1 || checks[0].Name != "redis" || checks[0].Status != health.StatusNotReady {
		t.Fatalf("checks = %+v", checks)
	}
	if statusOf(checks) != health.StatusNotReady {
		t.Fatal("redis failure must fail readiness")
	}
}

func TestTargetsFromConfigDedupesAndMarksOptional(t *testing.T) {
	cfg := config.Config{
		Readiness: config.ReadinessConfig{OptionalDependencies: []string{"resource", "Redis"}},
	}
	cfg.User.UserRPC = zrpc.RpcClientConf{Endpoints: []string{"identity-rpc:9090"}}
	cfg.AuthAPI.AuthRPC = zrpc.RpcClientConf{Endpoints: []string{"identity-rpc:9090"}}
	cfg.Friends.FriendsRPC = zrpc.RpcClientConf{Target: "dns:///social-rpc:9092"}
	cfg.Friends.UserRPC = zrpc.RpcClientConf{Endpoints: []string{"identity-rpc:9090"}}
	cfg.Msg.MsgRPC = zrpc.RpcClientConf{Endpoints: []string{"msg-rpc:9098"}}
	cfg.Media.ResourceRPC = zrpc.RpcClientConf{Endpoints: []string{"resource-rpc:9096"}}

	targets := TargetsFromConfig(cfg)
	want := map[string]Target{
		"identity|identity-rpc:9090": {Name: "identity", Addr: "identity-rpc:9090", Required: true},
		"social|social-rpc:9092":     {Name: "social", Addr: "social-rpc:9092", Required: true},
		"messages|msg-rpc:9098":      {Name: "messages", Addr: "msg-rpc:9098", Required: true},
		"resource|resource-rpc:9096": {Name: "resource", Addr: "resource-rpc:9096", Required: false},
	}
	if len(targets) != len(want) {
		t.Fatalf("targets = %+v", targets)
	}
	for _, target := range targets {
		key := target.Name + "|" + target.Addr
		expected, ok := want[key]
		if !ok {
			t.Fatalf("unexpected target %+v", target)
		}
		if target.Required != expected.Required {
			t.Fatalf("target %+v required = %v, want %v", target, target.Required, expected.Required)
		}
	}

	checker := NewFromConfig(cfg, nil)
	// The optional list also disables the required flag for Redis.
	if checker.redisRequired {
		t.Fatal("redis listed as optional must not be required")
	}
}

func TestDialAddress(t *testing.T) {
	cases := []struct {
		name string
		conf zrpc.RpcClientConf
		want string
		ok   bool
	}{
		{name: "endpoints win", conf: zrpc.RpcClientConf{Endpoints: []string{" a:1 ", "b:2"}, Target: "dns:///c:3"}, want: "a:1", ok: true},
		{name: "dns target", conf: zrpc.RpcClientConf{Target: "dns:///social-rpc:9092"}, want: "social-rpc:9092", ok: true},
		{name: "passthrough", conf: zrpc.RpcClientConf{Target: "passthrough:///127.0.0.1:9090"}, want: "127.0.0.1:9090", ok: true},
		{name: "etcd not statically dialable", conf: zrpc.RpcClientConf{
			Target: "etcd://etcd:2379/api",
			Etcd:   discov.EtcdConf{Hosts: []string{"etcd:2379"}, Key: "identity"},
		}, ok: false},
		{name: "empty", conf: zrpc.RpcClientConf{}, ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := DialAddress(tc.conf)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("DialAddress = (%q,%v), want (%q,%v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}
