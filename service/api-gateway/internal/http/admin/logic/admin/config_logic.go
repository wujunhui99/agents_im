package admin

import (
	"context"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/kube"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/types"

	"github.com/zeromicro/go-zero/core/logx"
)

// ConfigLogic serves the read-only admin config viewer. It only reaches the
// fixed agents-im namespace through svc.ConfigReader; no write path exists.
type ConfigLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewConfigLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ConfigLogic {
	return &ConfigLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ConfigLogic) ListConfigMaps(_ *types.AdminConfigMapListReq) (*types.AdminConfigMapListResp, error) {
	reader, err := l.reader()
	if err != nil {
		return nil, err
	}
	items, err := reader.ListConfigMaps(l.ctx)
	if err != nil {
		return nil, configReadError(err)
	}
	data := types.AdminConfigMapListData{Items: make([]types.AdminConfigMapSummary, 0, len(items))}
	for _, item := range items {
		data.Items = append(data.Items, types.AdminConfigMapSummary{
			Name:      item.Name,
			KeyCount:  item.KeyCount,
			CreatedAt: formatTime(item.CreatedAt),
		})
	}
	return &types.AdminConfigMapListResp{Code: codeOK, Message: messageOK, Data: data}, nil
}

func (l *ConfigLogic) GetConfigMap(req *types.AdminConfigMapReq) (*types.AdminConfigMapDetailResp, error) {
	reader, err := l.reader()
	if err != nil {
		return nil, err
	}
	detail, err := reader.GetConfigMap(l.ctx, req.Name)
	if err != nil {
		return nil, configReadError(err)
	}
	keys := make([]types.AdminConfigMapKey, 0, len(detail.Entries))
	for _, entry := range detail.Entries {
		keys = append(keys, types.AdminConfigMapKey{
			Key:    entry.Key,
			Value:  entry.Value,
			Masked: entry.Masked,
			Length: entry.Length,
		})
	}
	return &types.AdminConfigMapDetailResp{
		Code:    codeOK,
		Message: messageOK,
		Data: types.AdminConfigMapDetail{
			Name:      detail.Name,
			Namespace: detail.Namespace,
			CreatedAt: formatTime(detail.CreatedAt),
			Data:      keys,
		},
	}, nil
}

func (l *ConfigLogic) ListSecrets(_ *types.AdminSecretListReq) (*types.AdminSecretListResp, error) {
	reader, err := l.reader()
	if err != nil {
		return nil, err
	}
	items, err := reader.ListSecrets(l.ctx)
	if err != nil {
		return nil, configReadError(err)
	}
	data := types.AdminSecretListData{Items: make([]types.AdminSecretSummary, 0, len(items))}
	for _, item := range items {
		data.Items = append(data.Items, types.AdminSecretSummary{
			Name:      item.Name,
			Type:      item.Type,
			KeyCount:  item.KeyCount,
			CreatedAt: formatTime(item.CreatedAt),
		})
	}
	return &types.AdminSecretListResp{Code: codeOK, Message: messageOK, Data: data}, nil
}

func (l *ConfigLogic) GetSecret(req *types.AdminSecretReq) (*types.AdminSecretDetailResp, error) {
	reader, err := l.reader()
	if err != nil {
		return nil, err
	}
	detail, err := reader.GetSecret(l.ctx, req.Name)
	if err != nil {
		return nil, configReadError(err)
	}
	keys := make([]types.AdminSecretKey, 0, len(detail.Keys))
	for _, key := range detail.Keys {
		keys = append(keys, types.AdminSecretKey{
			Key:    key.Key,
			Length: key.Length,
			Masked: kube.Mask,
		})
	}
	return &types.AdminSecretDetailResp{
		Code:    codeOK,
		Message: messageOK,
		Data: types.AdminSecretDetail{
			Name:      detail.Name,
			Namespace: detail.Namespace,
			Type:      detail.Type,
			CreatedAt: formatTime(detail.CreatedAt),
			Keys:      keys,
		},
	}, nil
}

func (l *ConfigLogic) reader() (kube.Reader, error) {
	if l.svcCtx == nil || l.svcCtx.ConfigReader == nil {
		return nil, apperror.ServiceUnavailable(
			"admin config viewer is unavailable: gateway is not running in-cluster with the agents-im-admin ServiceAccount",
		)
	}
	if l.svcCtx.ConfigReaderErr != nil {
		return nil, apperror.ServiceUnavailable(
			"admin config viewer is unavailable: gateway is not running in-cluster with the agents-im-admin ServiceAccount",
		)
	}
	return l.svcCtx.ConfigReader, nil
}

// configReadError maps reader failures to HTTP-safe application errors. Reader
// errors are constructed without Secret values; unexpected errors still collapse
// to a generic service-unavailable message.
func configReadError(err error) error {
	message := err.Error()
	switch {
	case strings.Contains(message, "not found"):
		return apperror.NotFound(message)
	case strings.Contains(message, "denied") || strings.Contains(message, "rejected"):
		return apperror.Forbidden(message)
	default:
		return apperror.ServiceUnavailable("admin config viewer could not read the Kubernetes API")
	}
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}
