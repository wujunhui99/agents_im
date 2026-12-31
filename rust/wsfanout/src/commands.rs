//! Phase A: client command proxy.
//!
//! Parses a `ws.v1.ClientFrame`, maps it onto the matching `msg.v1` RPC, calls
//! messages and renders the result as the same `ServerEvent` shapes the Go
//! gateway emits:
//!
//! - `heartbeat` → `ServerEvent.heartbeat_ack` (answered locally, never queued
//!   behind fanout);
//! - `send_message` / `pull_messages` / `get_conversation_seqs` /
//!   `mark_conversation_read` → `ServerEvent.command_ack`;
//! - command failures → `CommandAck{status:"error"}` with the Go gateway's
//!   frontend `error.code`;
//! - frame/decode/empty-command failures → `ServerEvent.error` (protocol error,
//!   not a command result), again matching the Go binary path.
//!
//! Authentication happens before this module is reached: the handshake already
//! verified the JWT + Redis `jti`, and `ws::read_loop` re-runs the session check
//! before every frame. `sender_id` is always taken from the connection's JWT
//! `user_id`; the wire command has no sender field and a forged value can never
//! reach messages.

use std::sync::Mutex;
use std::time::{Instant, SystemTime, UNIX_EPOCH};

use tonic::Status;

use crate::metrics::Metrics;
use crate::msg_rpc::MsgRpc;
use crate::protocol::msg;
use crate::protocol::ws;

pub const COMMAND_HEARTBEAT: &str = "heartbeat";
pub const COMMAND_SEND_MESSAGE: &str = "send_message";
pub const COMMAND_PULL_MESSAGES: &str = "pull_messages";
pub const COMMAND_GET_CONVERSATION_SEQS: &str = "get_conversation_seqs";
pub const COMMAND_MARK_CONVERSATION_READ: &str = "mark_conversation_read";

pub const STATUS_OK: &str = "ok";
pub const STATUS_ERROR: &str = "error";

/// Same frontend codes as the Go gateway (`gateway-message-contract.md`).
pub const CODE_UNAUTHORIZED: &str = "UNAUTHORIZED";
pub const CODE_VALIDATION_ERROR: &str = "VALIDATION_ERROR";
pub const CODE_FORBIDDEN: &str = "FORBIDDEN";
pub const CODE_NOT_FOUND: &str = "NOT_FOUND";
pub const CODE_CONFLICT: &str = "CONFLICT";
pub const CODE_RATE_LIMITED: &str = "RATE_LIMITED";
pub const CODE_INTERNAL: &str = "INTERNAL";

/// A command error rendered into `CommandAck.error` / `ErrorEvent`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct CommandError {
    pub code: &'static str,
    pub message: String,
}

impl CommandError {
    pub fn new(code: &'static str, message: impl Into<String>) -> Self {
        Self {
            code,
            message: message.into(),
        }
    }

    pub fn validation(message: impl Into<String>) -> Self {
        Self::new(CODE_VALIDATION_ERROR, message)
    }

    pub fn unauthorized(message: impl Into<String>) -> Self {
        Self::new(CODE_UNAUTHORIZED, message)
    }

    pub fn rate_limited() -> Self {
        Self::new(CODE_RATE_LIMITED, "command rate limit exceeded")
    }

    /// Map a gRPC status onto the frontend code the Go gateway sends.
    ///
    /// Input mapping mirrors `pkg/rpcerror.FromStatus`, output mirrors
    /// `frontendErrorCode` in `service/msg-gateway/internal/ws/server.go` and the
    /// documented contract in `docs/design-docs/gateway-message-contract.md`.
    /// One deliberate correction: `PermissionDenied` becomes `FORBIDDEN` (the
    /// documented code). The current Go helper falls through to `INTERNAL`
    /// because it has no `CodeForbidden` arm; see the design doc's Phase A
    /// compatibility note.
    pub fn from_status(status: &Status) -> Self {
        use tonic::Code;

        let message = status.message().to_owned();
        match status.code() {
            Code::InvalidArgument => Self::new(CODE_VALIDATION_ERROR, message),
            Code::Unauthenticated => Self::new(CODE_UNAUTHORIZED, message),
            Code::PermissionDenied => Self::new(CODE_FORBIDDEN, message),
            Code::NotFound => Self::new(CODE_NOT_FOUND, message),
            Code::AlreadyExists => Self::new(CODE_CONFLICT, message),
            Code::ResourceExhausted => Self::new(CODE_RATE_LIMITED, message),
            // Go maps SERVICE_UNAVAILABLE to INTERNAL on the WS surface; keep
            // the upstream message so operators can still see the cause.
            Code::Unavailable => Self::new(CODE_INTERNAL, message),
            // Every other code (Internal, Unknown, DeadlineExceeded, ...) is
            // collapsed by the Go gateway into a generic INTERNAL message.
            _ => Self::new(CODE_INTERNAL, "internal server error"),
        }
    }
}

/// Per-connection token bucket. `rate_limit_per_second == 0` disables it, the
/// same switch the Go gateway exposes.
#[derive(Debug)]
pub struct CommandLimiter {
    bucket: Option<Mutex<Bucket>>,
}

#[derive(Debug)]
struct Bucket {
    rate: f64,
    burst: f64,
    tokens: f64,
    last: Instant,
}

impl CommandLimiter {
    pub fn new(rate_per_second: u32, burst: u32) -> Self {
        if rate_per_second == 0 {
            return Self { bucket: None };
        }
        let burst = if burst == 0 { rate_per_second } else { burst };
        Self {
            bucket: Some(Mutex::new(Bucket {
                rate: f64::from(rate_per_second),
                burst: f64::from(burst),
                tokens: f64::from(burst),
                last: Instant::now(),
            })),
        }
    }

    pub fn disabled() -> Self {
        Self { bucket: None }
    }

    pub fn allow(&self) -> bool {
        self.allow_at(Instant::now())
    }

    fn allow_at(&self, now: Instant) -> bool {
        let Some(bucket) = &self.bucket else {
            return true;
        };
        let mut bucket = bucket.lock().unwrap_or_else(|error| error.into_inner());
        let elapsed = now.saturating_duration_since(bucket.last).as_secs_f64();
        if elapsed > 0.0 {
            bucket.tokens = (bucket.tokens + elapsed * bucket.rate).min(bucket.burst);
            bucket.last = now;
        }
        if bucket.tokens < 1.0 {
            return false;
        }
        bucket.tokens -= 1.0;
        true
    }
}

/// Everything the command executor needs from the connection and process.
/// Borrowed so the read loop keeps ownership of the `Arc<Connection>`.
pub struct CommandContext<'a> {
    pub msg_rpc: &'a dyn MsgRpc,
    pub metrics: &'a Metrics,
    pub limiter: &'a CommandLimiter,
    pub connection_id: &'a str,
    pub user_id: &'a str,
    pub instance_id: &'a str,
}

/// Canonical command name for a frame. Empty when the `oneof` is unset;
/// `RawCommand` keeps its client-supplied name so an unknown command is still
/// reported under that name.
pub fn command_name(frame: &ws::ClientFrame) -> String {
    match frame.command.as_ref() {
        Some(ws::client_frame::Command::Heartbeat(_)) => COMMAND_HEARTBEAT.to_owned(),
        Some(ws::client_frame::Command::SendMessage(_)) => COMMAND_SEND_MESSAGE.to_owned(),
        Some(ws::client_frame::Command::PullMessages(_)) => COMMAND_PULL_MESSAGES.to_owned(),
        Some(ws::client_frame::Command::GetConversationSeqs(_)) => {
            COMMAND_GET_CONVERSATION_SEQS.to_owned()
        }
        Some(ws::client_frame::Command::MarkConversationRead(_)) => {
            COMMAND_MARK_CONVERSATION_READ.to_owned()
        }
        Some(ws::client_frame::Command::Raw(raw)) => raw.command.trim().to_owned(),
        None => String::new(),
    }
}

/// `send_message`: sender is forced to the authenticated user. No other field
/// is rewritten — messages owns normalization (`chat_type` trim/lowercase,
/// content validation), exactly as it does for the Go gateway.
pub fn send_message_request(
    user_id: &str,
    command: &ws::SendMessageCommand,
) -> msg::SendMessageRequest {
    msg::SendMessageRequest {
        sender_id: user_id.to_owned(),
        receiver_id: command.receiver_id.clone(),
        group_id: command.group_id.clone(),
        chat_type: command.chat_type.clone(),
        client_msg_id: command.client_msg_id.clone(),
        content_type: command.content_type.clone(),
        content: command.content.clone(),
        message_origin: String::new(),
        agent_account_id: String::new(),
        trigger_server_msg_id: String::new(),
        agent_run_id: String::new(),
        allow_recursive_trigger: false,
    }
}

pub fn pull_messages_request(
    user_id: &str,
    command: &ws::PullMessagesCommand,
) -> msg::PullMessagesRequest {
    msg::PullMessagesRequest {
        user_id: user_id.to_owned(),
        conversation_id: command.conversation_id.clone(),
        from_seq: command.from_seq,
        to_seq: command.to_seq,
        limit: command.limit,
        order: command.order.clone(),
    }
}

pub fn get_conversations_seq_state_request(
    user_id: &str,
    command: &ws::GetConversationSeqsCommand,
) -> msg::GetConversationsSeqStateRequest {
    msg::GetConversationsSeqStateRequest {
        user_id: user_id.to_owned(),
        conversation_ids: command.conversation_ids.clone(),
    }
}

pub fn mark_conversation_read_request(
    user_id: &str,
    command: &ws::MarkConversationReadCommand,
) -> msg::MarkConversationAsReadRequest {
    msg::MarkConversationAsReadRequest {
        user_id: user_id.to_owned(),
        conversation_id: command.conversation_id.clone(),
        has_read_seq: command.has_read_seq,
    }
}

/// Run one frame and produce the event to enqueue on the priority lane.
pub async fn execute(context: &CommandContext<'_>, frame: ws::ClientFrame) -> ws::ServerEvent {
    let command = command_name(&frame);
    let started = Instant::now();
    let event = execute_inner(context, &frame, &command).await;

    let status = if event_error_code(&event).is_some() {
        STATUS_ERROR
    } else {
        STATUS_OK
    };
    context
        .metrics
        .record_command(metric_command(&command), status, started.elapsed());
    if let Some(code) = event_error_code(&event) {
        context.metrics.record_command_error(code);
    }
    event
}

async fn execute_inner(
    context: &CommandContext<'_>,
    frame: &ws::ClientFrame,
    command: &str,
) -> ws::ServerEvent {
    let request_id = frame.request_id.trim().to_owned();
    let trace_id = frame.trace_id.trim().to_owned();

    // The Go gateway rate-limits before validating the envelope; keep that order
    // so a burst of malformed frames cannot bypass the bucket.
    if !context.limiter.allow() {
        context.metrics.record_command_rate_limited();
        return error_response(
            &request_id,
            &trace_id,
            command,
            CommandError::rate_limited(),
        );
    }
    if request_id.is_empty() {
        return error_response(
            &request_id,
            &trace_id,
            command,
            CommandError::validation("request_id is required"),
        );
    }
    if command.is_empty() {
        return error_response(
            &request_id,
            &trace_id,
            "",
            CommandError::validation("type is required"),
        );
    }

    match frame.command.as_ref() {
        Some(ws::client_frame::Command::Heartbeat(_)) => {
            heartbeat_ack(context, &request_id, &trace_id)
        }
        Some(ws::client_frame::Command::SendMessage(send)) => {
            let request = send_message_request(context.user_id, send);
            match context.msg_rpc.send_message(request).await {
                Ok(response) => send_message_ack(&request_id, &trace_id, response),
                Err(status) => {
                    log_rpc_error(command, &status);
                    error_response(
                        &request_id,
                        &trace_id,
                        command,
                        CommandError::from_status(&status),
                    )
                }
            }
        }
        Some(ws::client_frame::Command::PullMessages(pull)) => {
            let request = pull_messages_request(context.user_id, pull);
            match context.msg_rpc.pull_messages(request).await {
                Ok(response) => pull_messages_ack(&request_id, &trace_id, response),
                Err(status) => {
                    log_rpc_error(command, &status);
                    error_response(
                        &request_id,
                        &trace_id,
                        command,
                        CommandError::from_status(&status),
                    )
                }
            }
        }
        Some(ws::client_frame::Command::GetConversationSeqs(seqs)) => {
            let request = get_conversations_seq_state_request(context.user_id, seqs);
            match context.msg_rpc.get_conversations_seq_state(request).await {
                Ok(response) => get_conversation_seqs_ack(&request_id, &trace_id, response),
                Err(status) => {
                    log_rpc_error(command, &status);
                    error_response(
                        &request_id,
                        &trace_id,
                        command,
                        CommandError::from_status(&status),
                    )
                }
            }
        }
        Some(ws::client_frame::Command::MarkConversationRead(mark)) => {
            let request = mark_conversation_read_request(context.user_id, mark);
            match context.msg_rpc.mark_conversation_as_read(request).await {
                Ok(response) => mark_conversation_read_ack(&request_id, &trace_id, response),
                Err(status) => {
                    log_rpc_error(command, &status);
                    error_response(
                        &request_id,
                        &trace_id,
                        command,
                        CommandError::from_status(&status),
                    )
                }
            }
        }
        // RawCommand exists for forward compatibility. Phase A deliberately
        // rejects it (including a RawCommand that names a known command):
        // clients use the typed oneof, and silently interpreting JSON payloads
        // here would create a second, untyped command path.
        Some(ws::client_frame::Command::Raw(_)) => error_response(
            &request_id,
            &trace_id,
            command,
            CommandError::validation("unsupported command type"),
        ),
        None => error_response(
            &request_id,
            &trace_id,
            "",
            CommandError::validation("type is required"),
        ),
    }
}

fn log_rpc_error(command: &str, status: &Status) {
    tracing::warn!(
        command,
        grpc_code = ?status.code(),
        error = %status.message(),
        "messages command failed"
    );
}

fn heartbeat_ack(
    context: &CommandContext<'_>,
    request_id: &str,
    trace_id: &str,
) -> ws::ServerEvent {
    ws::ServerEvent {
        event: Some(ws::server_event::Event::HeartbeatAck(ws::HeartbeatAck {
            request_id: request_id.to_owned(),
            trace_id: trace_id.to_owned(),
            connection_id: context.connection_id.to_owned(),
            user_id: context.user_id.to_owned(),
            instance_id: context.instance_id.to_owned(),
            server_time: now_millis(),
        })),
    }
}

fn send_message_ack(
    request_id: &str,
    trace_id: &str,
    response: msg::SendMessageResponse,
) -> ws::ServerEvent {
    command_ack(
        request_id,
        trace_id,
        COMMAND_SEND_MESSAGE,
        Some(ws::command_ack::Result::SendMessage(ws::SendMessageAck {
            message: response.message.as_ref().map(message_to_ws),
            deduplicated: response.deduplicated,
        })),
    )
}

fn pull_messages_ack(
    request_id: &str,
    trace_id: &str,
    response: msg::PullMessagesResponse,
) -> ws::ServerEvent {
    let messages = response.messages.iter().map(message_to_ws).collect();
    command_ack(
        request_id,
        trace_id,
        COMMAND_PULL_MESSAGES,
        Some(ws::command_ack::Result::PullMessages(ws::PullMessagesAck {
            messages,
            is_end: response.is_end,
            next_seq: response.next_seq,
        })),
    )
}

fn get_conversation_seqs_ack(
    request_id: &str,
    trace_id: &str,
    response: msg::GetConversationsSeqStateResponse,
) -> ws::ServerEvent {
    let states = response
        .states
        .iter()
        .map(conversation_seq_state_to_ws)
        .collect();
    command_ack(
        request_id,
        trace_id,
        COMMAND_GET_CONVERSATION_SEQS,
        Some(ws::command_ack::Result::GetConversationSeqs(
            ws::GetConversationSeqsAck { states },
        )),
    )
}

fn mark_conversation_read_ack(
    request_id: &str,
    trace_id: &str,
    response: msg::MarkConversationAsReadResponse,
) -> ws::ServerEvent {
    command_ack(
        request_id,
        trace_id,
        COMMAND_MARK_CONVERSATION_READ,
        Some(ws::command_ack::Result::MarkConversationRead(
            ws::MarkConversationReadAck {
                conversation_id: response.conversation_id,
                has_read_seq: response.has_read_seq,
                max_seq: response.max_seq,
                unread_count: response.unread_count,
                updated: response.updated,
            },
        )),
    )
}

fn command_ack(
    request_id: &str,
    trace_id: &str,
    command: &str,
    result: Option<ws::command_ack::Result>,
) -> ws::ServerEvent {
    ws::ServerEvent {
        event: Some(ws::server_event::Event::CommandAck(ws::CommandAck {
            request_id: request_id.to_owned(),
            trace_id: trace_id.to_owned(),
            command: command.to_owned(),
            status: STATUS_OK.to_owned(),
            error: None,
            result,
            data_json: String::new(),
        })),
    }
}

/// Protocol-level error with no command context (malformed frame, empty
/// oneof). Rendered as `ServerEvent.error`, never as a `CommandAck`.
pub fn protocol_error_event(message: impl Into<String>) -> ws::ServerEvent {
    ws::ServerEvent {
        event: Some(ws::server_event::Event::Error(ws::ErrorEvent {
            request_id: String::new(),
            trace_id: String::new(),
            code: CODE_VALIDATION_ERROR.to_owned(),
            message: message.into(),
        })),
    }
}

fn error_response(
    request_id: &str,
    trace_id: &str,
    command: &str,
    error: CommandError,
) -> ws::ServerEvent {
    if command.is_empty() {
        // No command context (empty oneof): this is a protocol error event,
        // not a command result. Same distinction as the Go binary path.
        return ws::ServerEvent {
            event: Some(ws::server_event::Event::Error(ws::ErrorEvent {
                request_id: request_id.to_owned(),
                trace_id: trace_id.to_owned(),
                code: error.code.to_owned(),
                message: error.message,
            })),
        };
    }
    ws::ServerEvent {
        event: Some(ws::server_event::Event::CommandAck(ws::CommandAck {
            request_id: request_id.to_owned(),
            trace_id: trace_id.to_owned(),
            command: command.to_owned(),
            status: STATUS_ERROR.to_owned(),
            error: Some(ws::CommandError {
                code: error.code.to_owned(),
                message: error.message,
            }),
            result: None,
            data_json: String::new(),
        })),
    }
}

pub fn message_to_ws(message: &msg::Message) -> ws::Message {
    ws::Message {
        server_msg_id: message.server_msg_id.clone(),
        client_msg_id: message.client_msg_id.clone(),
        conversation_id: message.conversation_id.clone(),
        seq: message.seq,
        sender_id: message.sender_id.clone(),
        receiver_id: message.receiver_id.clone(),
        group_id: message.group_id.clone(),
        chat_type: message.chat_type.clone(),
        content_type: message.content_type.clone(),
        content: message.content.clone(),
        // msg.v1 does not carry content metadata; the Go gateway's
        // `protoMessageFromSnapshot` also leaves this empty.
        content_metadata_json: String::new(),
        message_origin: message.message_origin.clone(),
        agent_account_id: message.agent_account_id.clone(),
        trigger_server_msg_id: message.trigger_server_msg_id.clone(),
        agent_run_id: message.agent_run_id.clone(),
        allow_recursive_trigger: message.allow_recursive_trigger,
        send_time: message.send_time,
        created_at: message.created_at,
        // Command ACKs do not flow through the delivery event path, so the Go
        // snapshot conversion leaves trace fields empty as well.
        trace_id: String::new(),
        request_id: String::new(),
        traceparent: String::new(),
        tracestate: String::new(),
    }
}

fn conversation_seq_state_to_ws(state: &msg::ConversationSeqState) -> ws::ConversationSeqState {
    ws::ConversationSeqState {
        conversation_id: state.conversation_id.clone(),
        max_seq: state.max_seq,
        has_read_seq: state.has_read_seq,
        unread_count: state.unread_count,
        max_seq_time: state.max_seq_time,
        last_message: state.last_message.as_ref().map(message_to_ws),
    }
}

fn event_error_code(event: &ws::ServerEvent) -> Option<&str> {
    match event.event.as_ref()? {
        ws::server_event::Event::CommandAck(ack) => {
            ack.error.as_ref().map(|error| error.code.as_str())
        }
        ws::server_event::Event::Error(error) => Some(error.code.as_str()),
        _ => None,
    }
}

fn metric_command(command: &str) -> &str {
    match command {
        COMMAND_HEARTBEAT
        | COMMAND_SEND_MESSAGE
        | COMMAND_PULL_MESSAGES
        | COMMAND_GET_CONVERSATION_SEQS
        | COMMAND_MARK_CONVERSATION_READ => command,
        _ => "unknown",
    }
}

fn now_millis() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|duration| duration.as_millis() as i64)
        .unwrap_or_default()
}

/// Milliseconds as a `Duration`; tests use it to advance the token bucket
/// without sleeping.
#[cfg(test)]
fn millis(value: u64) -> std::time::Duration {
    std::time::Duration::from_millis(value)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::Arc;

    struct StubMsgRpc;

    #[tonic::async_trait]
    impl MsgRpc for StubMsgRpc {
        async fn send_message(
            &self,
            _request: msg::SendMessageRequest,
        ) -> Result<msg::SendMessageResponse, Status> {
            Err(Status::unimplemented("not used"))
        }

        async fn pull_messages(
            &self,
            _request: msg::PullMessagesRequest,
        ) -> Result<msg::PullMessagesResponse, Status> {
            Err(Status::unimplemented("not used"))
        }

        async fn get_conversations_seq_state(
            &self,
            _request: msg::GetConversationsSeqStateRequest,
        ) -> Result<msg::GetConversationsSeqStateResponse, Status> {
            Err(Status::unimplemented("not used"))
        }

        async fn mark_conversation_as_read(
            &self,
            _request: msg::MarkConversationAsReadRequest,
        ) -> Result<msg::MarkConversationAsReadResponse, Status> {
            Err(Status::unimplemented("not used"))
        }
    }

    fn test_metrics() -> Arc<Metrics> {
        Metrics::new("test").expect("metrics")
    }

    fn context<'a>(
        msg_rpc: &'a StubMsgRpc,
        metrics: &'a Metrics,
        limiter: &'a CommandLimiter,
    ) -> CommandContext<'a> {
        CommandContext {
            msg_rpc,
            metrics,
            limiter,
            connection_id: "conn-1",
            user_id: "user-1",
            instance_id: "wsfanout-test",
        }
    }

    fn frame(command: ws::client_frame::Command) -> ws::ClientFrame {
        ws::ClientFrame {
            request_id: "req-1".to_owned(),
            trace_id: "trace-1".to_owned(),
            command: Some(command),
        }
    }

    #[test]
    fn command_names_are_canonical() {
        assert_eq!(
            command_name(&frame(ws::client_frame::Command::Heartbeat(
                ws::Heartbeat {}
            ))),
            "heartbeat"
        );
        assert_eq!(
            command_name(&frame(ws::client_frame::Command::SendMessage(
                ws::SendMessageCommand::default()
            ))),
            "send_message"
        );
        assert_eq!(
            command_name(&frame(ws::client_frame::Command::Raw(ws::RawCommand {
                command: " future_command ".to_owned(),
                payload_json: "{}".to_owned(),
            }))),
            "future_command"
        );
        assert_eq!(command_name(&ws::ClientFrame::default()), "");
    }

    #[test]
    fn send_message_request_forces_the_jwt_sender() {
        let command = ws::SendMessageCommand {
            chat_type: "single".to_owned(),
            receiver_id: "user-2".to_owned(),
            group_id: String::new(),
            client_msg_id: "client-msg-1".to_owned(),
            content_type: "text".to_owned(),
            content: "hello".to_owned(),
        };
        let request = send_message_request("user-1", &command);
        assert_eq!(request.sender_id, "user-1");
        assert_eq!(request.receiver_id, "user-2");
        assert_eq!(request.chat_type, "single");
        assert_eq!(request.client_msg_id, "client-msg-1");
        assert_eq!(request.content_type, "text");
        assert_eq!(request.content, "hello");
        assert!(request.group_id.is_empty());
    }

    #[test]
    fn other_requests_force_the_jwt_user() {
        let pull = pull_messages_request(
            "user-1",
            &ws::PullMessagesCommand {
                conversation_id: "c1".to_owned(),
                from_seq: 1,
                to_seq: 9,
                limit: 20,
                order: "asc".to_owned(),
            },
        );
        assert_eq!(pull.user_id, "user-1");
        assert_eq!(pull.conversation_id, "c1");
        assert_eq!(pull.from_seq, 1);
        assert_eq!(pull.to_seq, 9);
        assert_eq!(pull.limit, 20);
        assert_eq!(pull.order, "asc");

        let seqs = get_conversations_seq_state_request(
            "user-1",
            &ws::GetConversationSeqsCommand {
                conversation_ids: vec!["c1".to_owned(), "c2".to_owned()],
            },
        );
        assert_eq!(seqs.user_id, "user-1");
        assert_eq!(seqs.conversation_ids, vec!["c1", "c2"]);

        let mark = mark_conversation_read_request(
            "user-1",
            &ws::MarkConversationReadCommand {
                conversation_id: "c1".to_owned(),
                has_read_seq: 7,
            },
        );
        assert_eq!(mark.user_id, "user-1");
        assert_eq!(mark.conversation_id, "c1");
        assert_eq!(mark.has_read_seq, 7);
    }

    #[test]
    fn message_mapping_keeps_all_shared_fields() {
        let message = msg::Message {
            server_msg_id: "s1".to_owned(),
            client_msg_id: "c1".to_owned(),
            conversation_id: "conv".to_owned(),
            seq: 42,
            sender_id: "user-1".to_owned(),
            receiver_id: "user-2".to_owned(),
            group_id: "group-1".to_owned(),
            chat_type: "group".to_owned(),
            content_type: "text".to_owned(),
            content: "hi".to_owned(),
            message_origin: "human".to_owned(),
            agent_account_id: "agent-1".to_owned(),
            trigger_server_msg_id: "trigger-1".to_owned(),
            agent_run_id: "run-1".to_owned(),
            allow_recursive_trigger: true,
            send_time: 100,
            created_at: 200,
            media_url: "https://media".to_owned(),
            media_url_expires_at: 300,
        };
        let mapped = message_to_ws(&message);
        assert_eq!(mapped.server_msg_id, "s1");
        assert_eq!(mapped.seq, 42);
        assert_eq!(mapped.sender_id, "user-1");
        assert_eq!(mapped.message_origin, "human");
        assert_eq!(mapped.agent_run_id, "run-1");
        assert!(mapped.allow_recursive_trigger);
        assert_eq!(mapped.send_time, 100);
        assert_eq!(mapped.created_at, 200);
        assert!(mapped.content_metadata_json.is_empty());
        assert!(mapped.trace_id.is_empty());
    }

    #[test]
    fn grpc_statuses_map_to_go_frontend_codes() {
        let cases = [
            (Status::invalid_argument("bad"), CODE_VALIDATION_ERROR),
            (Status::unauthenticated("no"), CODE_UNAUTHORIZED),
            (Status::permission_denied("nope"), CODE_FORBIDDEN),
            (Status::not_found("missing"), CODE_NOT_FOUND),
            (Status::already_exists("dup"), CODE_CONFLICT),
            (Status::resource_exhausted("slow"), CODE_RATE_LIMITED),
            (Status::unavailable("down"), CODE_INTERNAL),
            (Status::internal("boom"), CODE_INTERNAL),
            (Status::deadline_exceeded("late"), CODE_INTERNAL),
        ];
        for (status, expected) in cases {
            assert_eq!(CommandError::from_status(&status).code, expected);
        }
        assert_eq!(
            CommandError::from_status(&Status::invalid_argument("bad")).message,
            "bad"
        );
        assert_eq!(
            CommandError::from_status(&Status::internal("secret detail")).message,
            "internal server error"
        );
    }

    #[test]
    fn limiter_bursts_then_refills() {
        let limiter = CommandLimiter::new(20, 40);
        let start = Instant::now();
        for _ in 0..40 {
            assert!(limiter.allow_at(start));
        }
        assert!(!limiter.allow_at(start));
        assert!(limiter.allow_at(start + millis(50)));
        assert!(!limiter.allow_at(start + millis(50)));
        assert!(limiter.allow_at(start + millis(100)));
    }

    #[test]
    fn limiter_zero_rate_disables_limits() {
        let limiter = CommandLimiter::new(0, 0);
        let start = Instant::now();
        for _ in 0..10_000 {
            assert!(limiter.allow_at(start));
        }
    }

    #[test]
    fn limiter_zero_burst_falls_back_to_rate() {
        let limiter = CommandLimiter::new(5, 0);
        let start = Instant::now();
        for _ in 0..5 {
            assert!(limiter.allow_at(start));
        }
        assert!(!limiter.allow_at(start));
    }

    #[test]
    fn protocol_errors_are_error_events_not_command_acks() {
        let event = protocol_error_event("binary frame is invalid");
        match event.event.expect("event") {
            ws::server_event::Event::Error(error) => {
                assert_eq!(error.code, CODE_VALIDATION_ERROR);
                assert_eq!(error.message, "binary frame is invalid");
                assert!(error.request_id.is_empty());
            }
            other => panic!("unexpected event: {other:?}"),
        }
    }

    #[tokio::test]
    async fn heartbeat_is_answered_locally_with_connection_identity() {
        let rpc = StubMsgRpc;
        let metrics = test_metrics();
        let limiter = CommandLimiter::disabled();
        let ctx = context(&rpc, &metrics, &limiter);
        let event = execute(
            &ctx,
            frame(ws::client_frame::Command::Heartbeat(ws::Heartbeat {})),
        )
        .await;
        match event.event.expect("event") {
            ws::server_event::Event::HeartbeatAck(ack) => {
                assert_eq!(ack.request_id, "req-1");
                assert_eq!(ack.trace_id, "trace-1");
                assert_eq!(ack.connection_id, "conn-1");
                assert_eq!(ack.user_id, "user-1");
                assert_eq!(ack.instance_id, "wsfanout-test");
                assert!(ack.server_time > 0);
            }
            other => panic!("unexpected event: {other:?}"),
        }
    }

    #[tokio::test]
    async fn missing_request_id_is_a_command_error() {
        let rpc = StubMsgRpc;
        let metrics = test_metrics();
        let limiter = CommandLimiter::disabled();
        let ctx = context(&rpc, &metrics, &limiter);
        let mut frame = frame(ws::client_frame::Command::Heartbeat(ws::Heartbeat {}));
        frame.request_id.clear();
        let event = execute(&ctx, frame).await;
        match event.event.expect("event") {
            ws::server_event::Event::CommandAck(ack) => {
                assert_eq!(ack.status, STATUS_ERROR);
                assert_eq!(ack.command, COMMAND_HEARTBEAT);
                assert_eq!(
                    ack.error.as_ref().expect("error").code,
                    CODE_VALIDATION_ERROR
                );
                assert_eq!(
                    ack.error.as_ref().expect("error").message,
                    "request_id is required"
                );
            }
            other => panic!("unexpected event: {other:?}"),
        }
    }

    #[tokio::test]
    async fn empty_oneof_is_a_protocol_error_event() {
        let rpc = StubMsgRpc;
        let metrics = test_metrics();
        let limiter = CommandLimiter::disabled();
        let ctx = context(&rpc, &metrics, &limiter);
        let event = execute(
            &ctx,
            ws::ClientFrame {
                request_id: "req-1".to_owned(),
                trace_id: String::new(),
                command: None,
            },
        )
        .await;
        match event.event.expect("event") {
            ws::server_event::Event::Error(error) => {
                assert_eq!(error.code, CODE_VALIDATION_ERROR);
                assert_eq!(error.message, "type is required");
            }
            other => panic!("unexpected event: {other:?}"),
        }
    }

    #[tokio::test]
    async fn unknown_command_is_rejected_without_an_rpc_call() {
        let rpc = StubMsgRpc;
        let metrics = test_metrics();
        let limiter = CommandLimiter::disabled();
        let ctx = context(&rpc, &metrics, &limiter);
        let event = execute(
            &ctx,
            frame(ws::client_frame::Command::Raw(ws::RawCommand {
                command: "future_command".to_owned(),
                payload_json: "{}".to_owned(),
            })),
        )
        .await;
        match event.event.expect("event") {
            ws::server_event::Event::CommandAck(ack) => {
                assert_eq!(ack.status, STATUS_ERROR);
                assert_eq!(ack.command, "future_command");
                assert_eq!(ack.error.expect("error").code, CODE_VALIDATION_ERROR);
            }
            other => panic!("unexpected event: {other:?}"),
        }
    }

    #[tokio::test]
    async fn rate_limited_commands_get_a_rate_limited_error() {
        let rpc = StubMsgRpc;
        let metrics = test_metrics();
        let limiter = CommandLimiter::new(1, 1);
        let ctx = context(&rpc, &metrics, &limiter);
        let heartbeat = || frame(ws::client_frame::Command::Heartbeat(ws::Heartbeat {}));

        let first = execute(&ctx, heartbeat()).await;
        assert!(matches!(
            first.event,
            Some(ws::server_event::Event::HeartbeatAck(_))
        ));
        let second = execute(&ctx, heartbeat()).await;
        match second.event.expect("event") {
            ws::server_event::Event::CommandAck(ack) => {
                assert_eq!(ack.status, STATUS_ERROR);
                assert_eq!(ack.error.expect("error").code, CODE_RATE_LIMITED);
            }
            other => panic!("unexpected event: {other:?}"),
        }
    }
}
