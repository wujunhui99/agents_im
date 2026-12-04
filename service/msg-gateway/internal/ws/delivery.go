package ws

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/presence"
	wspb "github.com/wujunhui99/agents_im_protocol/ws/v1"
)

var errNilConnectionManager = errors.New("connection manager is not configured")

type InMemoryDeliveryDispatcher struct {
	connections *ConnectionManager
	presence    presence.PresenceStore
	instanceID  string
}

func NewPresenceAwareDeliveryDispatcher(manager *ConnectionManager, store presence.PresenceStore, instanceID string) *InMemoryDeliveryDispatcher {
	return &InMemoryDeliveryDispatcher{
		connections: manager,
		presence:    store,
		instanceID:  strings.TrimSpace(instanceID),
	}
}

func (d *InMemoryDeliveryDispatcher) DeliverToUser(ctx context.Context, userID string, event delivery.Event) (delivery.Result, error) {
	ctx, span := observability.StartSpan(ctx, "gateway.delivery.user")
	defer span.End()
	if d == nil || d.connections == nil {
		observability.RecordSpanError(span, errNilConnectionManager)
		return delivery.Result{}, errNilConnectionManager
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return delivery.Result{}, apperror.InvalidArgument("delivery user_id is required")
	}
	if strings.TrimSpace(event.Type) == "" {
		return delivery.Result{}, apperror.InvalidArgument("delivery event type is required")
	}

	result := delivery.Result{ConversationID: event.Data.ConversationID}
	recipient, err := d.deliverToUser(ctx, userID, event)
	result.AddRecipient(recipient)
	return result, err
}

func (d *InMemoryDeliveryDispatcher) DeliverToConversation(ctx context.Context, conversationID string, recipientUserIDs []string, event delivery.Event) (delivery.Result, error) {
	if event.Data.TraceID != "" {
		ctx = observability.ContextWithTrace(ctx, observability.TraceContext{
			TraceID:     event.Data.TraceID,
			RequestID:   event.Data.RequestID,
			TraceParent: event.Data.TraceParent,
			TraceState:  event.Data.TraceState,
		})
	}
	ctx, span := observability.StartSpan(ctx, "gateway.delivery.conversation")
	defer span.End()
	if d == nil || d.connections == nil {
		observability.RecordSpanError(span, errNilConnectionManager)
		return delivery.Result{}, errNilConnectionManager
	}
	conversationID = strings.TrimSpace(conversationID)
	if conversationID == "" {
		return delivery.Result{}, apperror.InvalidArgument("conversation_id is required")
	}
	if strings.TrimSpace(event.Type) == "" {
		return delivery.Result{}, apperror.InvalidArgument("delivery event type is required")
	}
	if strings.TrimSpace(event.Data.ConversationID) == "" {
		event.Data.ConversationID = conversationID
	}

	result := delivery.Result{ConversationID: conversationID}
	seen := make(map[string]struct{}, len(recipientUserIDs))
	for _, recipientUserID := range recipientUserIDs {
		recipientUserID = strings.TrimSpace(recipientUserID)
		if recipientUserID == "" {
			continue
		}
		if _, ok := seen[recipientUserID]; ok {
			continue
		}
		seen[recipientUserID] = struct{}{}

		recipient, err := d.deliverToUser(ctx, recipientUserID, event)
		result.AddRecipient(recipient)
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

func (d *InMemoryDeliveryDispatcher) deliverToUser(ctx context.Context, userID string, event delivery.Event) (delivery.RecipientResult, error) {
	record := func(recipient delivery.RecipientResult, err error) (delivery.RecipientResult, error) {
		if recipient.Status != "" {
			observability.RecordDeliveryAttempt(string(recipient.Status))
		}
		return recipient, err
	}

	if err := ctx.Err(); err != nil {
		return record(delivery.RecipientResult{
			UserID: userID,
			Status: delivery.StatusFailed,
			Error:  err.Error(),
		}, err)
	}

	routes, err := d.lookupRoutes(ctx, userID)
	if err != nil {
		return record(delivery.RecipientResult{
			UserID: userID,
			Status: delivery.StatusFailed,
			Error:  err.Error(),
		}, err)
	}
	if d.presence != nil && len(routes) == 0 {
		return record(delivery.RecipientResult{
			UserID: userID,
			Status: delivery.StatusOffline,
		}, nil)
	}

	connections := d.connections.UserConnections(userID)
	if len(connections) == 0 {
		if len(routes) > 0 {
			return record(delivery.RecipientResult{
				UserID: userID,
				Status: delivery.StatusRouted,
				Routes: routes,
			}, nil)
		}
		return record(delivery.RecipientResult{
			UserID: userID,
			Status: delivery.StatusOffline,
		}, nil)
	}

	recipient := delivery.RecipientResult{
		UserID: userID,
		Status: delivery.StatusFailed,
		Routes: routes,
	}
	for _, conn := range connections {
		if err := ctx.Err(); err != nil {
			recipient.Error = err.Error()
			return record(recipient, err)
		}
		if conn == nil {
			continue
		}
		if err := conn.writeJSON(event); err != nil {
			recipient.FailedConnectionIDs = append(recipient.FailedConnectionIDs, conn.ID)
			recipient.Error = err.Error()
			d.connections.Unregister(conn.ID)
			continue
		}
		recipient.DeliveredConnectionIDs = append(recipient.DeliveredConnectionIDs, conn.ID)
	}
	if len(recipient.DeliveredConnectionIDs) > 0 {
		recipient.Status = delivery.StatusDelivered
	}
	if len(recipient.FailedConnectionIDs) == 0 {
		recipient.Error = ""
	}
	return record(recipient, nil)
}

// deliveryUserEvent is one (request, event) pair addressed to a user, in push
// request order.
type deliveryUserEvent struct {
	requestIndex int
	event        delivery.Event
}

// sharedDeliveryFrame memoizes the single protobuf encoding of one event set
// within a DeliverEvents call. The encoded frame is immutable, so every binary
// connection whose user receives the same ordered event set shares the same
// []byte instead of re-encoding it in its writer.
type sharedDeliveryFrame struct {
	built     bool
	frame     []byte
	encodeErr error
}

// frameFor builds and encodes the batch on first use and returns the cached
// immutable frame afterwards. On error the caller falls back to per-connection
// encoding, which keeps the writer's 1 MiB split behaviour intact.
func (s *sharedDeliveryFrame) frameFor(events []delivery.Event) ([]byte, error) {
	if s == nil {
		return nil, errors.New("shared delivery frame is nil")
	}
	if s.built {
		return s.frame, s.encodeErr
	}
	s.built = true
	protoEvents := make([]*wspb.ServerEvent, len(events))
	for i := range events {
		protoEvents[i] = serverEventFromDelivery(events[i])
	}
	s.frame, s.encodeErr = encodeServerFrame(protoEvents)
	return s.frame, s.encodeErr
}

// deliveryEventSetKey identifies an ordered event set by its request indices.
// Request indices are unique within one DeliverEvents call, so an identical key
// means an identical ordered run of delivery.Event values.
func deliveryEventSetKey(events []deliveryUserEvent) string {
	key := make([]byte, 0, len(events)*4)
	for _, item := range events {
		key = strconv.AppendInt(key, int64(item.requestIndex), 10)
		key = append(key, ',')
	}
	return string(key)
}

// sharedDeliveryFrameFor returns the cached frame for this ordered event set,
// creating the cache entry on first use. It returns nil when no connection for
// the user speaks the binary protocol, so JSON-only users never pay for a
// protobuf encode.
func sharedDeliveryFrameFor(cache map[string]*sharedDeliveryFrame, events []deliveryUserEvent, connections []*Connection) *sharedDeliveryFrame {
	for _, conn := range connections {
		if conn == nil || !conn.usesBinary() {
			continue
		}
		key := deliveryEventSetKey(events)
		shared := cache[key]
		if shared == nil {
			shared = &sharedDeliveryFrame{}
			cache[key] = shared
		}
		return shared
	}
	return nil
}

// writeSharedServerEvents enqueues one already encoded frame on a binary
// connection. If the shared encoding failed, it falls back to the per-connection
// path so the writer can split an oversized batch itself.
func (c *Connection) writeSharedServerEvents(shared *sharedDeliveryFrame, events []delivery.Event) []error {
	frame, err := shared.frameFor(events)
	if err != nil {
		return c.writeEvents(events)
	}
	errs := make([]error, len(events))
	if err := c.enqueueEncodedFrame(frame, len(events), false); err != nil {
		for i := range errs {
			errs[i] = err
		}
	}
	return errs
}

// DeliverEvents delivers a whole gateway push batch locally (issue #704 P1).
//
// It differs from calling DeliverToConversation per event in ways that do not
// change the per-recipient contract:
//
//   - grouping by user: one presence/route lookup per user per batch instead of
//     one per (event,user);
//   - grouping by encoded event set: binary connections whose users receive the
//     same ordered events share ONE encoded ServerFrame, so the protobuf is
//     marshalled once per set instead of once per connection;
//   - grouping by connection for JSON fallback: one write lock + one write
//     deadline per connection per batch, then one JSON frame per event (frames
//     stay separate, so the client-visible payload is unchanged).
//
// A malformed event becomes a failed recipient on that event only; a healthy
// event in the same batch is still delivered. The returned slice is aligned with
// requests.
func (d *InMemoryDeliveryDispatcher) DeliverEvents(ctx context.Context, requests []delivery.ConversationEvent) ([]delivery.Result, error) {
	if d == nil || d.connections == nil {
		return nil, errNilConnectionManager
	}

	results := make([]delivery.Result, len(requests))
	for i := range requests {
		results[i].ConversationID = requests[i].ConversationID
	}

	// byUser[userID] = every (event, request index) that user must receive,
	// in request order. userOrder keeps the output deterministic.
	byUser := make(map[string][]deliveryUserEvent, len(requests))
	userOrder := make([]string, 0, len(requests))

	for i, request := range requests {
		conversationID := strings.TrimSpace(request.ConversationID)
		if conversationID == "" {
			addRecipient(&results[i], delivery.RecipientResult{Status: delivery.StatusFailed, Error: "conversation_id is required"})
			continue
		}
		event := request.Event
		if strings.TrimSpace(event.Type) == "" {
			addRecipient(&results[i], delivery.RecipientResult{Status: delivery.StatusFailed, Error: "delivery event type is required"})
			continue
		}
		if strings.TrimSpace(event.Data.ConversationID) == "" {
			event.Data.ConversationID = conversationID
		}
		seen := make(map[string]struct{}, len(request.RecipientUserIDs))
		for _, recipientUserID := range request.RecipientUserIDs {
			recipientUserID = strings.TrimSpace(recipientUserID)
			if recipientUserID == "" {
				continue
			}
			if _, ok := seen[recipientUserID]; ok {
				continue
			}
			seen[recipientUserID] = struct{}{}
			if _, ok := byUser[recipientUserID]; !ok {
				userOrder = append(userOrder, recipientUserID)
			}
			byUser[recipientUserID] = append(byUser[recipientUserID], deliveryUserEvent{requestIndex: i, event: event})
		}
	}

	// One shared frame per distinct ordered event set in this batch. The cache
	// is local to this call; every connection that enqueues the frame keeps its
	// own reference to the immutable bytes.
	sharedFrames := make(map[string]*sharedDeliveryFrame, len(userOrder))

	for _, userID := range userOrder {
		events := byUser[userID]
		routes, routeErr := d.lookupRoutes(ctx, userID)
		if routeErr != nil {
			for _, item := range events {
				addRecipient(&results[item.requestIndex], delivery.RecipientResult{
					UserID: userID,
					Status: delivery.StatusFailed,
					Error:  routeErr.Error(),
				})
			}
			continue
		}

		// Same precedence as the single-event path: the presence store is the
		// source of truth for "online"; no route means offline even if a stale
		// local connection still exists.
		if d.presence != nil && len(routes) == 0 {
			for _, item := range events {
				addRecipient(&results[item.requestIndex], delivery.RecipientResult{
					UserID: userID,
					Status: delivery.StatusOffline,
				})
			}
			continue
		}

		connections := d.connections.UserConnections(userID)
		if len(connections) == 0 {
			status := delivery.StatusOffline
			if len(routes) > 0 {
				status = delivery.StatusRouted
			}
			for _, item := range events {
				recipient := delivery.RecipientResult{UserID: userID, Status: status}
				if status == delivery.StatusRouted {
					recipient.Routes = routes
				}
				addRecipient(&results[item.requestIndex], recipient)
			}
			continue
		}

		connEvents := make([]delivery.Event, len(events))
		for k := range events {
			connEvents[k] = events[k].event
		}
		// Only binary connections need the encoded frame; JSON connections keep
		// the legacy per-event text frames and never trigger an encode.
		shared := sharedDeliveryFrameFor(sharedFrames, events, connections)

		delivered := make([][]string, len(events))
		failed := make([][]string, len(events))
		writeErrs := make([]string, len(events))
		for _, conn := range connections {
			if conn == nil {
				continue
			}
			if err := ctx.Err(); err != nil {
				for k := range events {
					failed[k] = append(failed[k], conn.ID)
					if writeErrs[k] == "" {
						writeErrs[k] = err.Error()
					}
				}
				break
			}
			var errs []error
			if conn.usesBinary() {
				errs = conn.writeSharedServerEvents(shared, connEvents)
			} else {
				errs = conn.writeEvents(connEvents)
			}
			connectionBroken := false
			for k, writeErr := range errs {
				if writeErr == nil {
					delivered[k] = append(delivered[k], conn.ID)
					continue
				}
				failed[k] = append(failed[k], conn.ID)
				if writeErrs[k] == "" {
					writeErrs[k] = writeErr.Error()
				}
				connectionBroken = true
			}
			if connectionBroken {
				d.connections.Unregister(conn.ID)
				break
			}
		}

		for k, item := range events {
			recipient := delivery.RecipientResult{
				UserID:                 userID,
				Status:                 delivery.StatusFailed,
				Routes:                 routes,
				DeliveredConnectionIDs: delivered[k],
				FailedConnectionIDs:    failed[k],
				Error:                  writeErrs[k],
			}
			if len(recipient.DeliveredConnectionIDs) > 0 {
				recipient.Status = delivery.StatusDelivered
			}
			if len(recipient.FailedConnectionIDs) == 0 {
				recipient.Error = ""
			}
			addRecipient(&results[item.requestIndex], recipient)
		}
	}

	return results, nil
}

// addRecipient appends one per-user outcome and records its metric label.
func addRecipient(result *delivery.Result, recipient delivery.RecipientResult) {
	if recipient.Status != "" {
		observability.RecordDeliveryAttempt(string(recipient.Status))
	}
	result.AddRecipient(recipient)
}

func (d *InMemoryDeliveryDispatcher) lookupRoutes(ctx context.Context, userID string) ([]delivery.Route, error) {
	if d.presence == nil {
		return nil, nil
	}
	connections, err := d.presence.ListUserConnections(ctx, userID)
	if err != nil {
		return nil, err
	}
	routes := make([]delivery.Route, 0, len(connections))
	for _, metadata := range connections {
		routes = append(routes, delivery.Route{
			UserID:       metadata.UserID,
			ConnectionID: metadata.ConnectionID,
			InstanceID:   metadata.InstanceID,
			GatewayID:    metadata.GatewayID,
			DeviceID:     metadata.DeviceID,
			Platform:     metadata.Platform,
			Local:        sameInstance(metadata.InstanceID, metadata.GatewayID, d.instanceID),
		})
	}
	return routes, nil
}

func sameInstance(instanceID string, gatewayID string, localInstanceID string) bool {
	localInstanceID = strings.TrimSpace(localInstanceID)
	if localInstanceID == "" {
		return false
	}
	return strings.TrimSpace(instanceID) == localInstanceID || strings.TrimSpace(gatewayID) == localInstanceID
}
