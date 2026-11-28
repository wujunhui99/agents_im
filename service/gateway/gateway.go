// gateway 是 agents_im 唯一的边缘网关：一个进程同时承载三张面。
//
//   - HTTP API（RestConf.Host:RestConf.Port，8080）：原 apigateway 的
//     user/auth/friends/groups/msg/media/admin 七个域名路由与中间件；
//   - WebSocket（RestConf.Host:WSPort，8084）：原 msggateway 的 /ws 升级、连接表、
//     presence 心跳与内部下行路由；
//   - 下行推送 gRPC（GatewayGRPC.ListenOn，9101）：gateway.v1.GatewayService，
//     msg-rpc 的 pipeline 经 k8s headless DNS 广播 BatchPushEvents，本实例只投递自己持有的连接。
//
// 三者共享一份 Config、一个 Redis 客户端、一套 JWT/jti 鉴权（internal/auth）：
// 同一次登录换 jti 会同时让旧 token 的 HTTP 请求与 WS 连接失效。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/presence"
	"github.com/wujunhui99/agents_im/pkg/response"
	gatewayauth "github.com/wujunhui99/agents_im/service/gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/gateway/internal/config"
	gatewaypush "github.com/wujunhui99/agents_im/service/gateway/internal/gateway"
	adminsvc "github.com/wujunhui99/agents_im/service/gateway/internal/http/admin/svc"
	authsvc "github.com/wujunhui99/agents_im/service/gateway/internal/http/auth/svc"
	friendssvc "github.com/wujunhui99/agents_im/service/gateway/internal/http/friends/svc"
	groupssvc "github.com/wujunhui99/agents_im/service/gateway/internal/http/groups/svc"
	mediasvc "github.com/wujunhui99/agents_im/service/gateway/internal/http/media/svc"
	msgsvc "github.com/wujunhui99/agents_im/service/gateway/internal/http/msg/svc"
	usersvc "github.com/wujunhui99/agents_im/service/gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/gateway/internal/routes"
	gatewayws "github.com/wujunhui99/agents_im/service/gateway/internal/ws"
	wsbackend "github.com/wujunhui99/agents_im/service/gateway/internal/ws/backend"
	"github.com/wujunhui99/agents_im/service/msg/rpc/msgclient"
	gatewaypb "github.com/wujunhui99/agents_im_protocol/gateway/v1"
)

func main() {
	configFile := flag.String("f", "etc/gateway.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

// run loads the aggregated config and starts the HTTP API, the WebSocket face and
// the downstream-push gRPC server in one process, all sharing the same config,
// Redis client and JWT/jti authenticator.
func run(configFile string) {
	observability.InstallRedactingLogger()
	observability.StartPProfFromEnv("PPROF_ADDR")
	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())

	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)

	shutdownTracing, err := observability.InitServiceTracing(context.Background(), c.Tracing, c.Name)
	if err != nil {
		log.Fatalf("init tracing: %v", err)
	}
	defer func() {
		if err := observability.ShutdownTracing(shutdownTracing); err != nil {
			log.Printf("shutdown tracing: %v", err)
		}
	}()

	// 共享基础设施：一个 Redis 客户端同时承载活跃会话（jti）与 presence。
	redisClient := newSharedRedisClient(c.Redis)
	defer func() {
		if err := redisClient.Close(); err != nil {
			log.Printf("close redis client: %v", err)
		}
	}()
	sessionStore := middleware.NewRedisSessionStoreWithClient(redisClient)
	authenticator := gatewayauth.New(c.Auth, sessionStore).
		WithSessionCache(gatewayauth.SessionCacheOptions{
			TTL:        time.Duration(c.SessionCache.TTLMillis) * time.Millisecond,
			MaxEntries: c.SessionCache.MaxEntries,
		})
	httpAuth := authenticator.HTTPMiddleware()

	presenceStore, err := presence.NewStoreWithClient(c.Presence, redisClient)
	if err != nil {
		log.Fatalf("build presence store: %v", err)
	}

	if !hasRPCClientConfig(c.MsgRPC) {
		log.Fatalf("msg rpc client config is required (MsgRPC.Target / MSG_RPC_TARGET)")
	}
	msgCli, err := zrpc.NewClient(c.MsgRPC)
	if err != nil {
		log.Fatalf("build msg rpc client: %v", err)
	}
	messageBackend := wsbackend.NewMsgRPCBackend(msgclient.NewMsg(msgCli))

	wsServer := gatewayws.NewServer(
		c.Auth,
		messageBackend,
		gatewayws.WithAuthenticator(authenticator),
		gatewayws.WithPresenceStore(presenceStore),
		gatewayws.WithPresenceTTL(presence.HeartbeatTTL(c.Presence)),
		gatewayws.WithInstanceID(gatewayInstanceID()),
		gatewayws.WithGatewayWSConfig(c.GatewayWS),
	)

	// --- HTTP API face (go-zero rest, port 8080) ---
	userCtx, err := usersvc.NewServiceContext(c.User, httpAuth)
	if err != nil {
		log.Fatalf("build user api context: %v", err)
	}
	authCtx, err := authsvc.NewServiceContext(c.AuthAPI)
	if err != nil {
		log.Fatalf("build auth api context: %v", err)
	}
	friendsCtx, err := friendssvc.NewServiceContext(c.Friends, httpAuth)
	if err != nil {
		log.Fatalf("build friends api context: %v", err)
	}
	groupsCtx, err := groupssvc.NewServiceContext(c.Groups, httpAuth)
	if err != nil {
		log.Fatalf("build groups api context: %v", err)
	}
	msgCtx, err := msgsvc.NewServiceContext(c.Msg, httpAuth)
	if err != nil {
		log.Fatalf("build msg api context: %v", err)
	}
	adminCtx, err := adminsvc.NewServiceContext(c.Admin, httpAuth)
	if err != nil {
		log.Fatalf("build admin api context: %v", err)
	}
	mediaCtx, err := mediasvc.NewServiceContext(c.Media, httpAuth)
	if err != nil {
		log.Fatalf("build media api context: %v", err)
	}

	// --- HTTP API face: config-driven route table (ConfigMap + hot reload) ---
	// Probes stay code-registered by name but are still routed through the table, so
	// the ConfigMap decides they are served; health endpoints never require auth.
	probes := map[string]http.HandlerFunc{
		"healthz": healthHandler(c.Name),
		"readyz": health.ReadinessHandler(c.Name, func(*http.Request) []health.Check {
			return []health.Check{
				health.ComponentCheck("http_domains", true, "wired"),
				health.ComponentCheck("websocket_server", wsServer.Ready() == nil, readinessMessage(wsServer.Ready())),
				health.ComponentCheck("message_backend", messageBackend != nil, "configured"),
				health.ComponentCheck("presence_store", presenceStore != nil, "configured"),
			}
		}),
		"metrics": observability.MetricsHandler(),
	}
	contexts := httpDomainContexts{
		User:    userCtx,
		Auth:    authCtx,
		Friends: friendsCtx,
		Groups:  groupsCtx,
		Msg:     msgCtx,
		Admin:   adminCtx,
		Media:   mediaCtx,
	}
	catalog, err := buildUpstreamCatalog(contexts)
	if err != nil {
		log.Fatalf("build upstream catalog: %v", err)
	}
	handlers, err := buildHandlerRegistry(contexts, probes)
	if err != nil {
		log.Fatalf("build handler registry: %v", err)
	}
	routeManager, err := routes.NewManager(routes.ManagerOptions{
		Path: resolveRoutesFile(configFile, c.RoutesFile),
		Options: routes.Options{
			Handlers: handlers,
			Catalog:  catalog,
			Roles:    routes.NewAdminRoleResolver(contexts.Admin.AdminConn),
			Auth:     routes.Middleware(httpAuth),
		},
	})
	if err != nil {
		// Startup failure first: an unknown routing table must never serve traffic.
		log.Fatalf("gateway routes: %v", err)
	}
	routeStats := routeManager.Stats()
	log.Printf("gateway http routes file=%s version=%d total=%d rpc=%d handler=%d",
		routeStats.ConfigPath, routeStats.Version, routeStats.Total, routeStats.RPC, routeStats.Handler)
	routeCtx, stopRouteWatcher := context.WithCancel(context.Background())
	defer stopRouteWatcher()
	go routeManager.Run(routeCtx)

	apiServer := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", c.Host, c.Port),
		Handler:           observability.TraceMiddleware(routeManager),
		ReadHeaderTimeout: 5 * time.Second,
	}
	apiErrCh := make(chan error, 1)
	go func() {
		log.Printf("%s http api listening on %s", c.Name, apiServer.Addr)
		apiErrCh <- apiServer.ListenAndServe()
	}()

	// --- WebSocket face (port 8084): /ws + internal delivery/presence + probes ---
	wsMux := newWSMux(c.Name, wsServer, messageBackend, presenceStore)
	wsServerHTTP := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", c.Host, c.WSPort),
		Handler:           observability.TraceMiddleware(wsMux),
		ReadHeaderTimeout: 5 * time.Second,
	}

	wsErrCh := make(chan error, 1)
	go func() {
		log.Printf("%s websocket/http listening on %s", c.Name, wsServerHTTP.Addr)
		wsErrCh <- wsServerHTTP.ListenAndServe()
	}()

	// 下行推送 gRPC server（03 §6.2）：service/push 经 k8s headless DNS 广播
	// BatchPushEvents（一批事件一次 RPC），本实例只投递给自己持有的连接。空 ListenOn = 不启用。
	grpcServer, grpcErrCh := startGatewayGRPC(c.GatewayGRPC.ListenOn, wsServer)

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-signalCh:
		log.Printf("received %s, shutting down", sig)
	case err := <-wsErrCh:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("gateway websocket server failed: %v", err)
		}
	case err := <-apiErrCh:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("gateway http api server failed: %v", err)
		}
	case err := <-grpcErrCh:
		if err != nil {
			log.Fatalf("gateway push grpc server failed: %v", err)
		}
	}

	if grpcServer != nil {
		grpcServer.GracefulStop()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := wsServerHTTP.Shutdown(ctx); err != nil {
		log.Printf("shutdown gateway websocket server: %v", err)
	}
	if err := apiServer.Shutdown(ctx); err != nil {
		log.Printf("shutdown gateway http server: %v", err)
	}
}

// newWSMux builds the 8084 HTTP surface: the WebSocket upgrade endpoint, the
// internal delivery/presence routes consumed by msgtransfer/push, and probes.
func newWSMux(serviceName string, wsServer *gatewayws.Server, backend gatewayws.MessageBackend, presenceStore presence.PresenceStore) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/ws", wsServer)
	mux.HandleFunc("/internal/delivery/conversation", wsServer.HandleInternalConversationDelivery)
	mux.HandleFunc("/internal/presence/user", wsServer.HandleInternalUserPresence)
	mux.HandleFunc("/healthz", health.LivenessHandler(serviceName))
	mux.HandleFunc("/readyz", health.ReadinessHandler(serviceName, func(*http.Request) []health.Check {
		return []health.Check{
			health.ComponentCheck("websocket_server", wsServer.Ready() == nil, readinessMessage(wsServer.Ready())),
			health.ComponentCheck("message_backend", backend != nil, "configured"),
			health.ComponentCheck("presence_store", presenceStore != nil, "configured"),
		}
	}))
	mux.HandleFunc("/metrics", observability.MetricsHandler())
	return mux
}

// resolveRoutesFile picks the live route table path. GATEWAY_ROUTES_FILE wins over
// the config value; relative paths resolve against the -f config file so local
// go run works from any working directory; the final default is the ConfigMap
// mount point /config/routes.yaml.
func resolveRoutesFile(configFile, configured string) string {
	path := strings.TrimSpace(os.Getenv("GATEWAY_ROUTES_FILE"))
	if path == "" {
		path = strings.TrimSpace(configured)
	}
	if path == "" {
		path = "/config/routes.yaml"
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(configFile), path)
	}
	return filepath.Clean(path)
}

func healthHandler(serviceName string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		response.WriteOK(w, map[string]string{"service": serviceName, "status": "ok"})
	}
}

// startGatewayGRPC starts the downstream-push gRPC server when listenOn is set.
// Returns the server (nil when disabled) and a channel that receives a Serve error.
func startGatewayGRPC(listenOn string, deliverer gatewaypush.PushDeliverer) (*grpc.Server, <-chan error) {
	errCh := make(chan error, 1)
	listenOn = strings.TrimSpace(listenOn)
	if listenOn == "" {
		log.Printf("gateway push grpc server disabled (GatewayGRPC.ListenOn empty)")
		return nil, errCh
	}
	listener, err := net.Listen("tcp", listenOn)
	if err != nil {
		log.Fatalf("listen gateway push grpc %s: %v", listenOn, err)
	}
	grpcServer := grpc.NewServer(grpc.ChainUnaryInterceptor(observability.GRPCUnaryServerInterceptor()))
	gatewaypb.RegisterGatewayServiceServer(grpcServer, gatewaypush.New(deliverer))
	go func() {
		log.Printf("gateway push grpc server listening on %s", listenOn)
		errCh <- grpcServer.Serve(listener)
	}()
	return grpcServer, errCh
}

// newSharedRedisClient builds the single Redis client shared by the session store
// (jti) and the presence store.
func newSharedRedisClient(cfg appconfig.RedisConfig) *redis.Client {
	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		addr = appconfig.DefaultRedisConfig().Addr
	}
	return redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}

func gatewayInstanceID() string {
	if value := strings.TrimSpace(os.Getenv("GATEWAY_INSTANCE_ID")); value != "" {
		return value
	}
	if value := strings.TrimSpace(os.Getenv("AGENTS_IM_GATEWAY_INSTANCE_ID")); value != "" {
		return value
	}
	hostname, err := os.Hostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		return "gateway"
	}
	return strings.TrimSpace(hostname)
}

func readinessMessage(err error) string {
	if err != nil {
		return err.Error()
	}
	return "configured"
}
