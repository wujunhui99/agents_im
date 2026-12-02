//! HTTP + WebSocket edge: `/ws`, `/metrics`, `/healthz`, `/readyz`.
//!
//! One writer task per connection owns the sink. It coalesces queued events into
//! one length-prefixed `ws.v1.ServerFrame`:
//!
//! - a single event is written immediately (no extra window wait);
//! - a burst is merged for at most `coalesce_window_ms` or 128 events;
//! - a frame over 1 MiB is split into ordered sub-frames;
//! - a slow consumer overflows its bounded queue and is disconnected.

use std::collections::HashMap;
use std::sync::atomic::Ordering;
use std::sync::Arc;
use std::time::Duration;

use axum::extract::ws::{CloseFrame, Message, WebSocket, WebSocketUpgrade};
use axum::extract::{Query, State};
use axum::http::{header, HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use axum::routing::get;
use axum::Router;
use bytes::Bytes;
use futures_util::stream::{SplitSink, SplitStream};
use futures_util::{SinkExt, StreamExt};
use tokio::sync::mpsc;
use tokio::time::Instant;

use crate::auth::AuthContext;
use crate::commands::{self, CommandContext};
use crate::config::Config;
use crate::metrics::Metrics;
use crate::protocol::{self, ws, ProtocolError};
use crate::registry::{Connection, ConnectionChannels, Control, NewConnection};
use crate::server::AppState;

const CLOSE_GOING_AWAY: u16 = 1001;
const CLOSE_POLICY_VIOLATION: u16 = 1008;
const CLOSE_SESSION_INVALID: u16 = 4002;
const CLOSE_TOO_MANY_CONNECTIONS: u16 = 4003;

pub fn router(state: AppState) -> Router {
    Router::new()
        .route("/ws", get(ws_handler))
        .route("/metrics", get(metrics_handler))
        .route("/healthz", get(healthz))
        .route("/readyz", get(readyz))
        .with_state(state)
}

async fn healthz() -> &'static str {
    "ok"
}

async fn readyz(State(state): State<AppState>) -> Response {
    if state.shutting_down.load(Ordering::Acquire) {
        (StatusCode::SERVICE_UNAVAILABLE, "draining").into_response()
    } else {
        (StatusCode::OK, "ready").into_response()
    }
}

async fn metrics_handler(State(state): State<AppState>) -> Response {
    if !state.config.metrics.enabled {
        return StatusCode::NOT_FOUND.into_response();
    }
    match state.metrics.render() {
        Ok(body) => (
            [(
                header::CONTENT_TYPE,
                "text/plain; version=0.0.4; charset=utf-8",
            )],
            body,
        )
            .into_response(),
        Err(error) => {
            tracing::error!(error = %error, "render metrics failed");
            StatusCode::INTERNAL_SERVER_ERROR.into_response()
        }
    }
}

async fn ws_handler(
    State(state): State<AppState>,
    Query(params): Query<HashMap<String, String>>,
    headers: HeaderMap,
    ws: WebSocketUpgrade,
) -> Response {
    if !offers_binary_subprotocol(&headers) {
        state.metrics.record_auth("missing_subprotocol");
        return (
            StatusCode::BAD_REQUEST,
            "missing Sec-WebSocket-Protocol: agents-im.ws.v1",
        )
            .into_response();
    }

    let token = params
        .get("token")
        .map(|value| value.trim().to_owned())
        .filter(|value| !value.is_empty())
        .or_else(|| bearer_token(&headers));
    let Some(token) = token else {
        state.metrics.record_auth("missing_token");
        return (StatusCode::UNAUTHORIZED, "token is required").into_response();
    };

    let auth = match state.auth.authenticate(&token).await {
        Ok(auth) => auth,
        Err(error) => {
            return (StatusCode::UNAUTHORIZED, error.to_string()).into_response();
        }
    };

    let remote_addr = forwarded_for(&headers);
    ws.protocols([protocol::SUBPROTOCOL])
        .max_frame_size(state.config.server.max_frame_bytes)
        .max_message_size(state.config.server.max_frame_bytes)
        .on_upgrade(move |socket| handle_socket(socket, state, auth, remote_addr))
}

async fn handle_socket(socket: WebSocket, state: AppState, auth: AuthContext, remote_addr: String) {
    let connection_id = uuid::Uuid::new_v4().to_string();
    let (connection, channels) = Connection::new(NewConnection {
        id: connection_id.clone(),
        user_id: auth.user_id.clone(),
        device: auth.device.clone(),
        jti: auth.jti.clone(),
        remote_addr: remote_addr.clone(),
        queue_capacity: state.config.fanout.queue_capacity,
        command_rate_limit_per_second: state.config.commands.rate_limit_per_second,
        command_rate_limit_burst: state.config.commands.rate_limit_burst,
    });

    if let Err(error) = state.registry.register(connection.clone()) {
        let (mut sink, _stream) = socket.split();
        send_close(
            &mut sink,
            CLOSE_TOO_MANY_CONNECTIONS,
            &error.to_string(),
            state.config.write_timeout(),
        )
        .await;
        tracing::warn!(user_id = %auth.user_id, error = %error, "connection rejected");
        return;
    }

    tracing::info!(
        connection_id = %connection.id,
        user_id = %connection.user_id,
        device = %connection.device,
        remote_addr = %connection.remote_addr,
        "websocket connected"
    );

    let (sink, mut stream) = socket.split();
    let mut writer = tokio::spawn(writer_loop(
        sink,
        channels,
        state.clone(),
        connection.clone(),
    ));

    tokio::select! {
        _ = connection.cancel.cancelled() => {}
        result = &mut writer => {
            if let Err(error) = result {
                tracing::error!(connection_id = %connection.id, error = %error, "websocket writer task failed");
            }
        }
        _ = read_loop(&mut stream, &connection, &state) => {}
    }

    // The reader is done (client close, socket error, or a kick). A connection
    // that asked for an explicit close (invalid session) must let the writer
    // send that close code instead of cancelling it into a generic 1001.
    if !connection.is_closing() {
        connection.cancel.cancel();
    }
    if tokio::time::timeout(Duration::from_secs(2), &mut writer)
        .await
        .is_err()
    {
        writer.abort();
    }
    state.registry.unregister(&connection);
    connection.mark_done();
    tracing::info!(
        connection_id = %connection.id,
        user_id = %connection.user_id,
        duration_ms = connection.connected_at.elapsed().as_millis() as u64,
        "websocket disconnected"
    );
}

async fn read_loop(
    stream: &mut SplitStream<WebSocket>,
    connection: &Arc<Connection>,
    state: &AppState,
) {
    while let Some(message) = stream.next().await {
        match message {
            Ok(Message::Pong(_)) => connection.touch_pong(),
            Ok(Message::Ping(_)) => {
                state.metrics.record_frame("inbound", "ping", 0);
                connection.touch_pong();
            }
            Ok(Message::Binary(data)) => {
                state.metrics.record_frame("inbound", "pb", 1);
                state.metrics.record_event("inbound", "client_frame");

                // Re-check the Redis active session before every command, just
                // like the Go gateway's read loop. A revoked session closes the
                // socket with 4002 instead of serving more commands.
                if let Err(error) = state
                    .auth
                    .validate_session(&connection.user_id, &connection.device, &connection.jti)
                    .await
                {
                    tracing::info!(
                        connection_id = %connection.id,
                        user_id = %connection.user_id,
                        reason = error.metric_reason(),
                        error = %error,
                        "websocket session no longer active"
                    );
                    state.metrics.record_auth(error.metric_reason());
                    connection.request_close(CLOSE_SESSION_INVALID, "session invalid");
                    return;
                }

                let frame = match protocol::decode_client_frame(&data) {
                    Ok(frame) => frame,
                    Err(error) => {
                        tracing::debug!(
                            connection_id = %connection.id,
                            error = %error,
                            "invalid client frame"
                        );
                        // A malformed frame is a protocol error event, not a
                        // reason to tear the connection down (Go behaves the
                        // same way on the binary path).
                        if !connection.send_priority(Arc::new(commands::protocol_error_event(
                            "binary frame is invalid",
                        ))) {
                            return;
                        }
                        continue;
                    }
                };

                let context = CommandContext {
                    msg_rpc: state.msg_rpc.as_ref(),
                    metrics: state.metrics.as_ref(),
                    limiter: &connection.limiter,
                    connection_id: &connection.id,
                    user_id: &connection.user_id,
                    instance_id: &state.instance_id,
                };
                let event = commands::execute(&context, frame).await;
                if !connection.send_priority(Arc::new(event)) {
                    return;
                }
            }
            Ok(Message::Text(text)) => {
                state.metrics.record_frame("inbound", "text", 0);
                state.metrics.record_event("inbound", "client_text");
                tracing::debug!(
                    connection_id = %connection.id,
                    bytes = text.len(),
                    "ignoring text frame (Phase A commands are binary-only)"
                );
            }
            Ok(Message::Close(_)) => return,
            Err(error) => {
                tracing::debug!(
                    connection_id = %connection.id,
                    error = %error,
                    "websocket read failed"
                );
                return;
            }
        }
    }
}

async fn writer_loop(
    mut sink: SplitSink<WebSocket, Message>,
    channels: ConnectionChannels,
    state: AppState,
    connection: Arc<Connection>,
) {
    let ConnectionChannels {
        events: mut event_rx,
        priority: mut priority_rx,
        control: mut control_rx,
    } = channels;
    let config = state.config.clone();
    let metrics = state.metrics.clone();
    let mut ping = tokio::time::interval(config.ping_interval());
    ping.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Delay);
    ping.tick().await; // consume the immediate first tick
    let mut awaiting_pong = false;
    let mut priority_open = true;

    loop {
        tokio::select! {
            // Command/heartbeat responses are the latency-critical path: prefer
            // them over queued fanout events, and prefer control messages over
            // everything.
            biased;
            _ = connection.cancel.cancelled() => {
                send_close(&mut sink, CLOSE_GOING_AWAY, "server closed connection", config.write_timeout()).await;
                break;
            }
            _ = connection.graceful.cancelled() => {
                drain_and_flush(&mut sink, &mut priority_rx, &mut event_rx, &config, &metrics).await;
                send_close(&mut sink, CLOSE_GOING_AWAY, "server shutting down", config.write_timeout()).await;
                break;
            }
            control = control_rx.recv() => {
                match control {
                    Some(Control::Shutdown) | None => {
                        drain_and_flush(&mut sink, &mut priority_rx, &mut event_rx, &config, &metrics).await;
                        send_close(&mut sink, CLOSE_GOING_AWAY, "server shutting down", config.write_timeout()).await;
                        break;
                    }
                    Some(Control::Close { code, reason }) => {
                        send_close(&mut sink, code, &reason, config.write_timeout()).await;
                        break;
                    }
                }
            }
            event = priority_rx.recv(), if priority_open => {
                let Some(first) = event else {
                    priority_open = false;
                    continue;
                };
                let batch = collect_priority(&mut priority_rx, first, &config);
                if write_batch(&mut sink, batch, &config, &metrics).await.is_err() {
                    connection.kick("websocket write failed");
                    break;
                }
            }
            event = event_rx.recv() => {
                let Some(first) = event else {
                    send_close(&mut sink, CLOSE_GOING_AWAY, "server closed connection", config.write_timeout()).await;
                    break;
                };
                let batch = collect_batch(&mut event_rx, first, &config).await;

                // A response that became ready while this fanout batch was
                // coalescing must not wait behind it. If the priority write
                // fails, the connection is already gone.
                if flush_priority(
                    &mut sink,
                    &mut priority_rx,
                    &config,
                    &metrics,
                    &mut priority_open,
                )
                .await
                .is_err()
                {
                    connection.kick("websocket write failed");
                    break;
                }

                if write_batch(&mut sink, batch, &config, &metrics).await.is_err() {
                    connection.kick("websocket write failed");
                    break;
                }
                // A shutdown that arrived while the batch was coalescing still
                // gets a best-effort flush of what is already queued.
                if matches!(control_rx.try_recv(), Ok(Control::Shutdown)) {
                    drain_and_flush(&mut sink, &mut priority_rx, &mut event_rx, &config, &metrics).await;
                    send_close(&mut sink, CLOSE_GOING_AWAY, "server shutting down", config.write_timeout()).await;
                    break;
                }
            }
            _ = ping.tick() => {
                if awaiting_pong && connection.last_pong_age() > config.heartbeat_timeout() {
                    tracing::warn!(
                        connection_id = %connection.id,
                        user_id = %connection.user_id,
                        "websocket heartbeat timed out"
                    );
                    send_close(&mut sink, CLOSE_POLICY_VIOLATION, "heartbeat timeout", config.write_timeout()).await;
                    break;
                }
                if send_message(&mut sink, Message::Ping(Bytes::new()), config.write_timeout()).await.is_err() {
                    break;
                }
                awaiting_pong = true;
            }
        }
    }

    connection.mark_done();
}

/// Drain everything currently queued on the priority lane without waiting.
fn collect_priority(
    priority_rx: &mut mpsc::Receiver<Arc<ws::ServerEvent>>,
    first: Arc<ws::ServerEvent>,
    config: &Config,
) -> Vec<Arc<ws::ServerEvent>> {
    let max_events = config.fanout.max_events_per_frame;
    let mut batch = vec![first];
    while batch.len() < max_events {
        match priority_rx.try_recv() {
            Ok(event) => batch.push(event),
            Err(mpsc::error::TryRecvError::Empty | mpsc::error::TryRecvError::Disconnected) => {
                break
            }
        }
    }
    batch
}

/// Write every response that is ready right now. Returns a write error so the
/// caller can kick the connection; a closed lane is not an error.
async fn flush_priority(
    sink: &mut SplitSink<WebSocket, Message>,
    priority_rx: &mut mpsc::Receiver<Arc<ws::ServerEvent>>,
    config: &Config,
    metrics: &Metrics,
    priority_open: &mut bool,
) -> Result<(), WriteError> {
    if !*priority_open {
        return Ok(());
    }
    loop {
        match priority_rx.try_recv() {
            Ok(first) => {
                let batch = collect_priority(priority_rx, first, config);
                write_batch(sink, batch, config, metrics).await?;
            }
            Err(mpsc::error::TryRecvError::Empty) => return Ok(()),
            Err(mpsc::error::TryRecvError::Disconnected) => {
                *priority_open = false;
                return Ok(());
            }
        }
    }
}

async fn collect_batch(
    event_rx: &mut mpsc::Receiver<Arc<ws::ServerEvent>>,
    first: Arc<ws::ServerEvent>,
    config: &Config,
) -> Vec<Arc<ws::ServerEvent>> {
    let max_events = config.fanout.max_events_per_frame;
    let mut batch = vec![first];
    let deadline = Instant::now() + config.coalesce_window();

    while batch.len() < max_events {
        match event_rx.try_recv() {
            Ok(event) => batch.push(event),
            Err(mpsc::error::TryRecvError::Empty) => {
                // Single-event latency contract: do not wait for a window.
                if batch.len() == 1 {
                    break;
                }
                let now = Instant::now();
                if now >= deadline {
                    break;
                }
                match tokio::time::timeout(deadline - now, event_rx.recv()).await {
                    Ok(Some(event)) => batch.push(event),
                    Ok(None) | Err(_) => break,
                }
            }
            Err(mpsc::error::TryRecvError::Disconnected) => break,
        }
    }
    batch
}

async fn drain_and_flush(
    sink: &mut SplitSink<WebSocket, Message>,
    priority_rx: &mut mpsc::Receiver<Arc<ws::ServerEvent>>,
    event_rx: &mut mpsc::Receiver<Arc<ws::ServerEvent>>,
    config: &Config,
    metrics: &Metrics,
) {
    let deadline = Instant::now() + Duration::from_millis(config.server.shutdown_flush_timeout_ms);
    drain_receiver(sink, priority_rx, config, metrics, deadline).await;
    drain_receiver(sink, event_rx, config, metrics, deadline).await;
}

async fn drain_receiver(
    sink: &mut SplitSink<WebSocket, Message>,
    rx: &mut mpsc::Receiver<Arc<ws::ServerEvent>>,
    config: &Config,
    metrics: &Metrics,
    deadline: Instant,
) {
    loop {
        let mut batch = Vec::new();
        while batch.len() < config.fanout.max_events_per_frame {
            match rx.try_recv() {
                Ok(event) => batch.push(event),
                Err(mpsc::error::TryRecvError::Empty) => break,
                Err(mpsc::error::TryRecvError::Disconnected) => {
                    if !batch.is_empty() {
                        let _ = write_batch(sink, batch, config, metrics).await;
                    }
                    return;
                }
            }
        }
        if batch.is_empty() {
            return;
        }
        if write_batch(sink, batch, config, metrics).await.is_err() {
            return;
        }
        if Instant::now() >= deadline {
            tracing::warn!("shutdown flush deadline reached; dropping remaining queued events");
            return;
        }
    }
}

async fn write_batch(
    sink: &mut SplitSink<WebSocket, Message>,
    events: Vec<Arc<ws::ServerEvent>>,
    config: &Config,
    metrics: &Metrics,
) -> Result<(), WriteError> {
    let mut stack = vec![events];
    while let Some(batch) = stack.pop() {
        if batch.is_empty() {
            continue;
        }
        match protocol::encode_server_frame(&batch, config.server.max_frame_bytes) {
            Ok(frame) => {
                let started = std::time::Instant::now();
                send_message(sink, Message::Binary(frame.into()), config.write_timeout()).await?;
                metrics
                    .write_duration_seconds
                    .observe(started.elapsed().as_secs_f64());
                metrics.record_frame("outbound", "pb", batch.len());
                for event in &batch {
                    metrics.record_event("outbound", protocol::event_kind(event));
                }
            }
            Err(ProtocolError::FrameTooLarge { .. }) if batch.len() > 1 => {
                let middle = batch.len() / 2;
                let (left, right) = batch.split_at(middle);
                stack.push(right.to_vec());
                stack.push(left.to_vec());
            }
            Err(error) => return Err(WriteError::Protocol(error)),
        }
    }
    Ok(())
}

async fn send_message(
    sink: &mut SplitSink<WebSocket, Message>,
    message: Message,
    write_timeout: Duration,
) -> Result<(), WriteError> {
    match tokio::time::timeout(write_timeout, sink.send(message)).await {
        Ok(Ok(())) => Ok(()),
        Ok(Err(error)) => Err(WriteError::Socket(error.to_string())),
        Err(_) => Err(WriteError::Timeout),
    }
}

async fn send_close(
    sink: &mut SplitSink<WebSocket, Message>,
    code: u16,
    reason: &str,
    write_timeout: Duration,
) {
    let frame = Message::Close(Some(CloseFrame {
        code,
        reason: reason.into(),
    }));
    let _ = send_message(sink, frame, write_timeout).await;
    let _ = tokio::time::timeout(write_timeout, sink.close()).await;
}

#[derive(Debug, thiserror::Error)]
enum WriteError {
    #[error(transparent)]
    Protocol(#[from] ProtocolError),
    #[error("websocket write timed out")]
    Timeout,
    #[error("websocket write failed: {0}")]
    Socket(String),
}

fn offers_binary_subprotocol(headers: &HeaderMap) -> bool {
    headers
        .get_all(header::SEC_WEBSOCKET_PROTOCOL)
        .iter()
        .filter_map(|value| value.to_str().ok())
        .flat_map(|value| value.split(','))
        .any(|protocol| protocol.trim().eq_ignore_ascii_case(protocol::SUBPROTOCOL))
}

fn bearer_token(headers: &HeaderMap) -> Option<String> {
    let value = headers.get(header::AUTHORIZATION)?.to_str().ok()?;
    let mut parts = value.split_whitespace();
    let scheme = parts.next()?;
    let token = parts.next()?;
    if !scheme.eq_ignore_ascii_case("bearer") || parts.next().is_some() {
        return None;
    }
    let token = token.trim();
    (!token.is_empty()).then(|| token.to_owned())
}

fn forwarded_for(headers: &HeaderMap) -> String {
    for name in ["x-forwarded-for", "x-real-ip"] {
        if let Some(value) = headers.get(name).and_then(|value| value.to_str().ok()) {
            let first = value.split(',').next().unwrap_or_default().trim();
            if !first.is_empty() {
                return first.to_owned();
            }
        }
    }
    "unknown".to_owned()
}

#[cfg(test)]
mod tests {
    use super::*;
    use axum::http::HeaderValue;

    #[test]
    fn subprotocol_matching_is_case_insensitive_and_list_aware() {
        let mut headers = HeaderMap::new();
        headers.insert(
            header::SEC_WEBSOCKET_PROTOCOL,
            HeaderValue::from_static("agents-im.ws.v1, other"),
        );
        assert!(offers_binary_subprotocol(&headers));

        headers.insert(
            header::SEC_WEBSOCKET_PROTOCOL,
            HeaderValue::from_static("other"),
        );
        assert!(!offers_binary_subprotocol(&headers));
    }

    #[test]
    fn bearer_token_parser_is_strict() {
        let mut headers = HeaderMap::new();
        headers.insert(
            header::AUTHORIZATION,
            HeaderValue::from_static("Bearer abc.def.ghi"),
        );
        assert_eq!(bearer_token(&headers).as_deref(), Some("abc.def.ghi"));

        headers.insert(header::AUTHORIZATION, HeaderValue::from_static("Basic abc"));
        assert!(bearer_token(&headers).is_none());
    }

    #[tokio::test(start_paused = true)]
    async fn single_event_batch_does_not_wait_for_the_window() {
        let config = Config::default();
        let (_tx, mut rx) = mpsc::channel(8);
        let started = Instant::now();
        let batch = collect_batch(&mut rx, Arc::new(ws::ServerEvent::default()), &config).await;
        assert_eq!(batch.len(), 1);
        assert!(started.elapsed() < config.coalesce_window());
    }

    fn heartbeat_event(request_id: &str) -> Arc<ws::ServerEvent> {
        Arc::new(ws::ServerEvent {
            event: Some(ws::server_event::Event::HeartbeatAck(ws::HeartbeatAck {
                request_id: request_id.to_owned(),
                trace_id: String::new(),
                connection_id: "conn".to_owned(),
                user_id: "user".to_owned(),
                instance_id: "test".to_owned(),
                server_time: 1,
            })),
        })
    }

    fn message_event() -> Arc<ws::ServerEvent> {
        Arc::new(ws::ServerEvent {
            event: Some(ws::server_event::Event::MessageReceived(
                ws::Message::default(),
            )),
        })
    }

    #[tokio::test]
    async fn priority_lane_is_drained_before_normal_events_in_order() {
        let config = Config::default();
        let (event_tx, mut event_rx) = mpsc::channel(8);
        let (priority_tx, mut priority_rx) = mpsc::channel(8);
        // A fanout event queued first must still lose to responses.
        event_tx.send(message_event()).await.expect("normal");
        priority_tx
            .send(heartbeat_event("req-1"))
            .await
            .expect("ack 1");
        priority_tx
            .send(heartbeat_event("req-2"))
            .await
            .expect("ack 2");

        // Mirrors the writer's biased select: the priority lane is picked
        // before the event lane even though the event was enqueued first.
        let first = priority_rx.try_recv().expect("priority first");
        let batch = collect_priority(&mut priority_rx, first, &config);
        assert_eq!(batch.len(), 2);
        let ids: Vec<_> = batch
            .iter()
            .map(|event| match event.event.as_ref().expect("event") {
                ws::server_event::Event::HeartbeatAck(ack) => ack.request_id.clone(),
                other => panic!("unexpected event: {other:?}"),
            })
            .collect();
        assert_eq!(ids, vec!["req-1", "req-2"]);

        let normal = event_rx.try_recv().expect("normal event still queued");
        assert!(matches!(
            normal.event,
            Some(ws::server_event::Event::MessageReceived(_))
        ));
    }

    #[tokio::test(start_paused = true)]
    async fn burst_is_coalesced_up_to_max_events() {
        let mut config = Config::default();
        config.fanout.max_events_per_frame = 3;
        let (tx, mut rx) = mpsc::channel(8);
        for _ in 0..5 {
            tx.send(Arc::new(ws::ServerEvent::default()))
                .await
                .expect("send");
        }
        let first = rx.recv().await.expect("first");
        let batch = collect_batch(&mut rx, first, &config).await;
        assert_eq!(batch.len(), 3);
    }
}
