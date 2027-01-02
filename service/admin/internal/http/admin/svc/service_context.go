// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package svc

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/admin/adminclient"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/audit"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/bootstrap"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/config"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/kube"
	"github.com/wujunhui99/agents_im/service/admin/internal/signupmetrics"
	"github.com/wujunhui99/agents_im/service/auth/authclient"
	"github.com/wujunhui99/agents_im/service/auth/userclient"
	adminpb "github.com/wujunhui99/agents_im_protocol/admin/v1"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/zrpc"

	"google.golang.org/grpc"
)

var (
	ErrAdminRPCConfigRequired = errors.New("admin rpc client config is required")
	ErrUserRPCConfigRequired  = errors.New("user rpc client config is required")
	ErrAuthRPCConfigRequired  = errors.New("auth rpc client config is required")
)

type ServiceContext struct {
	Config    config.Config
	AdminConn *grpc.ClientConn
	AdminRPC  adminclient.Admin
	// UserRPC：BFF 编排「创建测试账户」（仅 user-rpc 建号；不再写密码凭据）。
	UserRPC userclient.User
	// DeviceAuth：admin 路由组中间件。先走 gateway/internal/auth 的 JWT + 活跃会话校验，
	// 再过 admin 账号闸（经 admin 校验请求者是 admin）。健康检查/metrics 不挂此中间件。
	DeviceAuth rest.Middleware
	// ConfigReader 只读 agents-im 命名空间的 ConfigMaps/Secrets。它通过
	// in-cluster ServiceAccount 访问 K8s API；本地开发缺少挂载时构造失败，
	// 请求返回 503，而不是让进程 panic 或静默降级。
	ConfigReader    kube.Reader
	ConfigReaderErr error
	// ConfigAudit 记录每次配置读取（结构化日志；不新建审计表）。
	ConfigAudit *audit.Recorder
	// SignupMetrics is the read-only signup attribution + activation funnel
	// projection. NewServiceContext always wires it from DataSource; tests may
	// inject a fake.
	SignupMetrics SignupMetricsReader
}

// SignupMetricsReader is the attribution/funnel read boundary used by the admin
// BFF handlers. *signupmetrics.Store implements it.
type SignupMetricsReader interface {
	Attributions(ctx context.Context, refs []string) (map[string]signupmetrics.Attribution, error)
	ActivationFunnel(ctx context.Context, since, until time.Time) ([]signupmetrics.ChannelFunnel, error)
}

func NewServiceContext(c config.Config, deviceAuth rest.Middleware) (*ServiceContext, error) {
	if !hasRPCClientConfig(c.AdminRPC) {
		return nil, ErrAdminRPCConfigRequired
	}
	cli, err := zrpc.NewClient(c.AdminRPC)
	if err != nil {
		return nil, err
	}
	adminRPC := adminclient.NewAdmin(cli)
	if !hasRPCClientConfig(c.UserRPC) {
		return nil, ErrUserRPCConfigRequired
	}
	userCli, err := zrpc.NewClient(c.UserRPC)
	if err != nil {
		return nil, err
	}
	userRPC := userclient.NewUser(userCli)
	if !hasRPCClientConfig(c.AuthRPC) {
		return nil, ErrAuthRPCConfigRequired
	}
	authCli, err := zrpc.NewClient(c.AuthRPC)
	if err != nil {
		return nil, err
	}
	authRPC := authclient.NewAdminAuth(authCli)
	metricsStore, err := signupmetrics.New(c.DataSource)
	if err != nil {
		return nil, err
	}
	configReader, configReaderErr := kube.NewInClusterReader()
	if configReaderErr != nil {
		log.Printf("admin config viewer unavailable (not running in-cluster with agents-im-admin): %v", configReaderErr)
	}

	if created, err := bootstrap.EnsureAdminAccount(context.Background(), c.AdminBootstrap, userRPC, authRPC); err != nil {
		return nil, fmt.Errorf("bootstrap admin account: %w", err)
	} else if created {
		log.Printf("admin bootstrap account ensured for email %q", c.AdminBootstrap.BootstrapEmail())
	}
	return &ServiceContext{
		AdminConn:       cli.Conn(),
		Config:          c,
		AdminRPC:        adminRPC,
		UserRPC:         userRPC,
		DeviceAuth:      chainMiddlewares(deviceAuth, adminOnlyMiddleware(adminRPC)),
		ConfigReader:    configReader,
		ConfigReaderErr: configReaderErr,
		ConfigAudit:     audit.NewRecorder(),
		SignupMetrics:   metricsStore,
	}, nil
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}

// chainMiddlewares 按声明顺序串起多个中间件：chainMiddlewares(a, b) 执行顺序为 a → b → handler。
func chainMiddlewares(mws ...rest.Middleware) rest.Middleware {
	return func(final http.HandlerFunc) http.HandlerFunc {
		for i := len(mws) - 1; i >= 0; i-- {
			final = mws[i](final)
		}
		return final
	}
}

// AdminAccountGate 校验请求者是 admin 账号。经 admin 取账号（admin-api 不碰 DB），
// 非 admin 返回 403；admin RPC 未配置时 fail-closed 返回 503。请求者 user_id 必须
// 已经在 context（api-gateway JWT 中间件或 domainhttp 的可信身份头恢复）。
// 它既被 DeviceAuth 中间件使用，也被 httpapi 逐路由包裹作为边缘角色校验之外的纵深防御。
func AdminAccountGate(adminRPC adminclient.Admin, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if adminRPC == nil {
			httpx.ErrorCtx(r.Context(), w, apperror.ServiceUnavailable("admin authorization is not configured"))
			return
		}
		userID, err := ctxuser.UserID(r.Context())
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		detail, err := adminRPC.GetUserDetail(r.Context(), &adminpb.UserDetailRequest{AccountId: userID})
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, rpcerror.FromStatus(err))
			return
		}
		if detail.GetUser().GetAccountType() != string(model.AccountTypeAdmin) {
			httpx.ErrorCtx(r.Context(), w, apperror.Forbidden("admin account is required"))
			return
		}
		next(w, r)
	}
}

// adminOnlyMiddleware 校验请求者是 admin 账号。经 admin 取账号（admin-api 不碰 DB），
// 非 admin 返回 403。运行在 jwt + DeviceAuth 之后，请求者 user_id 已在 context。
func adminOnlyMiddleware(adminRPC adminclient.Admin) rest.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return AdminAccountGate(adminRPC, next)
	}
}
