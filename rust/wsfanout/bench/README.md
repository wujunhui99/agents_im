# wsfanout bench

The benchmark client is a Rust binary in the same crate:
[`src/bin/wsfanout-bench.rs`](../src/bin/wsfanout-bench.rs).

It opens N authenticated WebSocket connections, pushes M `message_received`
events through `gateway.v1.GatewayService/BatchPushEvents` (each event targets
all bench users), decodes the binary `ws.v1.ServerFrame` on every connection,
and reports per-event end-to-end latency, frame counts, recipient statuses and
fanout throughput.

## Local run

```bash
cd rust/wsfanout
cargo build --release
./target/release/wsfanout -f etc/wsfanout.toml &
./target/release/wsfanout-bench \
  --connections 100 --users 100 --events 1000 --batch 16 \
  --jwt-secret dev-auth-secret-change-me \
  --ws-url ws://127.0.0.1:8085/ws \
  --grpc-url http://127.0.0.1:9102
```

If the server has Redis enabled, seed the same active jti sessions the Go
gateway would have:

```bash
./target/release/wsfanout-bench \
  --connections 200 --users 200 --events 2000 \
  --jwt-secret "$JWT_ACCESS_SECRET" \
  --redis-url "redis://:$REDIS_PASSWORD@redis:6379/0"
```

`--redis-url` writes `HSET user_active_sessions:{user} {device} {jti}` and
`EXPIRE 3600` before connecting. `--redis-key-prefix` overrides the hash prefix.

## Notes

- Expected deliveries are `events × connections` because every event targets
  every bench user. With `--users < --connections`, several connections share a
  user and each receives every event.
- The server coalesces bursts for up to 10 ms and caps a frame at 128 events, so
  frame count is typically lower than event count.
- A slow/dead connection can overflow its 4096-event queue; the server then
  disconnects it and the bench exits non-zero because the expected count is not
  reached.
- This client is for controlled test environments. Do not run it against the
  production entry point; the lead owns cluster-level load tests.
