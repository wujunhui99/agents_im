// Package gatewayclient is the downstream-push client for the gateway's
// gateway.v1.GatewayService push surface (BatchPushOneMsg / BatchPushEvents).
//
// It is the delivery edge of the messages domain's in-process pipeline
// (target-architecture-v2 §5.2): one message is fanned out to EVERY gateway
// instance, and each instance delivers only to the WebSocket connections it
// holds locally.
//
// Service discovery is k8s-native (NO etcd): the configured Target is a single
// host:port pointing at the gateway's HEADLESS Service, whose DNS A records list
// every gateway pod IP. The client resolves those IPs, keeps one gRPC conn per
// pod, and fans the push RPC out to all of them concurrently. go-zero's
// default dns:/// client cannot do this: its load balancer sends each RPC to
// ONE backend, so it can never reach every gateway. With N=1 (current/dev) it
// degrades to a single conn.
//
// Since issue #704 P1 the pipeline hands one batch to BroadcastBatch, which
// issues ONE RPC per gateway instance (BatchPushEvents) instead of one RPC per
// message: RPC count drops from O(messages) to O(batches).
//
// NOTE: this package lives under service/gateway; the gateway
// consolidation moves it to service/gateway/gatewayclient with the same surface
// (the imported path is the only thing callers change).
package gatewayclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	"github.com/wujunhui99/agents_im/pkg/observability"
	gatewaypb "github.com/wujunhui99/agents_im_protocol/gateway/v1"
)

const (
	defaultDialTimeout = 5 * time.Second
	defaultPushTimeout = 5 * time.Second
	defaultRefresh     = 30 * time.Second
)

// dialFunc builds a client for one resolved gateway address (injectable for tests).
type dialFunc func(ctx context.Context, addr string) (conn, error)

// conn is the subset of *grpc.ClientConn the client needs.
type conn interface {
	gatewaypb.GatewayServiceClient
	Close() error
}

// Config configures the broadcast client. Target is required and is either a
// single host:port (headless Service DNS) or a comma-separated host:port list.
type Config struct {
	Target      string
	DialTimeout time.Duration
	PushTimeout time.Duration
	Refresh     time.Duration
}

// Client maintains a conn per gateway instance and fans pushes out.
type Client struct {
	port        string
	host        string   // headless DNS name (single-target mode)
	static      []string // explicit host:port list (comma-target mode)
	dialTimeout time.Duration
	pushTimeout time.Duration
	refresh     time.Duration
	resolve     func(ctx context.Context, host string) ([]string, error)
	dial        dialFunc

	mu     sync.Mutex
	conns  map[string]conn // addr -> conn
	loop   context.CancelFunc
	closed bool
}

// Result reports per-recipient online delivery across all gateways.
type Result struct {
	Delivered      map[string]bool
	OfflineUserIDs []string
}

// Request is one message to broadcast.
type Request struct {
	ConversationID string
	RecipientIDs   []string
	EventJSON      []byte
	// EventType is the delivery event type (pkg/gateway/delivery.Event.Type);
	// empty defaults to "message_received" on the gateway side.
	EventType string
	// TraceID only feeds the gateway's logs/tracing; event_json already carries
	// the trace fields for the client-visible payload.
	TraceID string
}

// New validates the target and constructs a client. No connection is made until
// Start.
func New(cfg Config) (*Client, error) {
	target := strings.TrimSpace(cfg.Target)
	if target == "" {
		return nil, errors.New("gateway client target is required")
	}
	c := &Client{
		dialTimeout: orDefault(cfg.DialTimeout, defaultDialTimeout),
		pushTimeout: orDefault(cfg.PushTimeout, defaultPushTimeout),
		refresh:     orDefault(cfg.Refresh, defaultRefresh),
		resolve:     defaultResolve,
		dial:        defaultDial,
		conns:       map[string]conn{},
	}
	if strings.Contains(target, ",") {
		for _, item := range strings.Split(target, ",") {
			if item = strings.TrimSpace(item); item != "" {
				c.static = append(c.static, item)
			}
		}
		if len(c.static) == 0 {
			return nil, errors.New("gateway client target list is empty")
		}
		return c, nil
	}
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return nil, fmt.Errorf("gateway client target must be host:port: %w", err)
	}
	c.host = host
	c.port = port
	return c, nil
}

// Start does an initial resolve (fail-loud if no gateway is reachable) and then
// re-resolves periodically so new gateway pods join the broadcast set. The
// supplied ctx bounds the client's lifetime; Close also stops the refresh loop.
func (c *Client) Start(ctx context.Context) error {
	if err := c.refreshConns(ctx); err != nil {
		return err
	}
	loopCtx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		cancel()
		return errors.New("gateway client is closed")
	}
	c.loop = cancel
	c.mu.Unlock()
	go c.refreshLoop(loopCtx)
	return nil
}

func (c *Client) refreshLoop(ctx context.Context) {
	ticker := time.NewTicker(c.refresh)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := c.refreshConns(ctx); err != nil {
				logx.WithContext(ctx).Errorf("msggateway client: refresh gateway conns: %v", err)
			}
		}
	}
}

// targets resolves the current set of gateway addresses.
func (c *Client) targets(ctx context.Context) ([]string, error) {
	if len(c.static) > 0 {
		return append([]string(nil), c.static...), nil
	}
	ips, err := c.resolve(ctx, c.host)
	if err != nil {
		return nil, fmt.Errorf("resolve gateway host %q: %w", c.host, err)
	}
	addrs := make([]string, 0, len(ips))
	for _, ip := range ips {
		addrs = append(addrs, net.JoinHostPort(ip, c.port))
	}
	sort.Strings(addrs)
	return addrs, nil
}

func (c *Client) refreshConns(ctx context.Context) error {
	addrs, err := c.targets(ctx)
	if err != nil {
		return err
	}
	if len(addrs) == 0 {
		return fmt.Errorf("no gateway instances resolved for %q", c.host)
	}
	want := make(map[string]struct{}, len(addrs))
	for _, addr := range addrs {
		want[addr] = struct{}{}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("gateway client is closed")
	}
	// Drop conns to vanished pods.
	for addr, existing := range c.conns {
		if _, ok := want[addr]; !ok {
			_ = existing.Close()
			delete(c.conns, addr)
		}
	}
	// Dial new pods.
	for addr := range want {
		if _, ok := c.conns[addr]; ok {
			continue
		}
		dialCtx, cancel := context.WithTimeout(ctx, c.dialTimeout)
		opened, err := c.dial(dialCtx, addr)
		cancel()
		if err != nil {
			logx.WithContext(ctx).Errorf("msggateway client: dial gateway %s: %v", addr, err)
			continue
		}
		c.conns[addr] = opened
	}
	if len(c.conns) == 0 {
		return fmt.Errorf("no gateway conns established (resolved %d addr)", len(addrs))
	}
	return nil
}

func (c *Client) snapshot() []conn {
	c.mu.Lock()
	defer c.mu.Unlock()
	conns := make([]conn, 0, len(c.conns))
	for _, existing := range c.conns {
		conns = append(conns, existing)
	}
	return conns
}

// Broadcast pushes one message to every gateway and aggregates per-user delivery.
// It is BroadcastBatch with a single event, kept for call sites that genuinely
// push one event.
func (c *Client) Broadcast(ctx context.Context, req Request) (Result, error) {
	results, err := c.BroadcastBatch(ctx, []Request{req})
	if err != nil {
		return Result{}, err
	}
	if len(results) == 0 {
		return Result{}, errors.New("msggateway client: broadcast returned no result")
	}
	return results[0], nil
}

// BroadcastBatch pushes one batch of events to every gateway and aggregates
// per-event, per-user delivery: ONE BatchPushEvents RPC per gateway instance,
// regardless of how many events the batch carries.
//
// A gateway-level RPC error fails the whole call (returns error): a recipient
// might be connected to that unreachable instance, so silently treating it as
// offline would be a false negative. Callers retry the batch (at-least-once
// delivery; the payload carries server_msg_id so clients dedupe) or record the
// failed delivery and let clients reconcile via pull_messages.
//
// The result slice is aligned with requests: results[i] belongs to requests[i].
// Recipients missing from a gateway's reply (a buggy/older gateway) are treated
// as not delivered rather than failing the batch.
func (c *Client) BroadcastBatch(ctx context.Context, requests []Request) ([]Result, error) {
	if len(requests) == 0 {
		return nil, nil
	}
	grpcReq := &gatewaypb.BatchPushEventsReq{Events: make([]*gatewaypb.PushEvent, len(requests))}
	for i, req := range requests {
		grpcReq.Events[i] = &gatewaypb.PushEvent{
			EventType:      req.EventType,
			ConversationId: req.ConversationID,
			PushToUserIds:  req.RecipientIDs,
			EventJson:      req.EventJSON,
			TraceId:        req.TraceID,
		}
	}

	// perGateway[g][event] = that gateway's recipient results for the event.
	perGateway := make([][][]*gatewaypb.RecipientDeliveryResult, 1)

	if single, ok := c.singleConn(); ok {
		callCtx, cancel := context.WithTimeout(ctx, c.pushTimeout)
		defer cancel()
		resp, err := single.BatchPushEvents(callCtx, grpcReq)
		if err != nil {
			return nil, fmt.Errorf("msggateway broadcast failed: %w", err)
		}
		perGateway[0] = batchRecipientsByIndex(resp, len(requests))
	} else {
		conns := c.snapshot()
		if len(conns) == 0 {
			return nil, errors.New("msggateway client: no gateway conns available")
		}
		perGateway = make([][][]*gatewaypb.RecipientDeliveryResult, len(conns))
		errs := make([]error, len(conns))
		var wg sync.WaitGroup
		for i, existing := range conns {
			wg.Add(1)
			go func(i int, existing conn) {
				defer wg.Done()
				callCtx, cancel := context.WithTimeout(ctx, c.pushTimeout)
				defer cancel()
				resp, err := existing.BatchPushEvents(callCtx, grpcReq)
				if err != nil {
					errs[i] = err
					return
				}
				perGateway[i] = batchRecipientsByIndex(resp, len(requests))
			}(i, existing)
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				return nil, fmt.Errorf("msggateway broadcast failed: %w", err)
			}
		}
	}

	results := make([]Result, len(requests))
	for i, req := range requests {
		instances := make([][]*gatewaypb.RecipientDeliveryResult, len(perGateway))
		for g := range perGateway {
			instances[g] = perGateway[g][i]
		}
		results[i] = aggregateBroadcast(req.RecipientIDs, instances)
	}
	return results, nil
}

// batchRecipientsByIndex maps a batch reply onto request order. Results without
// a valid index, or with an index outside the batch, are dropped.
func batchRecipientsByIndex(resp *gatewaypb.BatchPushEventsResp, count int) [][]*gatewaypb.RecipientDeliveryResult {
	byIndex := make([][]*gatewaypb.RecipientDeliveryResult, count)
	if resp == nil {
		return byIndex
	}
	for _, result := range resp.GetResults() {
		index := int(result.GetIndex())
		if index < 0 || index >= count {
			continue
		}
		byIndex[index] = result.GetRecipients()
	}
	return byIndex
}

// aggregateBroadcast turns per-instance recipient results into the caller-facing
// Result. Delivered wins across instances (a user may hold connections on more
// than one gateway); everyone not delivered is reported offline.
func aggregateBroadcast(recipientIDs []string, recipients [][]*gatewaypb.RecipientDeliveryResult) Result {
	delivered := make(map[string]bool, len(recipientIDs))
	for _, perInstance := range recipients {
		for _, recipient := range perInstance {
			if recipient.GetStatus() == delivery.StatusDelivered {
				delivered[recipient.GetUserId()] = true
			}
		}
	}

	offline := make([]string, 0)
	for _, userID := range recipientIDs {
		userID = strings.TrimSpace(userID)
		if userID == "" {
			continue
		}
		if !delivered[userID] {
			offline = append(offline, userID)
		}
	}
	return Result{Delivered: delivered, OfflineUserIDs: offline}
}

// singleConn returns the only gateway conn when exactly one is established. This
// is the steady state for a single-replica gateway and the fast path for
// Broadcast: no slice, no goroutine, no WaitGroup per message.
func (c *Client) singleConn() (conn, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.conns) != 1 {
		return nil, false
	}
	for _, existing := range c.conns {
		return existing, true
	}
	return nil, false
}

// Ready reports whether at least one gateway conn is established.
func (c *Client) Ready(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.conns) == 0 {
		return errors.New("no gateway conns")
	}
	return nil
}

// Close stops the refresh loop and closes every gateway conn.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.loop != nil {
		c.loop()
		c.loop = nil
	}
	for addr, existing := range c.conns {
		_ = existing.Close()
		delete(c.conns, addr)
	}
	return nil
}

func defaultResolve(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupHost(ctx, host)
}

func defaultDial(ctx context.Context, addr string) (conn, error) {
	cc, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithChainUnaryInterceptor(observability.GRPCUnaryClientInterceptor()),
	)
	if err != nil {
		return nil, err
	}
	return grpcConn{ClientConn: cc, GatewayServiceClient: gatewaypb.NewGatewayServiceClient(cc)}, nil
}

type grpcConn struct {
	*grpc.ClientConn
	gatewaypb.GatewayServiceClient
}

func orDefault(d, fallback time.Duration) time.Duration {
	if d <= 0 {
		return fallback
	}
	return d
}
