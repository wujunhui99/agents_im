package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/media/svc"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// notFoundMediaClient returns a gRPC NotFound status from GetAvatarDisplayURL,
// mirroring media-rpc behaviour for a missing/non-avatar media id.
type notFoundMediaClient struct{}

func (notFoundMediaClient) CreateUploadIntent(context.Context, *mediaclient.CreateUploadIntentRequest, ...grpc.CallOption) (*mediaclient.CreateUploadIntentResponse, error) {
	return nil, status.Error(codes.NotFound, "media object not found")
}

func (notFoundMediaClient) CompleteUpload(context.Context, *mediaclient.CompleteUploadRequest, ...grpc.CallOption) (*mediaclient.CompleteUploadResponse, error) {
	return nil, status.Error(codes.NotFound, "media object not found")
}

func (notFoundMediaClient) GetMedia(context.Context, *mediaclient.GetMediaRequest, ...grpc.CallOption) (*mediaclient.MediaObject, error) {
	return nil, status.Error(codes.NotFound, "media object not found")
}

func (notFoundMediaClient) GetDownloadURL(context.Context, *mediaclient.GetDownloadURLRequest, ...grpc.CallOption) (*mediaclient.GetDownloadURLResponse, error) {
	return nil, status.Error(codes.NotFound, "media object not found")
}

func (notFoundMediaClient) GetDownloadURLs(context.Context, *mediaclient.GetDownloadURLsRequest, ...grpc.CallOption) (*mediaclient.GetDownloadURLsResponse, error) {
	return nil, status.Error(codes.NotFound, "media object not found")
}

func (notFoundMediaClient) GetAvatarDisplayURL(context.Context, *mediaclient.GetAvatarDisplayURLRequest, ...grpc.CallOption) (*mediaclient.GetDownloadURLResponse, error) {
	return nil, status.Error(codes.NotFound, "media object not found")
}

func (notFoundMediaClient) ValidateAvatarMedia(context.Context, *mediaclient.ValidateAvatarMediaRequest, ...grpc.CallOption) (*mediaclient.ValidateMediaResponse, error) {
	return nil, status.Error(codes.NotFound, "media object not found")
}

func (notFoundMediaClient) ValidateMessageMedia(context.Context, *mediaclient.ValidateMessageMediaRequest, ...grpc.CallOption) (*mediaclient.ValidateMediaResponse, error) {
	return nil, status.Error(codes.NotFound, "media object not found")
}

// allowAllMiddleware is a route-registration stub: these tests only exercise the
// public avatar route, so the authenticated group's middleware never runs.
func allowAllMiddleware(next http.HandlerFunc) http.HandlerFunc { return next }

// TestGetAvatarHandlerMapsRPCNotFoundTo404 guards the regression where a gRPC
// NotFound from media-rpc surfaced as HTTP 500 instead of 404 (#390).
func TestGetAvatarHandlerMapsRPCNotFoundTo404(t *testing.T) {
	svcCtx := &svc.ServiceContext{
		ResourceRPC: notFoundMediaClient{},
		DeviceAuth:  allowAllMiddleware,
	}

	// Production wires this in gateway.go; httpx error handler is process-global.
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)

	resp := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/media/avatars/med_missing", nil)
	req = pathvar.WithVars(req, map[string]string{"media_id": "med_missing"})
	GetAvatarHandler(svcCtx)(resp, req)

	if resp.Code != http.StatusNotFound {
		t.Fatalf("avatar not-found status = %d, want 404; body = %s", resp.Code, resp.Body.String())
	}
	if !strings.Contains(resp.Body.String(), "NOT_FOUND") {
		t.Fatalf("avatar not-found body = %s, want NOT_FOUND code", resp.Body.String())
	}
}
