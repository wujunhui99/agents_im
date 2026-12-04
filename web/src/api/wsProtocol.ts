// WebSocket binary wire format (issue #704 P2): protobuf frames over a 4-byte
// big-endian length prefix. Generated bindings live in ./generated/ws/v1 and are
// produced by ../../scripts/gen-ws-protocol.sh; do not edit them by hand.
import * as $protobuf from 'protobufjs/minimal';
import { ws } from './generated/ws/v1/ws_pb';

// int64 fields (seq, send_time, ...) fit comfortably in JS numbers, and the
// JSON wire exposed them as numbers. This is protobufjs' documented opt-out
// from Long: clear util.Long and reconfigure, so decode returns numbers.
($protobuf.util as { Long?: unknown }).Long = undefined;
$protobuf.configure();

export const WS_BINARY_SUBPROTOCOL = 'agents-im.ws.v1';

const FRAME_HEADER_BYTES = 4;
/** Must match maxBinaryFrameBytes on the gateway (1 MiB). */
export const WS_BINARY_MAX_FRAME_BYTES = 1 << 20;

export type WebSocketAckStatus = 'ok' | 'error';

export type WebSocketAck = {
  requestId: string;
  type: string;
  status: WebSocketAckStatus;
  data?: unknown;
  error?: {
    code: string;
    message: string;
  };
};

export type WebSocketServerEvent = {
  type: string;
  data?: unknown;
};

export type WebSocketProtocolError = {
  requestId: string;
  traceId: string;
  code: string;
  message: string;
};

export type WebSocketCommandEnvelope<Payload extends object = Record<string, unknown>> = {
  requestId: string;
  command: string;
  payload: Payload;
};

export type DecodedServerItem =
  | { kind: 'ack'; ack: WebSocketAck }
  | { kind: 'event'; event: WebSocketServerEvent }
  | { kind: 'protocol_error'; error: WebSocketProtocolError };

/**
 * Encodes one command envelope as a length-prefixed ws.v1.ClientFrame.
 *
 * Known commands map onto the ClientFrame oneof with the same field names as
 * the legacy JSON payload; anything else travels through RawCommand so a newer
 * command does not need a protocol bump to be sent.
 */
export function encodeClientFrame<Payload extends object>(envelope: WebSocketCommandEnvelope<Payload>): ArrayBuffer {
  const payload = (envelope.payload ?? {}) as Record<string, unknown>;
  const frame = ws.v1.ClientFrame.create({ requestId: envelope.requestId });

  switch (envelope.command) {
    case 'heartbeat':
      frame.heartbeat = ws.v1.Heartbeat.create({});
      break;
    case 'send_message':
      frame.sendMessage = ws.v1.SendMessageCommand.create({
        chatType: readString(payload, 'chatType', 'chat_type'),
        receiverId: readString(payload, 'receiverId', 'receiver_id'),
        groupId: readString(payload, 'groupId', 'group_id'),
        clientMsgId: readString(payload, 'clientMsgId', 'client_msg_id'),
        contentType: readString(payload, 'contentType', 'content_type'),
        content: readString(payload, 'content'),
      });
      break;
    case 'pull_messages':
      frame.pullMessages = ws.v1.PullMessagesCommand.create({
        conversationId: readString(payload, 'conversationId', 'conversation_id'),
        fromSeq: readNumber(payload, 'fromSeq', 'from_seq'),
        toSeq: readNumber(payload, 'toSeq', 'to_seq'),
        limit: readNumber(payload, 'limit'),
        order: readString(payload, 'order'),
      });
      break;
    case 'get_conversation_seqs':
      frame.getConversationSeqs = ws.v1.GetConversationSeqsCommand.create({
        conversationIds: readStringArray(payload, 'conversationIds', 'conversation_ids'),
      });
      break;
    case 'mark_conversation_read':
      frame.markConversationRead = ws.v1.MarkConversationReadCommand.create({
        conversationId: readString(payload, 'conversationId', 'conversation_id'),
        hasReadSeq: readNumber(payload, 'hasReadSeq', 'has_read_seq'),
      });
      break;
    default:
      frame.raw = ws.v1.RawCommand.create({
        command: envelope.command,
        payloadJson: JSON.stringify(payload),
      });
      break;
  }

  const body = ws.v1.ClientFrame.encode(frame).finish();
  const out = new Uint8Array(FRAME_HEADER_BYTES + body.length);
  new DataView(out.buffer).setUint32(0, body.length, false);
  out.set(body, FRAME_HEADER_BYTES);
  return out.buffer;
}

/**
 * Decodes one length-prefixed ws.v1.ServerFrame into its ordered items. A frame
 * may carry several events (the gateway coalesces a flush window); the returned
 * array preserves their server order.
 */
export function decodeServerFrame(data: ArrayBuffer | Uint8Array): DecodedServerItem[] {
  const bytes = data instanceof Uint8Array ? data : new Uint8Array(data);
  if (bytes.length < FRAME_HEADER_BYTES) {
    throw new Error(`binary websocket frame is shorter than ${FRAME_HEADER_BYTES} bytes`);
  }
  const size = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength).getUint32(0, false);
  if (size === 0 || size > WS_BINARY_MAX_FRAME_BYTES || size !== bytes.length - FRAME_HEADER_BYTES) {
    throw new Error(`binary websocket frame length mismatch: prefix=${size} payload=${bytes.length - FRAME_HEADER_BYTES}`);
  }

  const frame = ws.v1.ServerFrame.decode(bytes.subarray(FRAME_HEADER_BYTES));
  const items: DecodedServerItem[] = [];
  for (const event of frame.events as ws.v1.ServerEvent[]) {
    const item = decodeServerEvent(event);
    if (item) items.push(item);
  }
  return items;
}

function decodeServerEvent(event: ws.v1.ServerEvent): DecodedServerItem | null {
  if (event.messageReceived) {
    return { kind: 'event', event: { type: 'message_received', data: deliveryMessageData(event.messageReceived as ws.v1.Message) } };
  }
  if (event.messageDelivered) {
    return { kind: 'event', event: { type: 'message_delivered', data: deliveryMessageData(event.messageDelivered as ws.v1.Message) } };
  }
  if (event.heartbeatAck) {
    const ack = event.heartbeatAck as ws.v1.HeartbeatAck;
    return {
      kind: 'ack',
      ack: {
        requestId: ack.requestId,
        type: 'heartbeat',
        status: 'ok',
        data: {
          connection_id: ack.connectionId,
          user_id: ack.userId,
          instance_id: ack.instanceId,
          server_time: ack.serverTime,
        },
      },
    };
  }
  if (event.commandAck) {
    return { kind: 'ack', ack: commandAckData(event.commandAck) };
  }
  if (event.error) {
    const protocolError = event.error as ws.v1.ErrorEvent;
    return {
      kind: 'protocol_error',
      error: {
        requestId: protocolError.requestId,
        traceId: protocolError.traceId,
        code: protocolError.code,
        message: protocolError.message,
      },
    };
  }
  if (event.raw) {
    const raw = event.raw as ws.v1.RawEvent;
    const data = parseJson(raw.dataJson);
    return { kind: 'event', event: { type: raw.type, data: data ?? {} } };
  }
  return null;
}

function commandAckData(ack: ws.v1.ICommandAck): WebSocketAck {
  const value = ack as ws.v1.CommandAck;
  const normalized: WebSocketAck = {
    requestId: value.requestId,
    type: value.command,
    status: value.status === 'error' ? 'error' : 'ok',
  };
  if (value.error) {
    const error = value.error as ws.v1.CommandError;
    normalized.error = { code: error.code, message: error.message };
  }

  const data = commandResultData(value);
  if (data !== undefined) {
    normalized.data = data;
  }
  return normalized;
}

function commandResultData(ack: ws.v1.ICommandAck): unknown {
  const value = ack as ws.v1.CommandAck;
  if (value.sendMessage) {
    const result = value.sendMessage as ws.v1.SendMessageAck;
    return {
      message: messageSnapshotData(result.message as ws.v1.Message | null),
      deduplicated: result.deduplicated,
    };
  }
  if (value.pullMessages) {
    const result = value.pullMessages as ws.v1.PullMessagesAck;
    return {
      messages: (result.messages as ws.v1.Message[]).map((message) => messageSnapshotData(message)),
      isEnd: result.isEnd,
      nextSeq: result.nextSeq,
    };
  }
  if (value.getConversationSeqs) {
    const result = value.getConversationSeqs as ws.v1.GetConversationSeqsAck;
    return {
      states: (result.states as ws.v1.ConversationSeqState[]).map((state) => ({
        conversationId: state.conversationId,
        maxSeq: state.maxSeq,
        hasReadSeq: state.hasReadSeq,
        unreadCount: state.unreadCount,
        maxSeqTime: state.maxSeqTime,
        lastMessage: state.lastMessage ? messageSnapshotData(state.lastMessage as ws.v1.Message) : undefined,
      })),
    };
  }
  if (value.markConversationRead) {
    const result = value.markConversationRead as ws.v1.MarkConversationReadAck;
    return {
      conversationId: result.conversationId,
      hasReadSeq: result.hasReadSeq,
      maxSeq: result.maxSeq,
      unreadCount: result.unreadCount,
      updated: result.updated,
    };
  }
  if (value.dataJson) {
    return parseJson(value.dataJson) ?? undefined;
  }
  return undefined;
}

/**
 * Message payload for a live delivery event. Keys deliberately stay snake_case:
 * the JSON wire path marshals delivery.Message with those tags, and
 * webSocketEventToServerMessage accepts either form.
 */
function deliveryMessageData(message: ws.v1.Message): Record<string, unknown> {
  const data: Record<string, unknown> = {
    server_msg_id: message.serverMsgId,
    client_msg_id: message.clientMsgId,
    conversation_id: message.conversationId,
    seq: message.seq,
    sender_id: message.senderId,
    receiver_id: message.receiverId,
    group_id: message.groupId,
    chat_type: message.chatType,
    content_type: message.contentType,
    content: message.content,
    message_origin: message.messageOrigin,
    agent_account_id: message.agentAccountId,
    trigger_server_msg_id: message.triggerServerMsgId,
    agent_run_id: message.agentRunId,
    allow_recursive_trigger: message.allowRecursiveTrigger,
    send_time: message.sendTime,
    created_at: message.createdAt,
    trace_id: message.traceId,
    request_id: message.requestId,
    traceparent: message.traceparent,
    tracestate: message.tracestate,
  };
  const metadata = parseJson(message.contentMetadataJson);
  if (metadata !== undefined) {
    data.content_metadata = metadata;
  }
  return data;
}

/** Ack payload keys stay camelCase, matching the gateway's JSON ACK contract. */
function messageSnapshotData(message: ws.v1.Message | null | undefined): Record<string, unknown> | undefined {
  if (!message) return undefined;
  return {
    serverMsgId: message.serverMsgId,
    clientMsgId: message.clientMsgId,
    conversationId: message.conversationId,
    seq: message.seq,
    senderId: message.senderId,
    receiverId: message.receiverId,
    groupId: message.groupId,
    chatType: message.chatType,
    contentType: message.contentType,
    content: message.content,
    messageOrigin: message.messageOrigin,
    agentAccountId: message.agentAccountId,
    triggerServerMsgId: message.triggerServerMsgId,
    agentRunId: message.agentRunId,
    allowRecursiveTrigger: message.allowRecursiveTrigger,
    sendTime: message.sendTime,
    createdAt: message.createdAt,
  };
}

function parseJson(value: string): unknown {
  if (!value) return undefined;
  try {
    return JSON.parse(value) as unknown;
  } catch {
    return undefined;
  }
}

function readString(payload: Record<string, unknown>, ...keys: string[]): string {
  for (const key of keys) {
    const value = payload[key];
    if (typeof value === 'string') return value;
  }
  return '';
}

function readNumber(payload: Record<string, unknown>, ...keys: string[]): number {
  for (const key of keys) {
    const value = payload[key];
    if (typeof value === 'number' && Number.isFinite(value)) return value;
  }
  return 0;
}

function readStringArray(payload: Record<string, unknown>, ...keys: string[]): string[] {
  for (const key of keys) {
    const value = payload[key];
    if (Array.isArray(value)) {
      return value.filter((item): item is string => typeof item === 'string');
    }
  }
  return [];
}
