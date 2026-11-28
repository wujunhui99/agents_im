package config

import (
	"testing"

	"github.com/zeromicro/go-zero/core/conf"
)

// Regression for #657/#704: the aggregated gateway yaml must load through the same
// conf.MustLoad path the binary uses, including the optional Tracing/Redis blocks
// and the WS/gRPC faces alongside the HTTP domain configs.
func TestMustLoadGatewayYAML(t *testing.T) {
	var c Config
	conf.MustLoad("../../etc/gateway.yaml", &c, conf.UseEnv())
	if c.Name != "gateway" {
		t.Fatalf("name=%q", c.Name)
	}
	if c.Port != 8080 {
		t.Fatalf("http port=%d, want 8080", c.Port)
	}
	if c.WSPort != 8084 {
		t.Fatalf("ws port=%d, want 8084", c.WSPort)
	}
	if c.GatewayGRPC.ListenOn != "0.0.0.0:9101" {
		t.Fatalf("gateway grpc listen_on=%q", c.GatewayGRPC.ListenOn)
	}
	if c.MsgRPC.Target == "" {
		t.Fatal("msg rpc target is empty")
	}
	if c.User.UserRPC.Endpoints[0] != "127.0.0.1:9090" {
		t.Fatalf("user rpc endpoints=%v", c.User.UserRPC.Endpoints)
	}
}
