package config

import (
	"reflect"
	"testing"

	"github.com/zeromicro/go-zero/core/conf"
)

// Regression for the gateway split: api-gateway's own yaml must load through the
// same conf.MustLoad path the binary uses (REST domains + route table).
func TestMustLoadAPIGatewayYAML(t *testing.T) {
	var c Config
	conf.MustLoad("../../etc/api-gateway.yaml", &c, conf.UseEnv())
	if c.Name != "api-gateway" {
		t.Fatalf("name=%q", c.Name)
	}
	if c.Port != 8080 {
		t.Fatalf("http port=%d, want 8080", c.Port)
	}
	if c.RoutesFile == "" {
		t.Fatal("routes file is empty")
	}
	if len(c.User.UserRPC.Endpoints) == 0 || c.User.UserRPC.Endpoints[0] != "127.0.0.1:9090" {
		t.Fatalf("user rpc endpoints=%v", c.User.UserRPC.Endpoints)
	}
	if c.SessionCache.TTLMillis != 2000 || c.SessionCache.MaxEntries != 20000 {
		t.Fatalf("session cache = %+v, want 2000ms/20000", c.SessionCache)
	}
}

// TestAPIGatewayConfigHasNoRealtimeSurface is the split boundary: api-gateway
// must not grow WebSocket / presence / push-gRPC configuration back.
func TestAPIGatewayConfigHasNoRealtimeSurface(t *testing.T) {
	typ := reflect.TypeOf(Config{})
	for _, field := range []string{
		"WSPort", "Presence", "GatewayWS", "GatewayGRPC", "MsgRPC",
	} {
		if _, ok := typ.FieldByName(field); ok {
			t.Fatalf("api-gateway config must not own realtime field %q", field)
		}
	}
}
