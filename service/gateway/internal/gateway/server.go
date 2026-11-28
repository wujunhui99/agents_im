// Package gateway implements the gateway service downstream-push gRPC surface
// (03-message-pipeline §6.2). The push side broadcasts to every gateway instance
// (k8s headless DNS fan-out); each gateway delivers only to the WebSocket
// connections it holds locally and returns per-user status. The caller
// aggregates those statuses across all gateways to decide who is truly offline
// (二段式 toOfflinePush).
//
// Since issue #704 P1 the surface has two entries:
//
//	BatchPushOneMsg — one event per RPC (kept, semantics unchanged);
//	BatchPushEvents — a whole pipeline batch per RPC (msg-rpc 的 deliver 路径).
package gateway

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/zeromicro/go-zero/core/logx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	gatewaypb "github.com/wujunhui99/agents_im_protocol/gateway/v1"
)

// MaxBatchEvents caps one BatchPushEvents call. The msg-rpc pipeline sends at
// most 16 events per batch; the cap only bounds a misbehaving caller.
const MaxBatchEvents = 128

// PushDeliverer is the local-delivery surface the gRPC server needs
// (real: *ws.Server). It delivers to this instance's own connections only.
type PushDeliverer interface {
	PushToConversation(ctx context.Context, conversationID string, recipientUserIDs []string, event delivery.Event) (delivery.Result, error)
}

// BatchPushDeliverer is the optional batch surface of a PushDeliverer. When the
// concrete deliverer implements it, one BatchPushEvents call is handed over as a
// whole so it can group by user/connection; otherwise the server falls back to
// one PushToConversation per event.
type BatchPushDeliverer interface {
	PushEvents(ctx context.Context, requests []delivery.ConversationEvent) ([]delivery.Result, error)
}

// Server adapts the gateway's local delivery to the GatewayService contract.
type Server struct {
	gatewaypb.UnimplementedGatewayServiceServer
	deliverer PushDeliverer
}

func New(deliverer PushDeliverer) *Server {
	return &Server{deliverer: deliverer}
}

func (s *Server) BatchPushOneMsg(ctx context.Context, req *gatewaypb.BatchPushOneMsgReq) (*gatewaypb.BatchPushOneMsgResp, error) {
	if s == nil || s.deliverer == nil {
		return nil, status.Error(codes.Unavailable, "gateway delivery not configured")
	}
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	var event delivery.Event
	if len(req.GetEventJson()) > 0 {
		if err := json.Unmarshal(req.GetEventJson(), &event); err != nil {
			return nil, status.Error(codes.InvalidArgument, fmt.Sprintf("decode event_json: %v", err))
		}
	}

	result, err := s.deliverer.PushToConversation(ctx, req.GetConversationId(), req.GetPushToUserIds(), event)
	if err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}

	return &gatewaypb.BatchPushOneMsgResp{Recipients: recipientResults(result)}, nil
}

// BatchPushEvents decodes a whole batch and delivers it to this instance's local
// connections. Guarantees:
//
//   - one reply entry per request event, aligned by index;
//   - a per-event permanent error (bad event_json / missing type) is reported in
//     that entry's error and does NOT abort the other events;
//   - a deliverer-level failure fails the RPC with Unavailable, and the caller
//     retries the whole batch (at-least-once; duplicates are deduped by
//     server_msg_id on the client).
func (s *Server) BatchPushEvents(ctx context.Context, req *gatewaypb.BatchPushEventsReq) (*gatewaypb.BatchPushEventsResp, error) {
	if s == nil || s.deliverer == nil {
		return nil, status.Error(codes.Unavailable, "gateway delivery not configured")
	}
	if req == nil || len(req.GetEvents()) == 0 {
		return nil, status.Error(codes.InvalidArgument, "events are required")
	}
	if len(req.GetEvents()) > MaxBatchEvents {
		return nil, status.Error(codes.InvalidArgument, fmt.Sprintf("too many events: %d > %d", len(req.GetEvents()), MaxBatchEvents))
	}

	results := make([]*gatewaypb.PushEventResult, len(req.GetEvents()))
	requests := make([]delivery.ConversationEvent, 0, len(req.GetEvents()))
	requestIndexes := make([]int, 0, len(req.GetEvents()))

	for index, pushEvent := range req.GetEvents() {
		results[index] = &gatewaypb.PushEventResult{Index: int32(index)}
		event, err := decodePushEvent(pushEvent)
		if err != nil {
			// Permanent per-event error: report it on that event only, log it so a
			// producer bug is visible (the batch still delivers the rest).
			logx.WithContext(ctx).Errorf("gateway: batch push event %d (conversation_id=%q) decode failed: %v",
				index, pushEvent.GetConversationId(), err)
			results[index].Error = err.Error()
			continue
		}
		requests = append(requests, delivery.ConversationEvent{
			ConversationID:   pushEvent.GetConversationId(),
			RecipientUserIDs: pushEvent.GetPushToUserIds(),
			Event:            event,
		})
		requestIndexes = append(requestIndexes, index)
	}
	if len(requests) == 0 {
		return &gatewaypb.BatchPushEventsResp{Results: results}, nil
	}

	if batchDeliverer, ok := s.deliverer.(BatchPushDeliverer); ok {
		delivered, err := batchDeliverer.PushEvents(ctx, requests)
		if err != nil {
			return nil, status.Error(codes.Unavailable, err.Error())
		}
		for i, result := range delivered {
			if i >= len(requestIndexes) {
				break
			}
			results[requestIndexes[i]].Recipients = recipientResults(result)
		}
		return &gatewaypb.BatchPushEventsResp{Results: results}, nil
	}

	for i, request := range requests {
		result, err := s.deliverer.PushToConversation(ctx, request.ConversationID, request.RecipientUserIDs, request.Event)
		if err != nil {
			results[requestIndexes[i]].Error = err.Error()
			continue
		}
		results[requestIndexes[i]].Recipients = recipientResults(result)
	}
	return &gatewaypb.BatchPushEventsResp{Results: results}, nil
}

// decodePushEvent turns one wire event into a delivery.Event. event_type is
// authoritative only when event_json does not carry a type; mismatched values
// are not an error (event_json is what the client receives).
func decodePushEvent(pushEvent *gatewaypb.PushEvent) (delivery.Event, error) {
	var event delivery.Event
	if pushEvent == nil {
		return event, fmt.Errorf("event is required")
	}
	if len(pushEvent.GetEventJson()) > 0 {
		if err := json.Unmarshal(pushEvent.GetEventJson(), &event); err != nil {
			return event, fmt.Errorf("decode event_json: %w", err)
		}
	}
	if event.Type == "" {
		event.Type = pushEvent.GetEventType()
	}
	if event.Type == "" {
		return event, fmt.Errorf("event_type is required")
	}
	if event.Data.ConversationID == "" {
		event.Data.ConversationID = pushEvent.GetConversationId()
	}
	if event.Data.TraceID == "" {
		event.Data.TraceID = pushEvent.GetTraceId()
	}
	return event, nil
}

func recipientResults(result delivery.Result) []*gatewaypb.RecipientDeliveryResult {
	recipients := make([]*gatewaypb.RecipientDeliveryResult, 0, len(result.Recipients))
	for _, recipient := range result.Recipients {
		recipients = append(recipients, &gatewaypb.RecipientDeliveryResult{
			UserId: recipient.UserID,
			Status: recipient.Status,
			Error:  recipient.Error,
		})
	}
	return recipients
}
