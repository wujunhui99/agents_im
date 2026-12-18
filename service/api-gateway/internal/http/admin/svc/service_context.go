// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package svc

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/admin/rpc/adminclient"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/audit"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/bootstrap"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/config"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/kube"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/llmprobe"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/llmstore"
	"github.com/wujunhui99/agents_im/service/identity/rpc/authclient"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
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
	// UserRPC / AuthRPC：BFF 编排「创建测试账户」（user-rpc 建号 + auth-rpc 设凭据）。
	UserRPC userclient.User
	AuthRPC authclient.Auth
	// DeviceAuth：admin 路由组中间件。先走 gateway/internal/auth 的 JWT + 活跃会话校验，
	// 再过 admin 账号闸（经 admin-rpc 校验请求者是 admin）。健康检查/metrics 不挂此中间件。
	DeviceAuth rest.Middleware
	// ConfigReader 只读 agents-im 命名空间的 ConfigMaps/Secrets。它通过
	// in-cluster ServiceAccount 访问 K8s API；本地开发缺少挂载时构造失败，
	// 请求返回 503，而不是让进程 panic 或静默降级。
	ConfigReader    kube.Reader
	ConfigReaderErr error
	// ConfigAudit 记录每次配置读取（结构化日志；不新建审计表）。
	ConfigAudit *audit.Recorder
	// LLMStore 是 Admin LLM 供应商与 Token 统计的数据层。它使用 api-gateway
	// 进程自带的 DATABASE_URL（与 UAT schema 一致）；未配置时请求返回 503，
	// 进程仍可正常启动。
	LLMStore    *llmstore.Store
	LLMStoreErr error
	// LLMWriter 与 ConfigReader 共用同一个 in-cluster 客户端：写 per-provider
	// Secret、合并 runtime ConfigMap、滚动重启 runtime Deployment。
	LLMWriter kube.Writer
	// LLMProber 是 Admin「拉取模型」的只读上游客户端（不持久化 key）。
	LLMProber llmprobe.Prober
	// LLM runtime 应用目标（默认 UAT；由部署环境变量覆盖）。
	LLMRuntimeDeployment string
	LLMRuntimeContainer  string
	LLMRuntimeConfigMap  string
	// PaymentRouterConfigMap is the non-secret ConfigMap the Admin payment
	// router control reads/updates. UAT defaults to agents-im-payment-router-uat;
	// production defaults to agents-im-payment-router (not writable by RBAC).
	PaymentRouterConfigMap string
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
	authRPC := authclient.NewAuth(authCli)
	configReader, configReaderErr := kube.NewInClusterReader()
	if configReaderErr != nil {
		log.Printf("admin config viewer unavailable (not running in-cluster with agents-im-admin): %v", configReaderErr)
	}
	llmDB, llmDBErr := func() (*llmstore.Store, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return llmstore.NewFromEnv(ctx)
	}()
	if llmDBErr != nil {
		// Do not log the raw error: a malformed DSN can echo credentials.
		log.Printf("admin LLM management unavailable (DATABASE_URL missing or unreachable)")
	}

	if created, err := bootstrap.EnsureAdminAccount(context.Background(), c.AdminBootstrap, userRPC, authRPC); err != nil {
		return nil, fmt.Errorf("bootstrap admin account: %w", err)
	} else if created {
		log.Printf("admin bootstrap account ensured for email %q", c.AdminBootstrap.BootstrapEmail())
	}
	return &ServiceContext{
		AdminConn:            cli.Conn(),
		Config:               c,
		AdminRPC:             adminRPC,
		UserRPC:              userRPC,
		AuthRPC:              authRPC,
		DeviceAuth:           chainMiddlewares(deviceAuth, adminOnlyMiddleware(adminRPC)),
		ConfigReader:         configReader,
		ConfigReaderErr:      configReaderErr,
		ConfigAudit:          audit.NewRecorder(),
		LLMStore:             llmDB,
		LLMStoreErr:          llmDBErr,
		LLMProber:            llmprobe.NewHTTP(),
		LLMWriter:            llmWriter(configReader, configReaderErr),
		LLMRuntimeDeployment: envOr("ADMIN_LLM_RUNTIME_DEPLOYMENT", defaultRuntimeName("agent-runtime")),
		LLMRuntimeContainer:  envOr("ADMIN_LLM_RUNTIME_CONTAINER", "agent-runtime"),
		LLMRuntimeConfigMap:  envOr("ADMIN_LLM_RUNTIME_CONFIGMAP", defaultRuntimeName("agent-runtime")),
		PaymentRouterConfigMap: envOr(
			"ADMIN_PAYMENT_ROUTER_CONFIGMAP",
			defaultRuntimeName("agents-im-payment-router"),
		),
	}, nil
}

// llmWriter returns the Kubernetes writer only when the in-cluster client
// exists; otherwise the logic layer reports a precise 503.
func llmWriter(reader *kube.Client, readerErr error) kube.Writer {
	if readerErr != nil || reader == nil {
		return nil
	}
	return reader
}

// defaultRuntimeName keeps the UAT suffix explicit instead of letting a
// production gateway address the UAT workload by accident.
func defaultRuntimeName(base string) string {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("AGENTS_IM_ENV")), "uat") {
		return base + "-uat"
	}
	return base
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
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

// adminOnlyMiddleware 校验请求者是 admin 账号。经 admin-rpc 取账号（admin-api 不碰 DB），
// 非 admin 返回 403。运行在 jwt + DeviceAuth 之后，请求者 user_id 已在 context。
func adminOnlyMiddleware(adminRPC adminclient.Admin) rest.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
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
}
