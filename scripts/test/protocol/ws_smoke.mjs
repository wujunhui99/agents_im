#!/usr/bin/env node
// L3 WebSocket protocol smoke against a running msg-gateway.
//
// Connects to /ws with the query-token form (AllowedOrigins/AllowQueryToken are
// enabled in the repository configs), sends one heartbeat command and requires
// the JSON ACK envelope: requestId + status=ok + type=heartbeat + data.user_id.
//
// Environment:
//   WS_URL      e.g. ws://127.0.0.1:8084/ws
//   WEB_TOKEN   the same QA user JWT used by the REST checks
//
// Skips (exit 77) when WS_URL/WEB_TOKEN are missing or the Node runtime has no
// global WebSocket. A configured endpoint that rejects the connection FAILs.

const wsUrlRaw = (process.env.WS_URL || "").trim();
const token = (process.env.WEB_TOKEN || "").trim();
const timeoutMs = Number.isFinite(Number(process.env.WS_TIMEOUT_MS))
  ? Number(process.env.WS_TIMEOUT_MS)
  : 10000;

function skip(check, reason) {
  console.log(`CHECK SKIP ws.${check}`);
  console.log(`SKIP: ${reason}`);
  process.exit(77);
}

function fail(check, detail) {
  console.log(`CHECK FAIL ws.${check} — ${detail}`);
  process.exit(1);
}

function pass(check) {
  console.log(`CHECK PASS ws.${check}`);
  process.exit(0);
}

if (!wsUrlRaw) {
  skip(
    "endpoint",
    "WS_URL is not set — point it at a running msg-gateway (e.g. ws://127.0.0.1:8084/ws after `make backend-start`)",
  );
}
if (!token) {
  skip(
    "token",
    "WEB_TOKEN is not set — the WebSocket handshake needs a QA user JWT; obtain one from POST /auth/login/email-code + /auth/login/with-email-code and export WEB_TOKEN",
  );
}
if (typeof WebSocket !== "function") {
  skip(
    "runtime",
    `Node.js ${process.version} has no global WebSocket — use Node 22+ or run the browser harnesses under tests/e2e/`,
  );
}

let url;
try {
  url = new URL(wsUrlRaw);
} catch {
  fail("endpoint", "WS_URL is not a valid URL");
}
if (url.protocol !== "ws:" && url.protocol !== "wss:") {
  fail("endpoint", `WS_URL must be ws:// or wss://, got ${url.protocol}`);
}

const displayUrl = `${url.protocol}//${url.host}${url.pathname}`;
url.searchParams.set("token", token);

const requestId = `smoke-${Date.now()}`;
let finished = false;

function finish(check, detail, code) {
  if (finished) {
    return;
  }
  finished = true;
  if (code === 0) {
    pass(check);
  } else {
    fail(check, detail);
  }
}

const timer = setTimeout(() => {
  finish("heartbeat", `no heartbeat ACK within ${timeoutMs}ms from ${displayUrl}`, 1);
}, timeoutMs);

let socket;
try {
  socket = new WebSocket(url.toString());
} catch (error) {
  finish("connect", `cannot open ${displayUrl}: ${error && error.message ? error.message : error}`, 1);
}

socket.addEventListener("open", () => {
  socket.send(
    JSON.stringify({
      requestId,
      type: "heartbeat",
      command: "heartbeat",
      payload: {},
    }),
  );
});

socket.addEventListener("message", (event) => {
  let frame;
  try {
    frame = JSON.parse(typeof event.data === "string" ? event.data : String(event.data));
  } catch {
    return;
  }
  if (!frame || (frame.requestId || frame.request_id) !== requestId) {
    return;
  }
  if (frame.status !== "ok") {
    finish("heartbeat", `status=${frame.status} error=${JSON.stringify(frame.error)}`, 1);
    return;
  }
  const type = frame.type || frame.command;
  if (type !== "heartbeat") {
    finish("heartbeat", `unexpected response type ${JSON.stringify(type)}`, 1);
    return;
  }
  const data = frame.data || frame.payload || {};
  if (!data.user_id) {
    finish("heartbeat", "heartbeat ACK has no data.user_id", 1);
    return;
  }
  clearTimeout(timer);
  finish("heartbeat", "", 0);
});

socket.addEventListener("error", () => {
  finish(
    "connect",
    `WebSocket error while connecting to ${displayUrl} (check GATEWAY_WS_ALLOW_QUERY_TOKEN=1 and the AllowedOrigins config)`,
    1,
  );
});

socket.addEventListener("close", (event) => {
  if (finished) {
    return;
  }
  finish("connect", `socket closed before the heartbeat ACK (code=${event.code})`, 1);
});
