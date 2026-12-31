package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	refl "google.golang.org/grpc/reflection/grpc_reflection_v1"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	rootconfig "github.com/wujunhui99/agents_im/service/auth/internal/config"
)

func freeTCPPort(t *testing.T) int {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral: %v", err)
	}
	port := lis.Addr().(*net.TCPAddr).Port
	if err := lis.Close(); err != nil {
		t.Fatalf("close ephemeral listener: %v", err)
	}
	return port
}

func testAppConfig(t *testing.T) rootconfig.Config {
	t.Helper()
	return rootconfig.Config{
		Name:       "auth-test",
		DataSource: "postgres://test",
		TokenAuth:  appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 86400},
		SessionRedis: appconfig.RedisConfig{
			Addr: "127.0.0.1:1",
		},
		ResourceRPC: zrpc.RpcClientConf{
			Endpoints: []string{"127.0.0.1:1"},
			Timeout:   100,
			NonBlock:  true,
		},
		AgentOwnerFreeQuota: 3,
		RPC: zrpc.RpcServerConf{
			ServiceConf: service.ServiceConf{Name: "auth-test", Mode: service.TestMode},
			ListenOn:    fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t)),
			Timeout:     2000,
			Health:      true,
		},
		HTTP: rootconfig.HTTPConfig{
			Host:        "127.0.0.1",
			Port:        freeTCPPort(t),
			IssuerURL:   "https://issuer.example",
			ResourceURL: "https://mcp.example",
			WebBaseURL:  "https://agtim.io",
		},
	}
}

func TestMergedAuthAppServesHTTPAndGRPCAndShutsDownBoth(t *testing.T) {
	a, err := New(testAppConfig(t))
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer func() { _ = a.Close() }()

	// HTTP handler is assembled before listening: probes, discovery, and the
	// merged OAuth route surface are all present.
	handler := a.HTTPHandler()
	for _, path := range []string{"/healthz", "/metrics", "/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil))
	var meta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if meta["issuer"] != "https://issuer.example" || meta["resource"] != "https://mcp.example" {
		t.Fatalf("issuer/resource = %v/%v", meta["issuer"], meta["resource"])
	}
	for field, want := range map[string]string{
		"authorization_endpoint": "https://issuer.example/c/auth/oauth/authorize",
		"token_endpoint":         "https://issuer.example/c/auth/oauth/token",
		"registration_endpoint":  "https://issuer.example/c/auth/oauth/register",
		"revocation_endpoint":    "https://issuer.example/c/auth/oauth/revoke",
	} {
		if meta[field] != want {
			t.Fatalf("%s = %v, want %s", field, meta[field], want)
		}
	}
	// Unconfigured social login answers 503 on the new route (proves it is
	// wired through the merged process, not a 404).
	startReq := httptest.NewRequest(http.MethodGet, "/c/auth/google/start", nil)
	startReq.Header.Set("Origin", "https://agtim.io")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, startReq)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /c/auth/google/start status = %d body=%s", rec.Code, rec.Body.String())
	}

	if err := a.Start(); err != nil {
		t.Fatalf("app.Start: %v", err)
	}

	// Wait for the HTTP listener.
	healthURL := "http://" + a.HTTPAddr() + "/healthz"
	deadline := time.Now().Add(3 * time.Second)
	httpReady := false
	for time.Now().Before(deadline) {
		resp, err := http.Get(healthURL)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				httpReady = true
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !httpReady {
		t.Fatalf("HTTP server did not become healthy at %s", healthURL)
	}

	// Verify the gRPC face registers user.v1.User, auth.v1.Auth and
	// agentowners.v1.AgentOwners in the same process via server reflection.
	conn, err := grpc.NewClient(a.RPCListenOn(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client := refl.NewServerReflectionClient(conn)
	stream, err := client.ServerReflectionInfo(ctx)
	if err != nil {
		t.Fatalf("reflection stream: %v", err)
	}
	if err := stream.Send(&refl.ServerReflectionRequest{
		MessageRequest: &refl.ServerReflectionRequest_ListServices{ListServices: "*"},
	}); err != nil {
		t.Fatalf("reflection send: %v", err)
	}
	var services []string
	for {
		resp, err := stream.Recv()
		if err != nil {
			t.Fatalf("reflection recv: %v", err)
		}
		if list := resp.GetListServicesResponse(); list != nil {
			for _, svc := range list.GetService() {
				services = append(services, svc.GetName())
			}
			break
		}
	}
	for _, required := range []string{"user.v1.User", "auth.v1.Auth", "agentowners.v1.AgentOwners"} {
		found := false
		for _, got := range services {
			if got == required {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("gRPC service %s not registered; got %v", required, services)
		}
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := a.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("app.Shutdown: %v", err)
	}

	// Both listeners must stop after shutdown.
	if resp, err := http.Get(healthURL); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("HTTP server still answered after shutdown: status=%d", resp.StatusCode)
	}
	select {
	case err := <-a.Errors():
		if err != nil {
			t.Fatalf("unexpected server error: %v", err)
		}
	default:
	}
}
