// Package httpapi hosts resource's own domain HTTP API: the media BFF handlers
// moved from api-gateway (issue #792), exposed through a static embedded route
// table. Identity and rate limiting are enforced by the edge gateway.
package httpapi

import (
	_ "embed"
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/domainhttp"
	"github.com/wujunhui99/agents_im/pkg/health"
	mediahandler "github.com/wujunhui99/agents_im/service/resource/internal/http/media/handler"
	mediasvc "github.com/wujunhui99/agents_im/service/resource/internal/http/media/svc"
)

//go:embed routes.yaml
var routesYAML []byte

// NewHandler assembles the resource domain HTTP handler. All routes are public
// at this layer; pkg/domainhttp restores the gateway-injected X-Agents-*
// headers into ctxuser claims before invoking the moved BFF handlers.
func NewHandler(serviceName string, mediaCtx *mediasvc.ServiceContext) (http.Handler, error) {
	domainHandler, err := domainhttp.NewHandler("resource", routesYAML, map[string]http.HandlerFunc{
		"media.create_upload_intent": mediahandler.CreateUploadIntentHandler(mediaCtx),
		"media.complete_upload":      mediahandler.CompleteUploadHandler(mediaCtx),
		"media.get_download_url":     mediahandler.GetDownloadURLHandler(mediaCtx),
		"media.get_avatar":           mediahandler.GetAvatarHandler(mediaCtx),
	})
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", health.LivenessHandler(serviceName))
	mux.Handle("/", domainHandler)
	return mux, nil
}
