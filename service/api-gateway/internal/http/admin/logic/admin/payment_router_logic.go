package admin

import (
	"context"
	"os"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/kube"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/types"
	"github.com/zeromicro/go-zero/core/logx"
)

const (
	paymentProviderCreem        = "creem"
	paymentProviderWaffo        = "waffo"
	paymentProviderAlipay       = "alipay"
	paymentRouterStrategySingle = "single"
	paymentRouterConfigMapBase  = "agents-im-payment-router"
)

// PaymentRouterLogic reads and updates the static payment-router ConfigMap.
// It is the only admin writer for that ConfigMap and never touches a provider
// Secret: the BFF mounts both provider secrets independently.
type PaymentRouterLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPaymentRouterLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PaymentRouterLogic {
	return &PaymentRouterLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// configMapName keeps the UAT suffix explicit. Production defaults to a name
// that RBAC does not allow this ServiceAccount to update, so the write path is
// effectively UAT-only unless an operator deliberately configures otherwise.
func (l *PaymentRouterLogic) configMapName() string {
	if l.svcCtx != nil && strings.TrimSpace(l.svcCtx.PaymentRouterConfigMap) != "" {
		return strings.TrimSpace(l.svcCtx.PaymentRouterConfigMap)
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("AGENTS_IM_ENV")), "uat") {
		return paymentRouterConfigMapBase + "-uat"
	}
	return paymentRouterConfigMapBase
}

func (l *PaymentRouterLogic) reader() (kube.Reader, error) {
	if l.svcCtx == nil || l.svcCtx.ConfigReader == nil || l.svcCtx.ConfigReaderErr != nil {
		return nil, apperror.ServiceUnavailable(
			"admin config viewer is unavailable: gateway is not running in-cluster with the agents-im-admin ServiceAccount",
		)
	}
	return l.svcCtx.ConfigReader, nil
}

func (l *PaymentRouterLogic) writer() (kube.Writer, error) {
	if l.svcCtx == nil || l.svcCtx.LLMWriter == nil {
		return nil, apperror.ServiceUnavailable(
			"admin payment router is unavailable: gateway is not running in-cluster with the agents-im-admin ServiceAccount",
		)
	}
	return l.svcCtx.LLMWriter, nil
}

func configMapValue(detail kube.ConfigMapDetail, key string) string {
	for _, entry := range detail.Entries {
		if entry.Key == key && !entry.Masked {
			return strings.TrimSpace(entry.Value)
		}
	}
	return ""
}

func normalizePaymentProvider(value string) (string, error) {
	provider := strings.ToLower(strings.TrimSpace(value))
	switch provider {
	case paymentProviderCreem, paymentProviderWaffo, paymentProviderAlipay:
		return provider, nil
	default:
		return "", apperror.InvalidArgument(`provider must be "creem", "waffo" or "alipay"`)
	}
}

func paymentRouterData(name, provider, strategy string) types.AdminPaymentRouterData {
	if strategy == "" {
		strategy = paymentRouterStrategySingle
	}
	return types.AdminPaymentRouterData{
		Provider:           provider,
		Strategy:           strategy,
		ConfigMap:          name,
		Configured:         provider != "",
		AvailableProviders: []string{paymentProviderCreem, paymentProviderWaffo, paymentProviderAlipay},
	}
}

// Get reads the current provider/strategy from the ConfigMap. It returns a
// human-readable not-found error when the UAT ConfigMap has not been applied.
func (l *PaymentRouterLogic) Get(_ *types.AdminPaymentRouterReq) (*types.AdminPaymentRouterResp, error) {
	reader, err := l.reader()
	if err != nil {
		return nil, err
	}
	name := l.configMapName()
	detail, err := reader.GetConfigMap(l.ctx, name)
	if err != nil {
		return nil, configReadError(err)
	}
	provider := configMapValue(detail, "provider")
	strategy := configMapValue(detail, "strategy")
	if strategy == "" {
		strategy = paymentRouterStrategySingle
	}
	return &types.AdminPaymentRouterResp{
		Code:    codeOK,
		Message: messageOK,
		Data:    paymentRouterData(name, provider, strategy),
	}, nil
}

// Update validates the target provider, then merges provider/strategy into the
// existing ConfigMap (other keys are preserved by UpdateConfigMapData).
func (l *PaymentRouterLogic) Update(req *types.AdminPaymentRouterUpdateReq) (*types.AdminPaymentRouterResp, error) {
	provider, err := normalizePaymentProvider(req.Provider)
	if err != nil {
		return nil, err
	}
	writer, err := l.writer()
	if err != nil {
		return nil, err
	}
	reader, err := l.reader()
	if err != nil {
		return nil, err
	}
	name := l.configMapName()
	detail, err := reader.GetConfigMap(l.ctx, name)
	if err != nil {
		return nil, configReadError(err)
	}
	strategy := configMapValue(detail, "strategy")
	if strategy == "" {
		strategy = paymentRouterStrategySingle
	}
	if strategy != paymentRouterStrategySingle {
		return nil, apperror.InvalidArgument(
			`payment router strategy must be "single"; only static single-provider routing is implemented`,
		)
	}
	if err := writer.UpdateConfigMapData(l.ctx, name, map[string]string{
		"provider": provider,
		"strategy": strategy,
	}); err != nil {
		return nil, apperror.ServiceUnavailable(
			"could not update the payment router ConfigMap: " + safeWriteMessage(err),
		)
	}
	return &types.AdminPaymentRouterResp{
		Code:    codeOK,
		Message: messageOK,
		Data:    paymentRouterData(name, provider, strategy),
	}, nil
}
