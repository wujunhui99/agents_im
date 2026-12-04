package ws

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/gateway"
	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	"github.com/wujunhui99/agents_im/pkg/observability"
	wspb "github.com/wujunhui99/agents_im_protocol/ws/v1"
	"google.golang.org/protobuf/proto"
)

// SubprotocolBinary is the WebSocket subprotocol a client offers to switch the
// connection to the binary protobuf wire format (issue #704 P2). A client that
// does not offer it stays on the legacy JSON text frame contract.
const SubprotocolBinary = "agents-im.ws.v1"

const (
	binaryFrameHeaderSize = 4
	maxBinaryFrameBytes   = 1 << 20
	maxOutboundQueue      = 4096
)

var (
	errBinaryFrameTooShort = errors.New("binary frame is shorter than its length prefix")
	errBinaryFrameTooLarge = errors.New("binary frame exceeds the 1 MiB limit")
	errBinaryFrameLength   = errors.New("binary frame length prefix does not match the payload")
	errOutboundClosed      = errors.New("websocket outbound queue is closed")
	errOutboundOverflow    = errors.New("websocket outbound queue overflow")
)

// encodeServerFrame wraps one coalesced ServerFrame in the wire envelope:
// uint32 big-endian payload length followed by the protobuf payload.
//
// The frame is allocated once at its final size and the protobuf is marshalled
// directly into the payload region (Size + MarshalAppend) instead of marshalling
// into a temporary buffer and copying it. The returned slice is immutable: the
// fanout path enqueues the same frame on many connections.
func encodeServerFrame(events []*wspb.ServerEvent) ([]byte, error) {
	if len(events) == 0 {
		return nil, errors.New("server frame has no events")
	}
	frame := &wspb.ServerFrame{Events: events}
	size := proto.Size(frame)
	if size > maxBinaryFrameBytes {
		return nil, errBinaryFrameTooLarge
	}
	raw := make([]byte, binaryFrameHeaderSize+size)
	binary.BigEndian.PutUint32(raw[:binaryFrameHeaderSize], uint32(size))
	payload, err := (proto.MarshalOptions{}).MarshalAppend(raw[binaryFrameHeaderSize:binaryFrameHeaderSize], frame)
	if err != nil {
		return nil, fmt.Errorf("marshal server frame: %w", err)
	}
	if len(payload) != size {
		return nil, fmt.Errorf("marshal server frame: encoded %d bytes, want %d", len(payload), size)
	}
	return raw, nil
}

// decodeClientFrame validates the length prefix and unmarshals one ClientFrame.
func decodeClientFrame(raw []byte) (*wspb.ClientFrame, error) {
	if len(raw) < binaryFrameHeaderSize {
		return nil, errBinaryFrameTooShort
	}
	size := binary.BigEndian.Uint32(raw[:binaryFrameHeaderSize])
	if size == 0 {
		return nil, errBinaryFrameTooShort
	}
	if size > maxBinaryFrameBytes {
		return nil, errBinaryFrameTooLarge
	}
	if int(size) != len(raw)-binaryFrameHeaderSize {
		return nil, errBinaryFrameLength
	}
	frame := &wspb.ClientFrame{}
	if err := proto.Unmarshal(raw[binaryFrameHeaderSize:], frame); err != nil {
		return nil, fmt.Errorf("unmarshal client frame: %w", err)
	}
	return frame, nil
}

// serverEventFromDelivery maps one internal delivery event onto the binary
// ServerEvent oneof. Unknown event types keep their JSON data in RawEvent, so a
// binary connection sees exactly the events the JSON connection would.
func serverEventFromDelivery(event delivery.Event) *wspb.ServerEvent {
	switch event.Type {
	case delivery.EventMessageReceived:
		return &wspb.ServerEvent{Event: &wspb.ServerEvent_MessageReceived{
			MessageReceived: protoMessageFromDelivery(event.Data),
		}}
	case delivery.EventMessageDelivered:
		return &wspb.ServerEvent{Event: &wspb.ServerEvent_MessageDelivered{
			MessageDelivered: protoMessageFromDelivery(event.Data),
		}}
	default:
		data, err := json.Marshal(event.Data)
		if err != nil {
			data = nil
		}
		return &wspb.ServerEvent{Event: &wspb.ServerEvent_Raw{Raw: &wspb.RawEvent{
			Type:     event.Type,
			DataJson: string(data),
		}}}
	}
}

func protoMessageFromDelivery(message delivery.Message) *wspb.Message {
	var metadata string
	if len(message.ContentMetadata) > 0 {
		if encoded, err := json.Marshal(message.ContentMetadata); err == nil {
			metadata = string(encoded)
		}
	}
	return &wspb.Message{
		ServerMsgId:           message.ServerMsgID,
		ClientMsgId:           message.ClientMsgID,
		ConversationId:        message.ConversationID,
		Seq:                   message.Seq,
		SenderId:              message.SenderID,
		ReceiverId:            message.ReceiverID,
		GroupId:               message.GroupID,
		ChatType:              message.ChatType,
		ContentType:           message.ContentType,
		Content:               message.Content,
		ContentMetadataJson:   metadata,
		MessageOrigin:         message.MessageOrigin,
		AgentAccountId:        message.AgentAccountID,
		TriggerServerMsgId:    message.TriggerServerMsgID,
		AgentRunId:            message.AgentRunID,
		AllowRecursiveTrigger: message.AllowRecursiveTrigger,
		SendTime:              message.SendTime,
		CreatedAt:             message.CreatedAt,
		TraceId:               message.TraceID,
		RequestId:             message.RequestID,
		Traceparent:           message.TraceParent,
		Tracestate:            message.TraceState,
	}
}

func protoMessageFromSnapshot(message gateway.MessageSnapshot) *wspb.Message {
	return &wspb.Message{
		ServerMsgId:           message.ServerMsgID,
		ClientMsgId:           message.ClientMsgID,
		ConversationId:        message.ConversationID,
		Seq:                   message.Seq,
		SenderId:              message.SenderID,
		ReceiverId:            message.ReceiverID,
		GroupId:               message.GroupID,
		ChatType:              message.ChatType,
		ContentType:           message.ContentType,
		Content:               message.Content,
		MessageOrigin:         message.MessageOrigin,
		AgentAccountId:        message.AgentAccountID,
		TriggerServerMsgId:    message.TriggerServerMsgID,
		AgentRunId:            message.AgentRunID,
		AllowRecursiveTrigger: message.AllowRecursiveTrigger,
		SendTime:              message.SendTime,
		CreatedAt:             message.CreatedAt,
	}
}

// serverEventFromResponse maps one command result (the same responseFrame the
// JSON path serialises) onto the binary ServerEvent oneof.
func serverEventFromResponse(resp responseFrame) *wspb.ServerEvent {
	if resp.Error != nil {
		// No command context (malformed frame, empty oneof): that is a protocol
		// error event, not a command result.
		if strings.TrimSpace(resp.Type) == "" {
			return &wspb.ServerEvent{Event: &wspb.ServerEvent_Error{Error: &wspb.ErrorEvent{
				RequestId: resp.RequestID,
				TraceId:   resp.TraceID,
				Code:      resp.Error.Code,
				Message:   resp.Error.Message,
			}}}
		}
		return &wspb.ServerEvent{Event: &wspb.ServerEvent_CommandAck{CommandAck: &wspb.CommandAck{
			RequestId: resp.RequestID,
			TraceId:   resp.TraceID,
			Command:   resp.Type,
			Status:    resp.Status,
			Error: &wspb.CommandError{
				Code:    resp.Error.Code,
				Message: resp.Error.Message,
			},
		}}}
	}

	if resp.Type == gateway.CommandHeartbeat {
		if data, ok := resp.Data.(heartbeatData); ok {
			return &wspb.ServerEvent{Event: &wspb.ServerEvent_HeartbeatAck{HeartbeatAck: &wspb.HeartbeatAck{
				RequestId:    resp.RequestID,
				TraceId:      resp.TraceID,
				ConnectionId: data.ConnectionID,
				UserId:       data.UserID,
				InstanceId:   data.InstanceID,
				ServerTime:   data.ServerTime,
			}}}
		}
	}

	ack := &wspb.CommandAck{
		RequestId: resp.RequestID,
		TraceId:   resp.TraceID,
		Command:   resp.Type,
		Status:    resp.Status,
	}
	switch data := resp.Data.(type) {
	case gateway.SendMessageCommandResponse:
		ack.Result = &wspb.CommandAck_SendMessage{SendMessage: &wspb.SendMessageAck{
			Message:      protoMessageFromSnapshot(data.Message),
			Deduplicated: data.Deduplicated,
		}}
	case gateway.PullMessagesCommandResponse:
		messages := make([]*wspb.Message, 0, len(data.Messages))
		for _, message := range data.Messages {
			messages = append(messages, protoMessageFromSnapshot(message))
		}
		ack.Result = &wspb.CommandAck_PullMessages{PullMessages: &wspb.PullMessagesAck{
			Messages: messages,
			IsEnd:    data.IsEnd,
			NextSeq:  data.NextSeq,
		}}
	case gateway.GetConversationSeqsCommandResponse:
		states := make([]*wspb.ConversationSeqState, 0, len(data.States))
		for _, state := range data.States {
			protoState := &wspb.ConversationSeqState{
				ConversationId: state.ConversationID,
				MaxSeq:         state.MaxSeq,
				HasReadSeq:     state.HasReadSeq,
				UnreadCount:    state.UnreadCount,
				MaxSeqTime:     state.MaxSeqTime,
			}
			if state.LastMessage != nil {
				protoState.LastMessage = protoMessageFromSnapshot(*state.LastMessage)
			}
			states = append(states, protoState)
		}
		ack.Result = &wspb.CommandAck_GetConversationSeqs{GetConversationSeqs: &wspb.GetConversationSeqsAck{States: states}}
	case gateway.MarkConversationReadCommandResponse:
		ack.Result = &wspb.CommandAck_MarkConversationRead{MarkConversationRead: &wspb.MarkConversationReadAck{
			ConversationId: data.ConversationID,
			HasReadSeq:     data.HasReadSeq,
			MaxSeq:         data.MaxSeq,
			UnreadCount:    data.UnreadCount,
			Updated:        data.Updated,
		}}
	case nil:
		// Error/status-only response; the status field carries the outcome.
	default:
		// Unmodelled command result (future command over RawCommand): keep the
		// JSON payload so the client still receives data instead of losing it.
		if encoded, err := json.Marshal(resp.Data); err == nil {
			ack.DataJson = string(encoded)
		}
	}
	return &wspb.ServerEvent{Event: &wspb.ServerEvent_CommandAck{CommandAck: ack}}
}

// isPriorityResponse marks responses that must not wait behind a message burst:
// heartbeat ACKs and command/protocol errors. Ordinary successful commands stay
// in normal order.
func isPriorityResponse(resp responseFrame) bool {
	return resp.Type == gateway.CommandHeartbeat || resp.Status == gateway.AckStatusError
}

// commandTypeOfFrame returns the canonical command name carried by a binary
// ClientFrame, or "" when the oneof is unset.
func commandTypeOfFrame(frame *wspb.ClientFrame) string {
	switch frame.GetCommand().(type) {
	case *wspb.ClientFrame_Heartbeat:
		return gateway.CommandHeartbeat
	case *wspb.ClientFrame_SendMessage:
		return gateway.CommandSendMessage
	case *wspb.ClientFrame_PullMessages:
		return gateway.CommandPullMessages
	case *wspb.ClientFrame_GetConversationSeqs:
		return gateway.CommandGetConversationSeqs
	case *wspb.ClientFrame_MarkConversationRead:
		return gateway.CommandMarkConversationRead
	case *wspb.ClientFrame_Raw:
		return strings.TrimSpace(frame.GetRaw().GetCommand())
	default:
		return ""
	}
}

type commandExecutor func(context.Context) (interface{}, error)

// executeClientFrame runs one binary command through the exact same validation,
// trace, rate-limit and dispatch path as the JSON command envelope.
func (s *Server) executeClientFrame(ctx context.Context, conn *Connection, frame *wspb.ClientFrame) responseFrame {
	return s.runCommand(
		ctx,
		conn,
		frame.GetRequestId(),
		commandTypeOfFrame(frame),
		frame.GetTraceId(),
		s.commandExecutor(conn, frame),
	)
}

func (s *Server) commandExecutor(conn *Connection, frame *wspb.ClientFrame) commandExecutor {
	switch cmd := frame.GetCommand().(type) {
	case *wspb.ClientFrame_Heartbeat:
		return func(ctx context.Context) (interface{}, error) {
			return s.executeHeartbeat(ctx, conn)
		}
	case *wspb.ClientFrame_SendMessage:
		request := gateway.SendMessageCommandRequest{
			ChatType:    cmd.SendMessage.GetChatType(),
			ReceiverID:  cmd.SendMessage.GetReceiverId(),
			GroupID:     cmd.SendMessage.GetGroupId(),
			ClientMsgID: cmd.SendMessage.GetClientMsgId(),
			ContentType: cmd.SendMessage.GetContentType(),
			Content:     cmd.SendMessage.GetContent(),
		}
		return func(ctx context.Context) (interface{}, error) {
			return s.executeSendMessage(ctx, conn, request)
		}
	case *wspb.ClientFrame_PullMessages:
		request := gateway.PullMessagesCommandRequest{
			ConversationID: cmd.PullMessages.GetConversationId(),
			FromSeq:        cmd.PullMessages.GetFromSeq(),
			ToSeq:          cmd.PullMessages.GetToSeq(),
			Limit:          cmd.PullMessages.GetLimit(),
			Order:          cmd.PullMessages.GetOrder(),
		}
		return func(ctx context.Context) (interface{}, error) {
			return s.executePullMessages(ctx, conn, request)
		}
	case *wspb.ClientFrame_GetConversationSeqs:
		request := gateway.GetConversationSeqsCommandRequest{
			ConversationIDs: cmd.GetConversationSeqs.GetConversationIds(),
		}
		return func(ctx context.Context) (interface{}, error) {
			return s.executeGetConversationSeqs(ctx, conn, request)
		}
	case *wspb.ClientFrame_MarkConversationRead:
		request := gateway.MarkConversationReadCommandRequest{
			ConversationID: cmd.MarkConversationRead.GetConversationId(),
			HasReadSeq:     cmd.MarkConversationRead.GetHasReadSeq(),
		}
		return func(ctx context.Context) (interface{}, error) {
			return s.executeMarkConversationRead(ctx, conn, request)
		}
	case *wspb.ClientFrame_Raw:
		payload := json.RawMessage(strings.TrimSpace(cmd.Raw.GetPayloadJson()))
		if len(payload) == 0 {
			payload = json.RawMessage("{}")
		}
		commandType := strings.TrimSpace(cmd.Raw.GetCommand())
		return func(ctx context.Context) (interface{}, error) {
			return s.dispatch(ctx, conn, commandType, payload)
		}
	default:
		return func(context.Context) (interface{}, error) {
			return nil, apperror.InvalidArgument("type is required")
		}
	}
}

// handleBinaryFrame decodes and executes one binary ClientFrame, recording the
// inbound frame/event metrics and turning decode failures into a protocol error
// event without tearing the connection down.
func (s *Server) handleBinaryFrame(ctx context.Context, conn *Connection, raw []byte) responseFrame {
	observability.RecordWSFrame("inbound", "pb")
	observability.ObserveWSEventsPerFrame(1)

	frame, err := decodeClientFrame(raw)
	if err != nil {
		traceContext := conn.traceContext()
		resp := errorResponse("", "", apperror.InvalidArgument("binary frame is invalid"))
		resp.TraceID = traceContext.TraceID
		logWebSocketCommand(conn, traceContext, resp)
		return resp
	}
	return s.executeClientFrame(ctx, conn, frame)
}
