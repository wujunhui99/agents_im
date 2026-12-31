// msg-gateway 是 agents_im 的 WebSocket / 实时网关（有状态，单实例）。
//
// 职责边界（与 service/api-gateway 拆分后）：
//   - WebSocket（RestConf.Host:RestConf.Port，8084）：/ws 升级、JWT 鉴权、
//     连接注册表、presence 心跳与二进制 ws.v1 帧 / 命令代理 / 下行 fanout；
//   - 内部下行/presence HTTP 路由（/internal/delivery/conversation、
//     /internal/presence/user）与 healthz/readyz/metrics；
//   - 下行推送 gRPC（GatewayGRPC.ListenOn，9101）：gateway.v1.GatewayService，
//     messages 经 msg-gateway-headless 广播 BatchPushEvents。
//
// REST BFF 在 service/api-gateway；两者共享 pkg/gateway/auth 的 JWT + jti
// 会话语义，一次登录换 jti 会同时让旧 token 的 HTTP 请求与 WS 连接失效。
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
	"strings"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/health"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/presence"
	"github.com/wujunhui99/agents_im/service/msg-gateway/internal/config"
	"github.com/wujunhui99/agents_im/service/msg-gateway/internal/push"
	gatewayws "github.com/wujunhui99/agents_im/service/msg-gateway/internal/ws"
	wsbackend "github.com/wujunhui99/agents_im/service/msg-gateway/internal/ws/backend"
	"github.com/wujunhui99/agents_im/service/messages/msgclient"
	gatewaypb "github.com/wujunhui99/agents_im_protocol/gateway/v1"
)

func main() {
	configFile := flag.String("f", "etc/msg-gateway.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

// run loads the msg-gateway config and starts the WebSocket HTTP face (8084)
// and the downstream-push gRPC face (9101), sharing one config, Redis client and
// JWT/jti authenticator.
func run(configFile string) {
	observability.InstallRedactingLogger()
	observability.StartPProfFromEnv("PPROF_ADDR")
	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())

	shutdownTracing, err := observability.InitServiceTracing(context.Background(), c.Tracing, c.Name)
	if err != nil {
		log.Fatalf("init tracing: %v", err)
	}
	defer func() {
		if err := observability.ShutdownTracing(shutdownTracing); err != nil {
			log.Printf("shutdown tracing: %v", err)
		}
	}()

	// One Redis client carries both the active sessions (jti) and presence.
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

	// --- WebSocket face (port 8084): /ws + internal delivery/presence + probes ---
	wsMux := newWSMux(c.Name, wsServer, messageBackend, presenceStore)
	wsServerHTTP := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", c.Host, c.Port),
		Handler:           observability.TraceMiddleware(wsMux),
		ReadHeaderTimeout: 5 * time.Second,
	}

	wsErrCh := make(chan error, 1)
	go func() {
		log.Printf("%s websocket/http listening on %s", c.Name, wsServerHTTP.Addr)
		wsErrCh <- wsServerHTTP.ListenAndServe()
	}()

	// 下行推送 gRPC server（03 §6.2）：messages 经 k8s headless DNS 广播
	// BatchPushEvents（一批事件一次 RPC），本实例只投递给自己持有的连接。空 ListenOn = 不启用。
	grpcServer, grpcErrCh := startGatewayGRPC(c.GatewayGRPC.ListenOn, wsServer)

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-signalCh:
		log.Printf("received %s, shutting down", sig)
	case err := <-wsErrCh:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("msg-gateway websocket server failed: %v", err)
		}
	case err := <-grpcErrCh:
		if err != nil {
			log.Fatalf("msg-gateway push grpc server failed: %v", err)
		}
	}

	if grpcServer != nil {
		grpcServer.GracefulStop()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := wsServerHTTP.Shutdown(ctx); err != nil {
		log.Printf("shutdown msg-gateway websocket server: %v", err)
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

// startGatewayGRPC starts the downstream-push gRPC server when listenOn is set.
// Returns the server (nil when disabled) and a channel that receives a Serve error.
func startGatewayGRPC(listenOn string, deliverer push.PushDeliverer) (*grpc.Server, <-chan error) {
	errCh := make(chan error, 1)
	listenOn = strings.TrimSpace(listenOn)
	if listenOn == "" {
		log.Printf("msg-gateway push grpc server disabled (GatewayGRPC.ListenOn empty)")
		return nil, errCh
	}
	listener, err := net.Listen("tcp", listenOn)
	if err != nil {
		log.Fatalf("listen msg-gateway push grpc %s: %v", listenOn, err)
	}
	grpcServer := grpc.NewServer(grpc.ChainUnaryInterceptor(observability.GRPCUnaryServerInterceptor()))
	gatewaypb.RegisterGatewayServiceServer(grpcServer, push.New(deliverer))
	go func() {
		log.Printf("msg-gateway push grpc server listening on %s", listenOn)
		errCh <- grpcServer.Serve(listener)
	}()
	return grpcServer, errCh
}

// newSharedRedisClient builds the Redis client shared by the session store (jti)
// and the presence store.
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
		return "msg-gateway"
	}
	return strings.TrimSpace(hostname)
}

func readinessMessage(err error) string {
	if err != nil {
		return err.Error()
	}
	return "configured"
}
