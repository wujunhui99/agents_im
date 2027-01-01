import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  createMessageWebSocketClient,
  type WebSocketAck,
  type WebSocketFactory,
  type WebSocketLike,
} from './websocketClient';

class FakeWebSocket implements WebSocketLike {
  onopen: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent<string | ArrayBuffer>) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;
  onclose: ((event: CloseEvent) => void) | null = null;
  readyState = 1;
  readonly sent: string[] = [];
  closed = false;

  constructor(readonly url: string) {}

  send(data: string | ArrayBuffer) {
    if (typeof data !== 'string') {
      throw new Error('JSON test socket received a binary frame');
    }
    this.sent.push(data);
  }

  close() {
    this.readyState = 3;
    this.closed = true;
  }

  emitClose(code: number, reason: string) {
    this.readyState = 3;
    this.closed = true;
    this.onclose?.({ code, reason } as CloseEvent);
  }

  emitMessage(payload: unknown) {
    this.onmessage?.({ data: JSON.stringify(payload) } as MessageEvent<string>);
  }
}

describe('message WebSocket client', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('uses token query fallback, sends command envelopes, and parses ACK envelopes', () => {
    const sockets: FakeWebSocket[] = [];
    const acks: WebSocketAck[] = [];
    const webSocketFactory: WebSocketFactory = (url) => {
      const socket = new FakeWebSocket(url);
      sockets.push(socket);
      return socket;
    };
    const client = createMessageWebSocketClient({
      url: 'ws://127.0.0.1:8084/ws',
      token: '***',
      webSocketFactory,
      onAck: (ack) => acks.push(ack),
    });

    client.connect();
    expect(sockets).toHaveLength(1);
    expect(sockets[0].url).toBe('ws://127.0.0.1:8084/ws?token=***');

    client.send({
      requestId: 'req-send-1',
      command: 'send_message',
      payload: {
        chatType: 'single',
        receiverId: '2002',
        clientMsgId: 'web-uuid-003',
        contentType: 'text',
        content: 'hello over websocket',
      },
    });

    expect(JSON.parse(sockets[0].sent[0])).toEqual({
      requestId: 'req-send-1',
      command: 'send_message',
      payload: {
        chatType: 'single',
        receiverId: '2002',
        clientMsgId: 'web-uuid-003',
        contentType: 'text',
        content: 'hello over websocket',
      },
    });

    sockets[0].emitMessage({
      request_id: 'req-send-1',
      type: 'send_message',
      status: 'ok',
      data: {
        server_msg_id: 'msg_000001',
      },
    });

    expect(acks).toEqual([
      {
        requestId: 'req-send-1',
        type: 'send_message',
        status: 'ok',
        data: {
          server_msg_id: 'msg_000001',
        },
      },
    ]);

    client.close();
    expect(sockets[0].closed).toBe(true);
  });

  it('notifies auth failure handlers for session replacement close codes and events', () => {
    const sockets: FakeWebSocket[] = [];
    const authFailures: unknown[] = [];
    const webSocketFactory: WebSocketFactory = (url) => {
      const socket = new FakeWebSocket(url);
      sockets.push(socket);
      return socket;
    };
    const client = createMessageWebSocketClient({
      url: 'ws://127.0.0.1:8084/ws',
      token: '***',
      webSocketFactory,
      onAuthFailure: (failure) => authFailures.push(failure),
    });

    client.connect();
    sockets[0].emitClose(4001, 'session replaced');

    expect(authFailures).toEqual([
      expect.objectContaining({
        source: 'close',
        code: 4001,
        reason: 'session replaced',
      }),
    ]);

    client.connect();
    sockets[1].emitMessage({
      type: 'session_replaced',
      data: {
        message: 'session replaced',
      },
    });

    expect(authFailures).toEqual([
      expect.objectContaining({ source: 'close', code: 4001 }),
      expect.objectContaining({
        source: 'event',
        type: 'session_replaced',
      }),
    ]);
  });

  it('does not report a consumer-initiated close as a connection loss', () => {
    const sockets: FakeWebSocket[] = [];
    const closes: number[] = [];
    const reconnects: number[] = [];
    const webSocketFactory: WebSocketFactory = (url) => {
      const socket = new FakeWebSocket(url);
      sockets.push(socket);
      return socket;
    };
    const client = createMessageWebSocketClient({
      url: 'ws://127.0.0.1:8084/ws',
      token: '***',
      webSocketFactory,
      onClose: (event) => closes.push(event.code),
      onReconnecting: (attempt) => reconnects.push(attempt),
    });

    client.connect();
    sockets[0].onopen?.(new Event('open'));
    client.close(1000, 'chat mode changed');
    // Browsers deliver the close event asynchronously after close().
    sockets[0].emitClose(1000, 'chat mode changed');
    vi.advanceTimersByTime(120000);

    expect(closes).toEqual([]);
    expect(reconnects).toEqual([]);
    expect(sockets).toHaveLength(1);
  });

  it('reports an unexpected server close and reconnects', () => {
    const sockets: FakeWebSocket[] = [];
    const closes: number[] = [];
    const reconnects: Array<[number, number]> = [];
    const webSocketFactory: WebSocketFactory = (url) => {
      const socket = new FakeWebSocket(url);
      sockets.push(socket);
      return socket;
    };
    const client = createMessageWebSocketClient({
      url: 'ws://127.0.0.1:8084/ws',
      token: '***',
      webSocketFactory,
      onClose: (event) => closes.push(event.code),
      onReconnecting: (attempt, delayMs) => reconnects.push([attempt, delayMs]),
    });

    client.connect();
    sockets[0].onopen?.(new Event('open'));
    sockets[0].emitClose(1006, 'network lost');

    expect(closes).toEqual([1006]);
    expect(reconnects).toEqual([[1, 1000]]);
    vi.advanceTimersByTime(1000);
    expect(sockets).toHaveLength(2);
  });

  it('sends heartbeat commands and closes when heartbeat ACK is missed', () => {
    const sockets: FakeWebSocket[] = [];
    const heartbeatTimeouts: string[] = [];
    const webSocketFactory: WebSocketFactory = (url) => {
      const socket = new FakeWebSocket(url);
      sockets.push(socket);
      return socket;
    };
    const requestIds = ['heartbeat-1', 'heartbeat-2'];
    const client = createMessageWebSocketClient({
      url: 'ws://127.0.0.1:8084/ws',
      token: '***',
      webSocketFactory,
      heartbeatIntervalMs: 1000,
      heartbeatAckTimeoutMs: 500,
      requestIdFactory: () => requestIds.shift() ?? 'heartbeat-extra',
      onHeartbeatTimeout: (requestId) => heartbeatTimeouts.push(requestId),
    });

    client.connect();
    sockets[0].onopen?.(new Event('open'));

    vi.advanceTimersByTime(1000);
    expect(JSON.parse(sockets[0].sent[0])).toEqual({
      requestId: 'heartbeat-1',
      command: 'heartbeat',
      payload: {},
    });

    sockets[0].emitMessage({
      requestId: 'heartbeat-1',
      type: 'heartbeat',
      status: 'ok',
      data: {
        connection_id: 'conn_test',
      },
    });
    vi.advanceTimersByTime(500);
    expect(sockets[0].closed).toBe(false);

    vi.advanceTimersByTime(500);
    expect(JSON.parse(sockets[0].sent[1])).toEqual({
      requestId: 'heartbeat-2',
      command: 'heartbeat',
      payload: {},
    });

    vi.advanceTimersByTime(499);
    expect(sockets[0].closed).toBe(false);
    vi.advanceTimersByTime(1);

    expect(sockets[0].closed).toBe(true);
    expect(heartbeatTimeouts).toEqual(['heartbeat-2']);
  });
});
