package ws

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/gateway"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/presence"
	"github.com/wujunhui99/agents_im/pkg/response"
	gwconfig "github.com/wujunhui99/agents_im/service/msg-gateway/internal/config"
	wspb "github.com/wujunhui99/agents_im_protocol/ws/v1"
)

const CommandHeartbeat = gateway.CommandHeartbeat

const (
	CloseCodeSessionReplaced = 4001
	CloseCodeSessionInvalid  = 4002
	defaultReadLimit         = 64 * 1024
	defaultWriteWait         = 10 * time.Second
)

type Server struct {
	authenticator *gatewayauth.Authenticator
	backend       MessageBackend
	connections   *ConnectionManager
	dispatcher    delivery.Dispatcher
	presence      presence.PresenceStore
	presenceTTL   time.Duration
	instanceID    string
	wsConfig      gwconfig.GatewayWSConfig
	configErr     error
	origins       map[string]struct{}
	upgrader      websocket.Upgrader
	now           func() time.Time
}

type ServerOption func(*Server)

type Connection struct {
	ID          string
	UserID      string
	InstanceID  string
	RemoteAddr  string
	UserAgent   string
	DeviceID    string
	Platform    string
	JTI         string
	Device      string
	ConnectedAt time.Time
	TraceID     string
	RequestID   string

	ws        *websocket.Conn
	writeMu   sync.Mutex
	lastSeen  time.Time
	lastSeenM sync.RWMutex
	limiter   *commandRateLimiter

	// binary is set once the connection is known to speak the protobuf wire
	// format: the client offered SubprotocolBinary at the handshake, or its
	// first frame was a binary frame. It only ever flips false → true.
	binary atomic.Bool
	// outbox buffers binary outbound events for the coalescing writer.
	outbox *outboundQueue
	// outboundScratch is the writer's reusable take() destination. It is owned
	// by the single outbound goroutine and bounded by the queue's event cap.
	outboundScratch []outboundItem
}

type commandFrame struct {
	RequestID      string          `json:"request_id,omitempty"`
	RequestIDCamel string          `json:"requestId,omitempty"`
	TraceID        string          `json:"trace_id,omitempty"`
	TraceIDCamel   string          `json:"traceId,omitempty"`
	Type           string          `json:"type,omitempty"`
	Command        string          `json:"command,omitempty"`
	Payload        json.RawMessage `json:"payload,omitempty"`
}

type responseFrame struct {
	RequestID      string         `json:"request_id,omitempty"`
	RequestIDCamel string         `json:"requestId,omitempty"`
	TraceID        string         `json:"trace_id,omitempty"`
	TraceIDCamel   string         `json:"traceId,omitempty"`
	Type           string         `json:"type,omitempty"`
	Command        string         `json:"command,omitempty"`
	Status         string         `json:"status"`
	Error          *responseError `json:"error,omitempty"`
	Data           interface{}    `json:"data,omitempty"`
	Payload        interface{}    `json:"payload,omitempty"`
}

type responseError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type heartbeatData struct {
	ConnectionID string `json:"connection_id"`
	UserID       string `json:"user_id"`
	InstanceID   string `json:"instance_id,omitempty"`
	ServerTime   int64  `json:"server_time"`
}

func NewServer(auth config.JWTAuthConfig, backend MessageBackend, opts ...ServerOption) *Server {
	server := &Server{
		authenticator: gatewayauth.New(auth, nil),
		backend:       backend,
		connections:   NewConnectionManager(),
		presence:      presence.NewMemoryStore(),
		presenceTTL:   presence.HeartbeatTTL(config.DefaultPresenceConfig()),
		instanceID:    defaultGatewayInstanceID(),
		// 标量默认值由 go-zero tag 在 conf.MustLoad 时填充并经 WithGatewayWSConfig 传入；
		// 未走该 option 的路径（测试/默认构造）回落到 DefaultGatewayWSConfig 兜底。
		wsConfig: gwconfig.DefaultGatewayWSConfig(),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
		},
		now: time.Now,
	}
	for _, opt := range opts {
		opt(server)
	}
	server.configureWebSocket()
	return server
}

func WithSessionStore(store middleware.SessionStore) ServerOption {
	return func(s *Server) {
		s.authenticator = s.authenticator.WithSessionStore(store)
	}
}

// WithAuthenticator injects the gateway-wide shared authenticator (same JWT config
// and Redis session store the HTTP middleware uses).
func WithAuthenticator(authenticator *gatewayauth.Authenticator) ServerOption {
	return func(s *Server) {
		if authenticator != nil {
			s.authenticator = authenticator
		}
	}
}

func WithPresenceStore(store presence.PresenceStore) ServerOption {
	return func(s *Server) {
		s.presence = store
	}
}

func WithPresenceTTL(ttl time.Duration) ServerOption {
	return func(s *Server) {
		if ttl > 0 {
			s.presenceTTL = ttl
		}
	}
}

func WithInstanceID(instanceID string) ServerOption {
	return func(s *Server) {
		if strings.TrimSpace(instanceID) != "" {
			s.instanceID = strings.TrimSpace(instanceID)
		}
	}
}

func WithGatewayWSConfig(wsConfig gwconfig.GatewayWSConfig) ServerOption {
	return func(s *Server) {
		s.wsConfig = wsConfig
		s.configErr = nil
	}
}

func (s *Server) configureWebSocket() {
	resolved, err := gwconfig.NormalizeGatewayWSConfig(s.wsConfig)
	if err != nil {
		s.configErr = err
		s.origins = nil
	} else {
		s.wsConfig = resolved
		s.configErr = nil
		s.origins = originSet(resolved.AllowedOrigins)
	}
	s.upgrader.CheckOrigin = s.checkOrigin
	// 只协商二进制子协议；未提供该子协议的客户端继续使用 JSON 文本帧。
	s.upgrader.Subprotocols = []string{SubprotocolBinary}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.HandleWebSocket(w, r)
}

func (s *Server) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	tracedRequest, traceContext := observability.EnsureHTTPTrace(r)
	r = tracedRequest
	ctx, span := observability.StartSpan(r.Context(), "websocket.handshake")
	defer span.End()
	r = r.WithContext(ctx)
	traceContext = observability.TraceContextFromContext(ctx)
	observability.InjectTraceHeaders(w, traceContext)

	if s.configErr != nil {
		log.Printf("websocket_handshake_failed trace_id=%s request_id=%s status=config_error error=%v", traceContext.TraceID, traceContext.RequestID, s.configErr)
		response.WriteJSON(w, http.StatusServiceUnavailable, string(apperror.CodeServiceUnavailable), "websocket service is unavailable", nil)
		return
	}
	claims, err := s.authenticate(r)
	if err != nil {
		log.Printf("websocket_handshake_failed trace_id=%s request_id=%s status=unauthorized remote_addr=%s", traceContext.TraceID, traceContext.RequestID, r.RemoteAddr)
		response.WriteJSON(w, http.StatusUnauthorized, string(apperror.CodeUnauthenticated), "invalid or missing bearer token", nil)
		return
	}
	if s.backend == nil {
		log.Printf("websocket_handshake_failed trace_id=%s request_id=%s user_id=%s status=not_ready", traceContext.TraceID, traceContext.RequestID, claims.UserID)
		response.WriteJSON(w, http.StatusServiceUnavailable, string(apperror.CodeServiceUnavailable), "websocket service is unavailable", nil)
		return
	}

	socket, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	now := s.now().UTC()
	conn := &Connection{
		ID:          newConnectionID(),
		UserID:      claims.UserID,
		InstanceID:  s.instanceID,
		RemoteAddr:  r.RemoteAddr,
		UserAgent:   r.UserAgent(),
		DeviceID:    strings.TrimSpace(r.Header.Get("X-Device-ID")),
		Platform:    clientPlatform(r),
		JTI:         claims.JTI,
		Device:      claims.Device,
		ConnectedAt: now,
		TraceID:     traceContext.TraceID,
		RequestID:   traceContext.RequestID,
		ws:          socket,
		lastSeen:    now,
		limiter:     newCommandRateLimiter(s.wsConfig, s.now),
		outbox:      newOutboundQueue(),
	}
	// 子协议协商成功即固定二进制；否则等首帧判定（首帧为 binary 时切换）。
	conn.binary.Store(socket.Subprotocol() == SubprotocolBinary)
	_ = s.registerPresence(r.Context(), conn)
	replaced := s.connections.Register(conn)
	for _, previous := range replaced {
		_ = previous.closeWithCode(CloseCodeSessionReplaced, "session replaced")
	}
	observability.RecordWebSocketConnectionEvent("opened")
	observability.SetWebSocketConnections(s.connections.Count())
	log.Printf("websocket_connected trace_id=%s request_id=%s connection_id=%s user_id=%s instance_id=%s", conn.TraceID, conn.RequestID, conn.ID, conn.UserID, conn.InstanceID)
	defer func() {
		conn.stopOutbound()
		s.connections.Unregister(conn.ID)
		observability.RecordWebSocketConnectionEvent("closed")
		observability.SetWebSocketConnections(s.connections.Count())
		_ = s.unregisterPresence(conn)
		_ = socket.Close()
		log.Printf("websocket_disconnected trace_id=%s request_id=%s connection_id=%s user_id=%s instance_id=%s", conn.TraceID, conn.RequestID, conn.ID, conn.UserID, conn.InstanceID)
	}()

	connCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go s.pingLoop(connCtx, conn)
	conn.startOutbound(connCtx, s.coalesceWindow(), s.coalesceMaxEvents())
	s.readLoop(connCtx, conn)
}

func (s *Server) Connections() *ConnectionManager {
	return s.connections
}

func (s *Server) DeliveryDispatcher() delivery.Dispatcher {
	if s.dispatcher != nil {
		return s.dispatcher
	}
	return NewPresenceAwareDeliveryDispatcher(s.connections, s.presence, s.instanceID)
}

func (s *Server) PushToUser(ctx context.Context, userID string, event delivery.Event) (delivery.Result, error) {
	return s.DeliveryDispatcher().DeliverToUser(ctx, userID, event)
}

func (s *Server) PushToConversation(ctx context.Context, conversationID string, recipientUserIDs []string, event delivery.Event) (delivery.Result, error) {
	return s.DeliveryDispatcher().DeliverToConversation(ctx, conversationID, recipientUserIDs, event)
}

// PushEvents delivers one gateway push batch as a unit (issue #704 P1). It
// implements the batch entry of the gRPC push server, so a whole BatchPushEvents
// call shares per-user presence lookups and per-connection write locks.
func (s *Server) PushEvents(ctx context.Context, requests []delivery.ConversationEvent) ([]delivery.Result, error) {
	dispatcher := s.DeliveryDispatcher()
	if batch, ok := dispatcher.(delivery.BatchDispatcher); ok {
		return batch.DeliverEvents(ctx, requests)
	}
	// Fallback for an injected non-batch dispatcher (tests/custom wiring): keep
	// correctness, lose the grouping win.
	results := make([]delivery.Result, len(requests))
	for i, request := range requests {
		result, err := dispatcher.DeliverToConversation(ctx, request.ConversationID, request.RecipientUserIDs, request.Event)
		results[i] = result
		if err != nil {
			return nil, err
		}
	}
	return results, nil
}

func (s *Server) HandleInternalConversationDelivery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		ConversationID   string         `json:"conversation_id"`
		RecipientUserIDs []string       `json:"recipient_user_ids"`
		Event            delivery.Event `json:"event"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, defaultReadLimit))
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	result, err := s.PushToConversation(r.Context(), request.ConversationID, request.RecipientUserIDs, request.Event)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (s *Server) HandleInternalUserPresence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	userID := strings.TrimSpace(r.URL.Query().Get("user_id"))
	if userID == "" {
		http.Error(w, "user_id is required", http.StatusBadRequest)
		return
	}
	online, err := s.IsUserOnline(r.Context(), userID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		UserID string `json:"user_id"`
		Online bool   `json:"online"`
	}{
		UserID: userID,
		Online: online,
	})
}

func (s *Server) IsUserOnline(ctx context.Context, userID string) (bool, error) {
	if s.presence == nil {
		return false, errors.New("presence store is not configured")
	}
	return s.presence.IsUserOnline(ctx, userID)
}

func (s *Server) registerPresence(ctx context.Context, conn *Connection) error {
	if s.presence == nil || conn == nil {
		return nil
	}
	return s.presence.RegisterConnection(ctx, conn.presenceMetadata(conn.LastSeen()), s.presenceTTL)
}

func (s *Server) refreshPresence(ctx context.Context, conn *Connection) error {
	if s.presence == nil || conn == nil {
		return nil
	}
	if err := s.presence.Heartbeat(ctx, conn.UserID, conn.ID, s.presenceTTL); err != nil {
		if errors.Is(err, presence.ErrConnectionNotFound) {
			return s.registerPresence(ctx, conn)
		}
		return err
	}
	return nil
}

func (s *Server) unregisterPresence(conn *Connection) error {
	if s.presence == nil || conn == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.presence.UnregisterConnection(ctx, conn.UserID, conn.ID)
}

// authenticate delegates to the gateway-wide shared authenticator: the same JWT
// signature check and active-jti session check the HTTP middleware runs.
func (s *Server) authenticate(r *http.Request) (token.Claims, error) {
	return s.authenticator.AuthenticateRequest(r, s.wsConfig.AllowQueryToken)
}

func (s *Server) readLoop(ctx context.Context, conn *Connection) {
	// binary ClientFrame 的协议上限是 1 MiB；命令本身很小，放宽读取上限只是
	// 为了让二进制帧与协议约定一致（JSON 命令仍受命令体大小限制保护）。
	conn.ws.SetReadLimit(maxBinaryFrameBytes)
	_ = conn.ws.SetReadDeadline(s.now().Add(s.heartbeatTimeout()))
	conn.ws.SetPongHandler(func(string) error {
		conn.touch(s.now())
		_ = s.refreshPresence(ctx, conn)
		return conn.ws.SetReadDeadline(s.now().Add(s.heartbeatTimeout()))
	})

	for {
		messageType, raw, err := conn.ws.ReadMessage()
		if err != nil {
			return
		}
		conn.touch(s.now())
		if messageType != websocket.TextMessage && messageType != websocket.BinaryMessage {
			continue
		}
		if err := s.authenticator.ValidateSession(ctx, conn.UserID, conn.Device, conn.JTI); err != nil {
			_ = conn.closeWithCode(CloseCodeSessionInvalid, "session invalid")
			return
		}

		if messageType == websocket.BinaryMessage {
			// 首帧判定：未协商子协议的老连接收到 binary 后即切换下行编码。
			conn.binary.Store(true)
			resp := s.handleBinaryFrame(ctx, conn, raw)
			if err := conn.writeResponse(resp); err != nil {
				return
			}
			continue
		}

		observability.RecordWSFrame("inbound", "json")
		resp := s.handleCommand(ctx, conn, raw)
		if err := conn.writeResponse(resp); err != nil {
			return
		}
	}
}

func (s *Server) pingLoop(ctx context.Context, conn *Connection) {
	interval := s.pingInterval()
	if interval <= 0 || conn == nil || conn.ws == nil {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			deadline := time.Now().Add(defaultWriteWait)
			conn.writeMu.Lock()
			err := conn.ws.WriteControl(websocket.PingMessage, nil, deadline)
			conn.writeMu.Unlock()
			if err != nil {
				_ = conn.ws.Close()
				return
			}
		}
	}
}

func (s *Server) handleCommand(ctx context.Context, conn *Connection, raw []byte) responseFrame {
	frame, err := decodeCommandFrame(raw)
	if err != nil {
		traceContext := conn.traceContext()
		resp := errorResponse("", "", apperror.InvalidArgument("command envelope is invalid"))
		resp.TraceID = traceContext.TraceID
		logWebSocketCommand(conn, traceContext, resp)
		return resp
	}
	return s.runCommand(ctx, conn, frame.requestID(), frame.commandType(), frame.traceID(), func(ctx context.Context) (interface{}, error) {
		return s.dispatch(ctx, conn, frame.commandType(), frame.Payload)
	})
}

// runCommand is the shared command pipeline for both wire encodings: trace
// propagation, rate limiting, request_id/type validation, dispatch and the OK
// envelope. JSON and protobuf commands therefore observe identical behaviour.
func (s *Server) runCommand(
	ctx context.Context,
	conn *Connection,
	requestID string,
	commandType string,
	traceID string,
	execute commandExecutor,
) responseFrame {
	traceContext := conn.traceContext()
	if frameTraceID := strings.TrimSpace(traceID); frameTraceID != "" {
		traceContext = observability.NewTraceContext(frameTraceID, traceContext.RequestID)
	}
	ctx = observability.ContextWithTrace(ctx, traceContext)
	ctx, span := observability.StartSpan(ctx, "websocket.command."+commandType)
	defer span.End()
	if conn != nil && conn.limiter != nil && !conn.limiter.Allow() {
		resp := errorResponse(requestID, commandType, apperror.RateLimited("command rate limit exceeded"))
		resp.TraceID = traceContext.TraceID
		logWebSocketCommand(conn, traceContext, resp)
		return resp
	}
	if strings.TrimSpace(requestID) == "" {
		resp := errorResponse("", commandType, apperror.InvalidArgument("request_id is required"))
		resp.TraceID = traceContext.TraceID
		logWebSocketCommand(conn, traceContext, resp)
		return resp
	}
	if strings.TrimSpace(commandType) == "" {
		resp := errorResponse(requestID, "", apperror.InvalidArgument("type is required"))
		resp.TraceID = traceContext.TraceID
		logWebSocketCommand(conn, traceContext, resp)
		return resp
	}

	data, err := execute(ctx)
	if err != nil {
		resp := errorResponse(requestID, commandType, err)
		resp.TraceID = traceContext.TraceID
		logWebSocketCommand(conn, traceContext, resp)
		return resp
	}
	resp := responseFrame{
		RequestID:      requestID,
		RequestIDCamel: requestID,
		TraceID:        traceContext.TraceID,
		TraceIDCamel:   traceContext.TraceID,
		Type:           commandType,
		Command:        commandType,
		Status:         gateway.AckStatusOK,
		Data:           data,
		Payload:        data,
	}
	logWebSocketCommand(conn, traceContext, resp)
	return resp
}

func (s *Server) dispatch(ctx context.Context, conn *Connection, commandType string, payload json.RawMessage) (interface{}, error) {
	switch commandType {
	case CommandHeartbeat:
		return s.executeHeartbeat(ctx, conn)
	case gateway.CommandSendMessage:
		var req gateway.SendMessageCommandRequest
		if err := unmarshalPayload(payload, &req); err != nil {
			return nil, err
		}
		return s.executeSendMessage(ctx, conn, req)
	case gateway.CommandPullMessages:
		var req gateway.PullMessagesCommandRequest
		if err := unmarshalPayload(payload, &req); err != nil {
			return nil, err
		}
		return s.executePullMessages(ctx, conn, req)
	case gateway.CommandGetConversationSeqs:
		var req gateway.GetConversationSeqsCommandRequest
		if err := unmarshalPayload(payload, &req); err != nil {
			return nil, err
		}
		return s.executeGetConversationSeqs(ctx, conn, req)
	case gateway.CommandMarkConversationRead:
		var req gateway.MarkConversationReadCommandRequest
		if err := unmarshalPayload(payload, &req); err != nil {
			return nil, err
		}
		return s.executeMarkConversationRead(ctx, conn, req)
	default:
		return nil, apperror.InvalidArgument("unsupported command type")
	}
}

func (s *Server) executeHeartbeat(ctx context.Context, conn *Connection) (interface{}, error) {
	_ = s.refreshPresence(ctx, conn)
	return heartbeatData{
		ConnectionID: conn.ID,
		UserID:       conn.UserID,
		InstanceID:   conn.InstanceID,
		ServerTime:   s.now().UTC().UnixMilli(),
	}, nil
}

func (s *Server) executeSendMessage(ctx context.Context, conn *Connection, req gateway.SendMessageCommandRequest) (interface{}, error) {
	// send 后不做本地 fanout：message_received 由 messages 进程内投递管道经
	// BatchPushEvents 推到所有 gateway（target-architecture-v2 §5.2，issue #704 P1 批量）。
	result, err := s.backend.SendMessage(ctx, gateway.MapSendMessageRequest(conn.UserID, req))
	if err != nil {
		return nil, err
	}
	return gateway.MapSendMessageResponse(result), nil
}

func (s *Server) executePullMessages(ctx context.Context, conn *Connection, req gateway.PullMessagesCommandRequest) (interface{}, error) {
	result, err := s.backend.PullMessages(ctx, gateway.MapPullMessagesRequest(conn.UserID, req))
	if err != nil {
		return nil, err
	}
	return gateway.MapPullMessagesResponse(result), nil
}

func (s *Server) executeGetConversationSeqs(ctx context.Context, conn *Connection, req gateway.GetConversationSeqsCommandRequest) (interface{}, error) {
	result, err := s.backend.GetConversationSeqs(ctx, gateway.MapGetConversationSeqsRequest(conn.UserID, req))
	if err != nil {
		return nil, err
	}
	return gateway.MapGetConversationSeqsResponse(result), nil
}

func (s *Server) executeMarkConversationRead(ctx context.Context, conn *Connection, req gateway.MarkConversationReadCommandRequest) (interface{}, error) {
	result, err := s.backend.MarkConversationAsRead(ctx, gateway.MapMarkConversationReadRequest(conn.UserID, req))
	if err != nil {
		return nil, err
	}
	return gateway.MapMarkConversationReadResponse(result), nil
}

func (c *Connection) Info() ConnectionInfo {
	return ConnectionInfo{
		ConnectionID: c.ID,
		UserID:       c.UserID,
		InstanceID:   c.InstanceID,
		ConnectedAt:  c.ConnectedAt,
		LastSeenAt:   c.LastSeen(),
	}
}

func (c *Connection) presenceMetadata(lastHeartbeat time.Time) presence.ConnectionMetadata {
	return presence.ConnectionMetadata{
		UserID:          c.UserID,
		ConnectionID:    c.ID,
		InstanceID:      c.InstanceID,
		GatewayID:       c.InstanceID,
		DeviceID:        c.DeviceID,
		Platform:        c.Platform,
		RemoteAddr:      c.RemoteAddr,
		UserAgent:       c.UserAgent,
		ConnectedAt:     c.ConnectedAt,
		LastHeartbeatAt: lastHeartbeat.UTC(),
	}
}

func (c *Connection) LastSeen() time.Time {
	c.lastSeenM.RLock()
	defer c.lastSeenM.RUnlock()

	return c.lastSeen
}

func (c *Connection) touch(now time.Time) {
	c.lastSeenM.Lock()
	c.lastSeen = now.UTC()
	c.lastSeenM.Unlock()
}

func (c *Connection) writeJSON(value interface{}) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	_ = c.ws.SetWriteDeadline(time.Now().Add(defaultWriteWait))
	if err := c.ws.WriteJSON(value); err != nil {
		return err
	}
	observability.RecordWSFrame("outbound", "json")
	observability.ObserveWSEventsPerFrame(1)
	return nil
}

// writeEvents delivers one push batch to the connection.
//
// Binary connections (issue #704 P2) enqueue the events into the coalescing
// outbound queue: the writer goroutine merges them with whatever else is queued
// into one binary ServerFrame. Enqueueing is non-blocking, so the per-event
// errors are reported optimistically; a broken socket is detected by the writer
// goroutine and by the read loop, which unregisters the connection.
//
// JSON connections keep the legacy behaviour: one text frame per event under a
// single write lock/deadline (issue #704 P1). A failed write is reported for that
// event and every later event in the batch, exactly as before.
func (c *Connection) writeEvents(events []delivery.Event) []error {
	errs := make([]error, len(events))
	if len(events) == 0 {
		return errs
	}

	if c.usesBinary() {
		batch := make([]*wspb.ServerEvent, 0, len(events))
		for _, event := range events {
			batch = append(batch, serverEventFromDelivery(event))
		}
		if err := c.enqueueServerEvents(batch, false); err != nil {
			for i := range errs {
				errs[i] = err
			}
		}
		return errs
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	_ = c.ws.SetWriteDeadline(time.Now().Add(defaultWriteWait))
	var firstErr error
	for i, event := range events {
		if firstErr != nil {
			errs[i] = firstErr
			continue
		}
		if err := c.ws.WriteJSON(event); err != nil {
			firstErr = err
			errs[i] = err
			continue
		}
		observability.RecordWSFrame("outbound", "json")
		observability.ObserveWSEventsPerFrame(1)
	}
	return errs
}

func (c *Connection) closeWithCode(code int, reason string) error {
	if c == nil || c.ws == nil {
		return nil
	}
	c.writeMu.Lock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(defaultWriteWait))
	err := c.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(defaultWriteWait))
	c.writeMu.Unlock()
	_ = c.ws.Close()
	return err
}

func decodeCommandFrame(raw []byte) (commandFrame, error) {
	var frame commandFrame
	if err := json.Unmarshal(raw, &frame); err != nil {
		return commandFrame{}, err
	}
	return frame, nil
}

func (f commandFrame) requestID() string {
	if strings.TrimSpace(f.RequestID) != "" {
		return strings.TrimSpace(f.RequestID)
	}
	return strings.TrimSpace(f.RequestIDCamel)
}

func (f commandFrame) commandType() string {
	if strings.TrimSpace(f.Type) != "" {
		return strings.TrimSpace(f.Type)
	}
	return strings.TrimSpace(f.Command)
}

func (f commandFrame) traceID() string {
	if strings.TrimSpace(f.TraceID) != "" {
		return strings.TrimSpace(f.TraceID)
	}
	return strings.TrimSpace(f.TraceIDCamel)
}

func errorResponse(requestID string, commandType string, err error) responseFrame {
	appErr := apperror.From(err)
	return responseFrame{
		RequestID:      requestID,
		RequestIDCamel: requestID,
		Type:           commandType,
		Command:        commandType,
		Status:         gateway.AckStatusError,
		Error: &responseError{
			Code:    frontendErrorCode(appErr),
			Message: appErr.Message,
		},
	}
}

func frontendErrorCode(appErr *apperror.Error) string {
	if appErr == nil {
		return "INTERNAL"
	}
	switch appErr.Code {
	case apperror.CodeUnauthenticated:
		return "UNAUTHORIZED"
	case apperror.CodeInvalidArgument:
		return "VALIDATION_ERROR"
	case apperror.CodeNotFound:
		return "NOT_FOUND"
	case apperror.CodeAlreadyExists:
		return "CONFLICT"
	case apperror.CodeRateLimited:
		return "RATE_LIMITED"
	default:
		return "INTERNAL"
	}
}

func (s *Server) checkOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	normalized, ok := normalizeRequestOrigin(origin)
	if !ok {
		return false
	}
	if len(s.origins) > 0 {
		_, allowed := s.origins[normalized]
		return allowed
	}
	return normalized == sameRequestOrigin(r)
}

func originSet(origins []string) map[string]struct{} {
	if len(origins) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(origins))
	for _, origin := range origins {
		origin = strings.TrimSpace(origin)
		if origin != "" {
			set[origin] = struct{}{}
		}
	}
	return set
}

func normalizeRequestOrigin(origin string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", false
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", false
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host), true
}

func sameRequestOrigin(r *http.Request) string {
	if r == nil {
		return ""
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); forwarded != "" {
		if idx := strings.Index(forwarded, ","); idx >= 0 {
			forwarded = forwarded[:idx]
		}
		forwarded = strings.ToLower(strings.TrimSpace(forwarded))
		if forwarded == "http" || forwarded == "https" {
			scheme = forwarded
		}
	}
	host := strings.ToLower(strings.TrimSpace(r.Host))
	if host == "" {
		host = strings.ToLower(strings.TrimSpace(r.Header.Get("Host")))
	}
	if host == "" {
		return ""
	}
	return scheme + "://" + host
}

// coalesceWindow returns the binary outbound flush window. A zero value (tests
// or a hand-built config) falls back to the 10ms production default.
func (s *Server) coalesceWindow() time.Duration {
	windowMS := s.wsConfig.CoalesceWindowMS
	if windowMS <= 0 {
		windowMS = gwconfig.DefaultGatewayWSConfig().CoalesceWindowMS
	}
	if windowMS > 1000 {
		windowMS = 1000
	}
	return time.Duration(windowMS) * time.Millisecond
}

// coalesceMaxEvents bounds one binary frame; larger bursts are split.
func (s *Server) coalesceMaxEvents() int {
	maxEvents := s.wsConfig.CoalesceMaxEvents
	if maxEvents <= 0 {
		maxEvents = gwconfig.DefaultGatewayWSConfig().CoalesceMaxEvents
	}
	if maxEvents > 1024 {
		maxEvents = 1024
	}
	return maxEvents
}

func (s *Server) pingInterval() time.Duration {
	if s.wsConfig.PingIntervalSeconds <= 0 {
		return time.Duration(gwconfig.DefaultGatewayWSConfig().PingIntervalSeconds) * time.Second
	}
	return time.Duration(s.wsConfig.PingIntervalSeconds) * time.Second
}

func (s *Server) heartbeatTimeout() time.Duration {
	if s.wsConfig.HeartbeatTimeoutSeconds <= 0 {
		return time.Duration(gwconfig.DefaultGatewayWSConfig().HeartbeatTimeoutSeconds) * time.Second
	}
	return time.Duration(s.wsConfig.HeartbeatTimeoutSeconds) * time.Second
}

type commandRateLimiter struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
	now    func() time.Time
}

func newCommandRateLimiter(wsConfig gwconfig.GatewayWSConfig, now func() time.Time) *commandRateLimiter {
	if wsConfig.CommandRateLimitPerSecond <= 0 {
		return nil
	}
	burst := wsConfig.CommandRateLimitBurst
	if burst <= 0 {
		burst = wsConfig.CommandRateLimitPerSecond
	}
	if now == nil {
		now = time.Now
	}
	return &commandRateLimiter{
		rate:   float64(wsConfig.CommandRateLimitPerSecond),
		burst:  float64(burst),
		tokens: float64(burst),
		last:   now().UTC(),
		now:    now,
	}
}

func (l *commandRateLimiter) Allow() bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now().UTC()
	if l.last.IsZero() {
		l.last = now
	}
	elapsed := now.Sub(l.last).Seconds()
	if elapsed > 0 {
		l.tokens += elapsed * l.rate
		if l.tokens > l.burst {
			l.tokens = l.burst
		}
		l.last = now
	}
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

func unmarshalPayload(payload json.RawMessage, dst interface{}) error {
	if len(payload) == 0 || string(payload) == "null" {
		payload = []byte("{}")
	}
	if err := json.Unmarshal(payload, dst); err != nil {
		return apperror.InvalidArgument("command payload is invalid")
	}
	return nil
}

func (c *Connection) traceContext() observability.TraceContext {
	if c == nil {
		return observability.NewTraceContext("", "")
	}
	return observability.NewTraceContext(c.TraceID, c.RequestID)
}

func logWebSocketCommand(conn *Connection, traceContext observability.TraceContext, resp responseFrame) {
	connectionID := ""
	userID := ""
	if conn != nil {
		connectionID = conn.ID
		userID = conn.UserID
	}
	code := ""
	if resp.Error != nil {
		code = resp.Error.Code
	}
	log.Printf(
		"websocket_command trace_id=%s request_id=%s connection_id=%s user_id=%s command=%s status=%s error_code=%s",
		traceContext.TraceID,
		resp.RequestID,
		connectionID,
		userID,
		resp.Type,
		resp.Status,
		code,
	)
}

func clientPlatform(r *http.Request) string {
	return strings.TrimSpace(firstNonEmptyString(
		r.Header.Get("X-Client-Platform"),
		r.Header.Get("X-Platform"),
		r.URL.Query().Get("platform"),
	))
}

func newConnectionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return "conn_" + hex.EncodeToString(b[:])
	}
	return "conn_" + strings.ReplaceAll(time.Now().UTC().Format("20060102150405.000000000"), ".", "")
}

func defaultGatewayInstanceID() string {
	if value := firstNonEmptyString(os.Getenv("GATEWAY_INSTANCE_ID"), os.Getenv("AGENTS_IM_GATEWAY_INSTANCE_ID")); value != "" {
		return value
	}
	if hostname, err := os.Hostname(); err == nil && strings.TrimSpace(hostname) != "" {
		return strings.TrimSpace(hostname)
	}
	return "gateway-local"
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

var errNilBackend = errors.New("message backend is not configured")

func (s *Server) Ready() error {
	if s.configErr != nil {
		return s.configErr
	}
	if s.backend == nil {
		return errNilBackend
	}
	return nil
}
