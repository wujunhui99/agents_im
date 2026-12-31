package svc

import (
	"testing"

	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/user/config"
)

func TestNewServiceContextRequiresUserRPCConfig(t *testing.T) {
	_, err := NewServiceContext(config.Config{}, nil)
	if err == nil {
		t.Fatalf("NewServiceContext accepted missing UserRPC config")
	}
}
