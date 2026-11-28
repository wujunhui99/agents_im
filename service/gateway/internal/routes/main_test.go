package routes

import (
	"os"
	"testing"

	"github.com/zeromicro/go-zero/rest/httpx"

	"github.com/wujunhui99/agents_im/pkg/response"
)

// TestMain installs the gateway's shared error renderer so route tests assert the
// same {code,message} envelopes production returns.
func TestMain(m *testing.M) {
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	os.Exit(m.Run())
}
