import { describe, expect, it } from 'vitest';
import {
  createMessageWebSocketClient,
  type WebSocketAck,
  type WebSocketFactory,
  type WebSocketLike,
  type WebSocketServerEvent,
} from './websocketClient';
import { WS_BINARY_SUBPROTOCOL, decodeServerFrame, encodeClientFrame } from './wsProtocol';
import { ws } from './generated/ws/v1/ws_pb';

class BinaryFakeWebSocket implements WebSocketLike {
  onopen: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent<string | ArrayBuffer>) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;
  onclose: ((event: CloseEvent) => void) | null = null;
  readyState = 1;
  binaryType = '';
  readonly sent: (string | ArrayBuffer)[] = [];
  closed = false;

  constructor(
    readonly url: string,
    readonly protocols?: string[],
    readonly protocol = '',
  ) {}

  send(data: string | ArrayBuffer) {
    this.sent.push(data);
  }

  close() {
    this.readyState = 3;
    this.closed = true;
  }

  open() {
    this.readyState = 1;
    this.onopen?.(new Event('open'));
  }

  receive(data: ArrayBuffer) {
    this.onmessage?.({ data } as MessageEvent<ArrayBuffer>);
  }
}

function frameWith(events: ws.v1.IServerEvent[]): ArrayBuffer {
  const body = ws.v1.ServerFrame.encode(ws.v1.ServerFrame.create({ events })).finish();
  const frame = new Uint8Array(4 + body.length);
  new DataView(frame.buffer).setUint32(0, body.length, false);
  frame.set(body, 4);
  return frame.buffer;
}

function messageEvent(serverMsgId: string, seq: number): ws.v1.IServerEvent {
  return {
    messageReceived: {
      serverMsgId,
      clientMsgId: `cmid-${serverMsgId}`,
      conversationId: 'group:binary',
      seq,
      senderId: 'usr_sender',
      groupId: 'binary',
      chatType: 'group',
      contentType: 'text',
      content: `{"text":"${serverMsgId}"}`,
      sendTime: 1777464300000,
      createdAt: 1777464300000,
    },
  };
}

describe('ws binary protocol', () => {
  it('round-trips a send_message ClientFrame', () => {
    const buffer = encodeClientFrame({
      requestId: 'req-send-1',
      command: 'send_message',
      payload: {
        chatType: 'single',
        receiverId: '2002',
        clientMsgId: 'cmid-1',
        contentType: 'text',
        content: 'hello',
      },
    });

    expect(buffer).toBeInstanceOf(ArrayBuffer);
    const bytes = new Uint8Array(buffer);
    expect(new DataView(buffer).getUint32(0, false)).toBe(bytes.length - 4);

    const decoded = ws.v1.ClientFrame.decode(bytes.subarray(4));
    expect(decoded.requestId).toBe('req-send-1');
    expect(decoded.sendMessage?.chatType).toBe('single');
    expect(decoded.sendMessage?.receiverId).toBe('2002');
    expect(decoded.sendMessage?.content).toBe('hello');
  });

  it('round-trips int64 command fields as JS numbers', () => {
    const pull = encodeClientFrame({
      requestId: 'req-pull',
      command: 'pull_messages',
      payload: { conversationId: 'group:1', fromSeq: 1, toSeq: 2, limit: 50, order: 'asc' },
    });
    const decodedPull = ws.v1.ClientFrame.decode(new Uint8Array(pull).subarray(4));
    expect(decodedPull.pullMessages?.fromSeq).toBe(1);
    expect(decodedPull.pullMessages?.toSeq).toBe(2);
    expect(decodedPull.pullMessages?.limit).toBe(50);

    const markRead = encodeClientFrame({
      requestId: 'req-read',
      command: 'mark_conversation_read',
      payload: { conversationId: 'group:1', hasReadSeq: 1777464300000 },
    });
    const decodedRead = ws.v1.ClientFrame.decode(new Uint8Array(markRead).subarray(4));
    expect(decodedRead.markConversationRead?.hasReadSeq).toBe(1777464300000);
  });

  it('keeps unknown commands in RawCommand', () => {
    const buffer = encodeClientFrame({
      requestId: 'req-raw',
      command: 'future_command',
      payload: { answer: 42 },
    });
    const decoded = ws.v1.ClientFrame.decode(new Uint8Array(buffer).subarray(4));
    expect(decoded.raw?.command).toBe('future_command');
    expect(JSON.parse(decoded.raw?.payloadJson ?? '{}')).toEqual({ answer: 42 });
  });

  it('decodes a coalesced ServerFrame with repeated events in order', () => {
    const items = decodeServerFrame(
      frameWith([
        messageEvent('m1', 1),
        messageEvent('m2', 2),
        { heartbeatAck: { requestId: 'hb-1', connectionId: 'conn_1', userId: 'u1', serverTime: 123 } },
      ]),
    );

    expect(items.map((item) => item.kind)).toEqual(['event', 'event', 'ack']);
    const first = items[0];
    const second = items[1];
    if (first.kind !== 'event' || second.kind !== 'event') throw new Error('expected events');
    expect(first.event.type).toBe('message_received');
    expect((first.event.data as Record<string, unknown>).server_msg_id).toBe('m1');
    expect((first.event.data as Record<string, unknown>).seq).toBe(1);
    expect((second.event.data as Record<string, unknown>).server_msg_id).toBe('m2');
    expect((second.event.data as Record<string, unknown>).seq).toBe(2);

    const ack = items[2];
    if (ack.kind !== 'ack') throw new Error('expected ack');
    expect(ack.ack).toMatchObject({ requestId: 'hb-1', type: 'heartbeat', status: 'ok' });
  });

  it('dispatches every event of a coalesced frame and offers the subprotocol', () => {
    const sockets: BinaryFakeWebSocket[] = [];
    const events: WebSocketServerEvent[] = [];
    const acks: WebSocketAck[] = [];
    const factory: WebSocketFactory = (url, protocols) => {
      const socket = new BinaryFakeWebSocket(url, protocols, WS_BINARY_SUBPROTOCOL);
      sockets.push(socket);
      return socket;
    };
    const client = createMessageWebSocketClient({
      url: 'ws://127.0.0.1:8084/ws',
      webSocketFactory: factory,
      onEvent: (event) => events.push(event),
      onAck: (ack) => acks.push(ack),
    });

    client.connect();
    expect(sockets[0].protocols).toEqual([WS_BINARY_SUBPROTOCOL]);
    sockets[0].open();

    client.send({ requestId: 'req-hb', command: 'heartbeat', payload: {} });
    expect(sockets[0].sent).toHaveLength(1);
    expect(sockets[0].sent[0]).toBeInstanceOf(ArrayBuffer);
    const sentFrame = ws.v1.ClientFrame.decode(new Uint8Array(sockets[0].sent[0] as ArrayBuffer).subarray(4));
    expect(sentFrame.requestId).toBe('req-hb');
    expect(sentFrame.heartbeat).not.toBeNull();

    sockets[0].receive(
      frameWith([
        messageEvent('m1', 1),
        messageEvent('m2', 2),
        { heartbeatAck: { requestId: 'req-hb', connectionId: 'conn_1', userId: 'u1', serverTime: 123 } },
      ]),
    );

    expect(events.map((event) => event.type)).toEqual(['message_received', 'message_received']);
    expect((events[0].data as Record<string, unknown>).server_msg_id).toBe('m1');
    expect((events[1].data as Record<string, unknown>).server_msg_id).toBe('m2');
    expect(acks).toHaveLength(1);
    expect(acks[0]).toMatchObject({ requestId: 'req-hb', type: 'heartbeat', status: 'ok' });
  });

  it('falls back to JSON when the server does not select the subprotocol', () => {
    const sockets: BinaryFakeWebSocket[] = [];
    const factory: WebSocketFactory = (url, protocols) => {
      const socket = new BinaryFakeWebSocket(url, protocols, '');
      sockets.push(socket);
      return socket;
    };
    const client = createMessageWebSocketClient({
      url: 'ws://127.0.0.1:8084/ws',
      webSocketFactory: factory,
    });

    client.connect();
    expect(sockets[0].protocols).toEqual([WS_BINARY_SUBPROTOCOL]);
    sockets[0].open();

    client.send({ requestId: 'req-json', command: 'heartbeat', payload: {} });
    expect(typeof sockets[0].sent[0]).toBe('string');
    expect(JSON.parse(sockets[0].sent[0] as string)).toEqual({
      requestId: 'req-json',
      command: 'heartbeat',
      payload: {},
    });
  });

  it('does not offer the subprotocol when binary is disabled', () => {
    const sockets: BinaryFakeWebSocket[] = [];
    const factory: WebSocketFactory = (url, protocols) => {
      const socket = new BinaryFakeWebSocket(url, protocols, '');
      sockets.push(socket);
      return socket;
    };
    const client = createMessageWebSocketClient({
      url: 'ws://127.0.0.1:8084/ws',
      webSocketFactory: factory,
      binary: false,
    });

    client.connect();
    expect(sockets[0].protocols).toBeUndefined();
    client.close();
  });

  it('reports a malformed binary frame instead of throwing', () => {
    const sockets: BinaryFakeWebSocket[] = [];
    const malformed: string[] = [];
    const factory: WebSocketFactory = (url, protocols) => {
      const socket = new BinaryFakeWebSocket(url, protocols, WS_BINARY_SUBPROTOCOL);
      sockets.push(socket);
      return socket;
    };
    const client = createMessageWebSocketClient({
      url: 'ws://127.0.0.1:8084/ws',
      webSocketFactory: factory,
      onMalformedMessage: (message) => malformed.push(message),
    });

    client.connect();
    sockets[0].open();
    sockets[0].receive(new ArrayBuffer(2));

    expect(malformed).toHaveLength(1);
    expect(malformed[0]).toContain('shorter than');
  });
});
