package svc

import (
	"testing"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/config"
)

// TestResolveGatewayTargetEnvOverridesYAML pins the environment contract that
// keeps UAT delivery realtime: deploy/k8s/uat.yaml sets MESSAGES_GATEWAY_TARGET
// to the UAT gateway headless Service, and that value MUST beat the value
// copied into the server-side agents-im-etc-uat ConfigMap (which still points
// at the production gateway). Before this, the YAML won, UAT msg-rpc broadcast
// every message_received to the production gateway (selector app=msg-gateway),
// and the UAT browser never received a frame even though the message was
// persisted and pullable.
func TestResolveGatewayTargetEnvOverridesYAML(t *testing.T) {
	const (
		yamlTarget = "msg-gateway-headless.agents-im.svc.cluster.local:9101"
		uatTarget  = "msg-gateway-uat-headless.agents-im.svc.cluster.local:9101"
	)

	tests := []struct {
		name     string
		yaml     string
		env      string
		extraEnv map[string]string
		want     string
	}{
		{
			name: "env overrides yaml",
			yaml: yamlTarget,
			env:  uatTarget,
			// The whole point: a drifted ConfigMap copy must not win.
			want: uatTarget,
		},
		{
			name: "yaml is the fallback when env is unset",
			yaml: yamlTarget,
			want: yamlTarget,
		},
		{
			name: "empty env falls back to yaml",
			yaml: yamlTarget,
			env:  "  ",
			want: yamlTarget,
		},
		{
			name: "env only",
			env:  uatTarget,
			want: uatTarget,
		},
		{
			name: "yaml expansion still works as fallback",
			yaml: "${TEST_GATEWAY_TARGET}",
			extraEnv: map[string]string{
				"TEST_GATEWAY_TARGET": yamlTarget,
			},
			want: yamlTarget,
		},
		{
			name: "both empty fails loud at the caller",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Set (or explicitly clear) the override so an ambient value in the
			// developer/CI shell cannot change the expectation.
			t.Setenv("MESSAGES_GATEWAY_TARGET", tt.env)
			for key, value := range tt.extraEnv {
				t.Setenv(key, value)
			}

			got := resolveGatewayTarget(config.GatewayConfig{Target: tt.yaml})
			if got != tt.want {
				t.Fatalf("resolveGatewayTarget(yaml=%q, env=%q) = %q, want %q", tt.yaml, tt.env, got, tt.want)
			}
		})
	}
}
