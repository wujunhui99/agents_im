package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/media/svc"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/zeromicro/go-zero/rest/pathvar"
	"google.golang.org/grpc"
)

// stubMediaClient is a no-network mediaclient.Media for handler tests.
type stubMediaClient struct {
	avatarURL string
}

func (s stubMediaClient) CreateUploadIntent(context.Context, *mediaclient.CreateUploadIntentRequest, ...grpc.CallOption) (*mediaclient.CreateUploadIntentResponse, error) {
	return &mediaclient.CreateUploadIntentResponse{}, nil
}

func (s stubMediaClient) CompleteUpload(context.Context, *mediaclient.CompleteUploadRequest, ...grpc.CallOption) (*mediaclient.CompleteUploadResponse, error) {
	return &mediaclient.CompleteUploadResponse{}, nil
}

func (s stubMediaClient) GetMedia(context.Context, *mediaclient.GetMediaRequest, ...grpc.CallOption) (*mediaclient.MediaObject, error) {
	return &mediaclient.MediaObject{}, nil
}

func (s stubMediaClient) GetDownloadURL(context.Context, *mediaclient.GetDownloadURLRequest, ...grpc.CallOption) (*mediaclient.GetDownloadURLResponse, error) {
	return &mediaclient.GetDownloadURLResponse{}, nil
}

func (s stubMediaClient) GetDownloadURLs(context.Context, *mediaclient.GetDownloadURLsRequest, ...grpc.CallOption) (*mediaclient.GetDownloadURLsResponse, error) {
	return &mediaclient.GetDownloadURLsResponse{}, nil
}

func (s stubMediaClient) GetAvatarDisplayURL(_ context.Context, in *mediaclient.GetAvatarDisplayURLRequest, _ ...grpc.CallOption) (*mediaclient.GetDownloadURLResponse, error) {
	return &mediaclient.GetDownloadURLResponse{MediaId: in.GetMediaId(), DownloadUrl: s.avatarURL}, nil
}

func (s stubMediaClient) ValidateAvatarMedia(context.Context, *mediaclient.ValidateAvatarMediaRequest, ...grpc.CallOption) (*mediaclient.ValidateMediaResponse, error) {
	return &mediaclient.ValidateMediaResponse{}, nil
}

func (s stubMediaClient) ValidateMessageMedia(context.Context, *mediaclient.ValidateMessageMediaRequest, ...grpc.CallOption) (*mediaclient.ValidateMediaResponse, error) {
	return &mediaclient.ValidateMediaResponse{}, nil
}

func TestGetAvatarHandlerRedirects(t *testing.T) {
	const wantURL = "https://agenticim.xyz/agents-im-media/avatar/x/med_y.jpg?sig=abc"
	svcCtx := &svc.ServiceContext{
		ResourceRPC: stubMediaClient{avatarURL: wantURL},
		DeviceAuth:  allowAllMiddleware,
	}

	resp := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/media/avatars/med_y", nil)
	req = pathvar.WithVars(req, map[string]string{"media_id": "med_y"})
	GetAvatarHandler(svcCtx)(resp, req)
	if resp.Code != http.StatusTemporaryRedirect {
		t.Fatalf("avatar status = %d, body = %s", resp.Code, resp.Body.String())
	}
	if got := resp.Header().Get("Location"); got != wantURL {
		t.Fatalf("redirect location = %q, want %q", got, wantURL)
	}
}
