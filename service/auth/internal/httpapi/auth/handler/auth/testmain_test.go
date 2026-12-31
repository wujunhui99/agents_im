package auth

import (
	"os"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// TestMain installs the production error envelope/status mapper so handler
// tests exercise the same HTTP statuses as the running gateway.
func TestMain(m *testing.M) {
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	os.Exit(m.Run())
}
