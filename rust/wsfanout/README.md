# wsfanout — Rust WebSocket fanout + command proxy

Prototype for comparing the Go gateway's WebSocket surface with a purpose-built
Rust service. Phase 1 covered downlink fanout; **Phase A adds the client command
proxy**, so a binary `agents-im.ws.v1` client can send `send_message`,
`pull_messages`, `get_conversation_seqs`, `mark_conversation_read` and
`heartbeat` directly to wsfanout, which forwards them to messages.

- Binary wire: `agents-im.ws.v1` subprotocol + `u32` big-endian length prefix +
  `ws.v1.ClientFrame` / `ws.v1.ServerFrame` (identical to the Go gateway).
- Push entry: `gateway.v1.GatewayService/BatchPushEvents` (and
  `BatchPushOneMsg` for compatibility).
- Command entry: `msg.v1.Msg` over a shared, lazily connected gRPC channel
  (`msg_rpc.addr`, 5s deadline).
- Auth: HS256 JWT (`JWT_ACCESS_SECRET`) + Redis active `jti` session, re-checked
  before every command frame.
- Fanout: `user_id -> connections`, one writer task per connection, 10 ms /
  128-event coalescing, bounded queue with disconnect-on-overflow.
- Command ACKs: separate priority lane, always ahead of queued fanout events;
  responses on one connection stay in request order.
- Rate limit: per-connection token bucket, default 20/s burst 40 (same as Go).
- Observability: Prometheus `/metrics`, structured tracing logs.
- Lifecycle: SIGTERM drains queued frames, closes connections, stops listeners.

Design and Phase 2 notes: [`docs/design-docs/rust-ws-fanout.md`](../../docs/design-docs/rust-ws-fanout.md).

## Build and test

```bash
cd rust/wsfanout
cargo build --release
cargo test
cargo clippy --all-targets -- -D warnings
```

`protoc` is required at build time (`brew install protobuf` /
`apt-get install protobuf-compiler`). The two proto files are vendored under
`proto/` from `agents_im_protocol` v0.5.0 so the build does not need the Go
module or a git dependency.

## Run locally

```bash
cd rust/wsfanout
WSFANOUT_JWT_SECRET=dev-auth-secret-change-me \
  cargo run --release -- -f etc/wsfanout.toml
```

Endpoints on `127.0.0.1:8085`:

| Path | Purpose |
| --- | --- |
| `/ws?token=<JWT>` | WebSocket upgrade; requires `Sec-WebSocket-Protocol: agents-im.ws.v1` |
| `/metrics` | Prometheus text exposition |
| `/healthz` | liveness |
| `/readyz` | readiness (503 while draining) |

The gRPC push listener is `127.0.0.1:9102`. A client can connect with only the
subprotocol and token; it does not need to send any command to receive pushes.

If Redis is not running locally, startup logs a warning and the `jti` check
fails open (configurable with `auth.redis_fail_open`). A reachable Redis with a
missing or mismatched active session still rejects the connection.

## Configuration

`etc/wsfanout.toml` documents every field. Environment variables override the
file (and the file can be omitted entirely):

| Environment | Default | Meaning |
| --- | --- | --- |
| `WSFANOUT_LISTEN` | `0.0.0.0:8085` | WS + HTTP listener |
| `WSFANOUT_GRPC_LISTEN` | `0.0.0.0:9102` | push gRPC listener |
| `WSFANOUT_JWT_SECRET` / `JWT_ACCESS_SECRET` | dev default | HS256 secret shared with Go |
| `WSFANOUT_REDIS_ADDR` / `REDIS_ADDR` | `127.0.0.1:6379` | Redis |
| `WSFANOUT_REDIS_PASSWORD` / `REDIS_PASSWORD` | empty | Redis password |
| `WSFANOUT_REDIS_DB` / `REDIS_DB` | `0` | Redis DB |
| `WSFANOUT_COALESCE_WINDOW_MS` | `10` | coalescing window |
| `WSFANOUT_MAX_EVENTS_PER_FRAME` | `128` | events per binary frame |
| `WSFANOUT_QUEUE_CAPACITY` | `4096` | per-connection event queue |
| `WSFANOUT_OVERFLOW_POLICY` | `disconnect` | `disconnect` or `drop` |
| `WSFANOUT_MSG_RPC_ADDR` | `messages.agents-im.svc.cluster.local:9098` | messages endpoint |
| `WSFANOUT_MSG_RPC_TIMEOUT_MS` | `5000` | per-command gRPC deadline |
| `WSFANOUT_COMMAND_RATE_LIMIT_PER_SECOND` | `20` | per-connection command QPS (`0` disables) |
| `WSFANOUT_COMMAND_RATE_LIMIT_BURST` | `40` | per-connection burst |
| `WSFANOUT_INSTANCE_ID` | pod `HOSTNAME` | `HeartbeatAck.instance_id` |
| `WSFANOUT_REDIS_FAIL_OPEN` | `true` | allow when Redis is unreachable |
| `WSFANOUT_PING_INTERVAL_SECONDS` | `30` | server ping interval |
| `WSFANOUT_HEARTBEAT_TIMEOUT_SECONDS` | `75` | pong deadline |
| `WSFANOUT_LOG_FORMAT` | text | `json` for structured logs |
| `RUST_LOG` | `info` | tracing filter |

## Client commands (Phase A)

A binary `ws.v1.ClientFrame` is mapped to messages and answered with a
`ws.v1.ServerEvent`:

| Client command | messages | ACK event |
| --- | --- | --- |
| `heartbeat` | none (local) | `heartbeat_ack` |
| `send_message` | `SendMessage` | `command_ack.send_message` |
| `pull_messages` | `PullMessages` | `command_ack.pull_messages` |
| `get_conversation_seqs` | `GetConversationsSeqState` | `command_ack.get_conversation_seqs` |
| `mark_conversation_read` | `MarkConversationAsRead` | `command_ack.mark_conversation_read` |

`sender_id` is always the JWT `user_id`; the client cannot spoof it. Command
errors use the Go gateway's frontend codes (`VALIDATION_ERROR`, `UNAUTHORIZED`,
`FORBIDDEN`, `NOT_FOUND`, `CONFLICT`, `RATE_LIMITED`, `INTERNAL`) inside
`command_ack.error`. Malformed frames produce a protocol-level
`ServerEvent.error` and keep the socket open. Text/JSON commands are not proxied
in Phase A.

## Benchmark client

`wsfanout-bench` opens N connections, pushes M events through
`BatchPushEvents`, and reports per-event latency and fanout throughput.

```bash
cargo run --release --bin wsfanout-bench -- \
  --connections 200 --users 200 --events 2000 --batch 16 \
  --jwt-secret dev-auth-secret-change-me \
  --ws-url ws://127.0.0.1:8085/ws \
  --grpc-url http://127.0.0.1:9102
```

If the server has Redis enabled, seed the active sessions first:

```bash
cargo run --release --bin wsfanout-bench -- \
  --connections 200 --users 200 --events 2000 \
  --jwt-secret "$JWT_ACCESS_SECRET" \
  --redis-url "redis://:$REDIS_PASSWORD@redis:6379/0"
```

The bench prints `received_events`, frame count, recipient statuses, p50/p95/p99
latency, and events/second, and exits non-zero if the expected delivery count is
not reached. Each event targets every bench user, so
`expected_events = events × connections`.

## Docker

Build from the repository root:

```bash
docker build -f rust/wsfanout/Dockerfile -t agents-im/wsfanout:dev .
docker run --rm -p 8085:8085 -p 9102:9102 \
  -e WSFANOUT_JWT_SECRET=dev-auth-secret-change-me \
  agents-im/wsfanout:dev
```

The runtime image is `gcr.io/distroless/cc-debian12:nonroot` (no shell,
non-root).

## Limitations

- **Binary commands only.** Text/JSON command envelopes are ignored; `RawCommand`
  is rejected as unsupported.
- **No presence/routing/offline push.** Only local connections are fanned out.
- **No cross-instance fanout.** One replica owns its own registry.
- **No TLS/origin policy.** Put it behind the cluster network; the Go gateway
  remains the public edge.
- **Multiple connections per user are all fanned out.** The Go gateway currently
  replaces an earlier connection on register.
- **No HTTP BFF routes.** History/read APIs still use the Go HTTP surface.

See the design doc for the full list and Phase B rollout options.
