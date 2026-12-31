//! End-to-end Phase A command proxy tests.
//!
//! A real `wsfanout` process (axum WebSocket + tonic) talks to a mock messages
//! gRPC server over loopback. Every test drives a real WS client through the
//! binary `ws.v1` wire format, so the assertions cover parsing, the gRPC hop,
//! ACK mapping, error mapping and the rate limiter together.

use std::collections::VecDeque;
use std::net::SocketAddr;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use futures_util::{SinkExt, StreamExt};
use prost::Message as ProstMessage;
use tokio::net::TcpListener;
use tokio_stream::wrappers::TcpListenerStream;
use tokio_tungstenite::tungstenite::client::IntoClientRequest;
use tokio_tungstenite::tungstenite::http::{HeaderValue, StatusCode};
use tokio_tungstenite::tungstenite::Message as WsMessage;
use tokio_tungstenite::{connect_async, MaybeTlsStream, WebSocketStream};
use tonic::transport::Server;
use tonic::{Request, Response, Status};

use wsfanout::auth::{encode_access_token, Claims};
use wsfanout::config::Config;
use wsfanout::protocol::msg::msg_server::{Msg, MsgServer};
use wsfanout::protocol::{self, msg, ws};
use wsfanout::server::WsFanoutServer;

const SECRET: &str = "integration-secret";

type Socket = WebSocketStream<MaybeTlsStream<tokio::net::TcpStream>>;

/// Buffered WS client: one server frame may carry several events (a burst of
/// command ACKs is deliberately coalesced), so tests must not assume one event
/// per frame.
struct Client {
    socket: Socket,
    pending: VecDeque<ws::ServerEvent>,
}

#[derive(Default)]
struct MockState {
    sends: Mutex<Vec<msg::SendMessageRequest>>,
    pulls: Mutex<Vec<msg::PullMessagesRequest>>,
    seqs: Mutex<Vec<msg::GetConversationsSeqStateRequest>>,
    marks: Mutex<Vec<msg::MarkConversationAsReadRequest>>,
}

#[derive(Clone, Default)]
struct MockMsg {
    state: Arc<MockState>,
}

#[tonic::async_trait]
impl Msg for MockMsg {
    async fn send_message(
        &self,
        request: Request<msg::SendMessageRequest>,
    ) -> Result<Response<msg::SendMessageResponse>, Status> {
        let request = request.into_inner();
        self.state
            .sends
            .lock()
            .expect("sends lock")
            .push(request.clone());
        if request.client_msg_id == "fail-invalid" {
            return Err(Status::invalid_argument("client_msg_id is invalid"));
        }
        Ok(Response::new(msg::SendMessageResponse {
            message: Some(msg::Message {
                server_msg_id: "server-1".to_owned(),
                client_msg_id: request.client_msg_id,
                conversation_id: "single:user-1:user-2".to_owned(),
                seq: 42,
                sender_id: request.sender_id,
                receiver_id: request.receiver_id,
                chat_type: request.chat_type,
                content_type: request.content_type,
                content: request.content,
                message_origin: "human".to_owned(),
                send_time: 100,
                created_at: 200,
                ..msg::Message::default()
            }),
            deduplicated: false,
        }))
    }

    async fn pull_messages(
        &self,
        request: Request<msg::PullMessagesRequest>,
    ) -> Result<Response<msg::PullMessagesResponse>, Status> {
        let request = request.into_inner();
        self.state
            .pulls
            .lock()
            .expect("pulls lock")
            .push(request.clone());
        if request.conversation_id == "fail-forbidden" {
            return Err(Status::permission_denied(
                "not a member of this conversation",
            ));
        }
        Ok(Response::new(msg::PullMessagesResponse {
            messages: vec![
                msg::Message {
                    server_msg_id: "server-1".to_owned(),
                    conversation_id: request.conversation_id.clone(),
                    seq: request.from_seq,
                    sender_id: "user-2".to_owned(),
                    content_type: "text".to_owned(),
                    content: "one".to_owned(),
                    ..msg::Message::default()
                },
                msg::Message {
                    server_msg_id: "server-2".to_owned(),
                    conversation_id: request.conversation_id.clone(),
                    seq: request.from_seq + 1,
                    sender_id: "user-2".to_owned(),
                    content_type: "text".to_owned(),
                    content: "two".to_owned(),
                    ..msg::Message::default()
                },
            ],
            is_end: true,
            next_seq: request.to_seq + 1,
        }))
    }

    async fn get_conversations_seq_state(
        &self,
        request: Request<msg::GetConversationsSeqStateRequest>,
    ) -> Result<Response<msg::GetConversationsSeqStateResponse>, Status> {
        let request = request.into_inner();
        self.state
            .seqs
            .lock()
            .expect("seqs lock")
            .push(request.clone());
        if request
            .conversation_ids
            .iter()
            .any(|id| id == "fail-unauthenticated")
        {
            return Err(Status::unauthenticated("token session is not active"));
        }
        let states = request
            .conversation_ids
            .iter()
            .map(|conversation_id| msg::ConversationSeqState {
                conversation_id: conversation_id.clone(),
                max_seq: 9,
                has_read_seq: 3,
                unread_count: 6,
                max_seq_time: 1_000,
                last_message: Some(msg::Message {
                    server_msg_id: "server-last".to_owned(),
                    conversation_id: conversation_id.clone(),
                    seq: 9,
                    content_type: "text".to_owned(),
                    content: "last".to_owned(),
                    ..msg::Message::default()
                }),
            })
            .collect();
        Ok(Response::new(msg::GetConversationsSeqStateResponse {
            states,
        }))
    }

    async fn mark_conversation_as_read(
        &self,
        request: Request<msg::MarkConversationAsReadRequest>,
    ) -> Result<Response<msg::MarkConversationAsReadResponse>, Status> {
        let request = request.into_inner();
        self.state
            .marks
            .lock()
            .expect("marks lock")
            .push(request.clone());
        if request.conversation_id == "fail-not-found" {
            return Err(Status::not_found("conversation not found"));
        }
        Ok(Response::new(msg::MarkConversationAsReadResponse {
            conversation_id: request.conversation_id,
            has_read_seq: request.has_read_seq,
            max_seq: 9,
            unread_count: 0,
            updated: true,
        }))
    }

    async fn append_stream_message(
        &self,
        _request: Request<msg::AppendStreamMessageRequest>,
    ) -> Result<Response<msg::AppendStreamMessageResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn get_last_message_by_convs(
        &self,
        _request: Request<msg::GetLastMessageByConvsRequest>,
    ) -> Result<Response<msg::GetLastMessageByConvsResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn get_max_seqs(
        &self,
        _request: Request<msg::GetMaxSeqsRequest>,
    ) -> Result<Response<msg::GetMaxSeqsResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn get_has_read_seqs(
        &self,
        _request: Request<msg::GetHasReadSeqsRequest>,
    ) -> Result<Response<msg::GetHasReadSeqsResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn get_message_ref(
        &self,
        _request: Request<msg::GetMessageRefRequest>,
    ) -> Result<Response<msg::GetMessageRefResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn revoke_message(
        &self,
        _request: Request<msg::RevokeMessageRequest>,
    ) -> Result<Response<msg::RevokeMessageResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn delete_messages(
        &self,
        _request: Request<msg::DeleteMessagesRequest>,
    ) -> Result<Response<msg::DeleteMessagesResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn clear_conversation_messages(
        &self,
        _request: Request<msg::ClearConversationMessagesRequest>,
    ) -> Result<Response<msg::ClearConversationMessagesResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn get_server_time(
        &self,
        _request: Request<msg::GetServerTimeRequest>,
    ) -> Result<Response<msg::GetServerTimeResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn admin_get_conversation_messages(
        &self,
        _request: Request<msg::AdminGetConversationMessagesRequest>,
    ) -> Result<Response<msg::AdminGetConversationMessagesResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn admin_replay_agent_message(
        &self,
        _request: Request<msg::AdminReplayAgentMessageRequest>,
    ) -> Result<Response<msg::AdminReplayAgentMessageResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn admin_get_message_stats(
        &self,
        _request: Request<msg::AdminGetMessageStatsRequest>,
    ) -> Result<Response<msg::AdminGetMessageStatsResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }

    async fn admin_list_recent_conversations(
        &self,
        _request: Request<msg::AdminListRecentConversationsRequest>,
    ) -> Result<Response<msg::AdminListRecentConversationsResponse>, Status> {
        Err(Status::unimplemented("mock"))
    }
}

async fn start_mock() -> (SocketAddr, Arc<MockState>) {
    let listener = TcpListener::bind("127.0.0.1:0")
        .await
        .expect("bind mock messages");
    let addr = listener.local_addr().expect("mock addr");
    let state = Arc::new(MockState::default());
    let service = MockMsg {
        state: state.clone(),
    };
    tokio::spawn(async move {
        Server::builder()
            .add_service(MsgServer::new(service))
            .serve_with_incoming(TcpListenerStream::new(listener))
            .await
            .expect("mock messages server");
    });
    (addr, state)
}

async fn start_server(msg_rpc_addr: &str, tune: impl FnOnce(&mut Config)) -> WsFanoutServer {
    let mut config = Config::default();
    config.server.listen = "127.0.0.1:0".to_owned();
    config.server.grpc_listen = "127.0.0.1:0".to_owned();
    config.server.instance_id = "wsfanout-it".to_owned();
    config.auth.jwt_secret = SECRET.to_owned();
    config.redis.addr.clear();
    config.fanout.coalesce_window_ms = 1;
    config.server.shutdown_timeout_seconds = 5;
    config.msg_rpc.addr = msg_rpc_addr.to_owned();
    config.msg_rpc.timeout_ms = 2_000;
    tune(&mut config);
    WsFanoutServer::start(config).await.expect("start wsfanout")
}

async fn connect(server: &WsFanoutServer, user_id: &str) -> Client {
    let claims = Claims::access(
        user_id,
        "alice",
        format!("jti-{user_id}"),
        "web",
        Duration::from_secs(60),
    );
    let token = encode_access_token(SECRET, &claims).expect("token");
    let url = format!("ws://{}/ws?token={token}", server.http_addr);
    let mut request = url.into_client_request().expect("request");
    request.headers_mut().insert(
        "Sec-WebSocket-Protocol",
        HeaderValue::from_static(protocol::SUBPROTOCOL),
    );
    let (socket, response) = connect_async(request).await.expect("websocket connect");
    assert_eq!(response.status(), StatusCode::SWITCHING_PROTOCOLS);
    Client {
        socket,
        pending: VecDeque::new(),
    }
}

fn encode(frame: &ws::ClientFrame) -> Vec<u8> {
    let payload = frame.encode_to_vec();
    let mut bytes = Vec::with_capacity(4 + payload.len());
    bytes.extend_from_slice(&(payload.len() as u32).to_be_bytes());
    bytes.extend_from_slice(&payload);
    bytes
}

async fn send(client: &mut Client, frame: ws::ClientFrame) {
    client
        .socket
        .send(WsMessage::Binary(encode(&frame).into()))
        .await
        .expect("send frame");
}

async fn next_event(client: &mut Client) -> ws::ServerEvent {
    loop {
        if let Some(event) = client.pending.pop_front() {
            return event;
        }
        let message = tokio::time::timeout(Duration::from_secs(5), client.socket.next())
            .await
            .expect("event timeout")
            .expect("stream ended")
            .expect("websocket message");
        match message {
            WsMessage::Binary(data) => {
                let frame = protocol::decode_server_frame(&data).expect("decode frame");
                client.pending.extend(frame.events);
            }
            other => panic!("expected binary frame, got {other:?}"),
        }
    }
}

fn client_frame(
    request_id: &str,
    trace_id: &str,
    command: ws::client_frame::Command,
) -> ws::ClientFrame {
    ws::ClientFrame {
        request_id: request_id.to_owned(),
        trace_id: trace_id.to_owned(),
        command: Some(command),
    }
}

fn send_command(
    request_id: &str,
    chat_type: &str,
    receiver_id: &str,
    content: &str,
) -> ws::ClientFrame {
    client_frame(
        request_id,
        "trace-send",
        ws::client_frame::Command::SendMessage(ws::SendMessageCommand {
            chat_type: chat_type.to_owned(),
            receiver_id: receiver_id.to_owned(),
            group_id: String::new(),
            client_msg_id: format!("client-{request_id}"),
            content_type: "text".to_owned(),
            content: content.to_owned(),
        }),
    )
}

fn command_ack(event: ws::ServerEvent) -> ws::CommandAck {
    match event.event.expect("event") {
        ws::server_event::Event::CommandAck(ack) => ack,
        other => panic!("expected command_ack, got {other:?}"),
    }
}

async fn shutdown(server: WsFanoutServer) {
    tokio::time::timeout(Duration::from_secs(10), server.shutdown())
        .await
        .expect("shutdown completes");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn send_pull_seqs_and_mark_read_map_responses_and_force_the_jwt_sender() {
    let (mock_addr, mock_state) = start_mock().await;
    let server = start_server(&mock_addr.to_string(), |_| {}).await;
    let mut socket = connect(&server, "user-1").await;

    send(
        &mut socket,
        send_command("req-send", "single", "user-2", "hello"),
    )
    .await;
    let ack = command_ack(next_event(&mut socket).await);
    assert_eq!(ack.request_id, "req-send");
    assert_eq!(ack.trace_id, "trace-send");
    assert_eq!(ack.command, "send_message");
    assert_eq!(ack.status, "ok");
    assert!(ack.error.is_none());
    match ack.result.expect("result") {
        ws::command_ack::Result::SendMessage(send) => {
            let message = send.message.expect("message");
            assert_eq!(message.server_msg_id, "server-1");
            assert_eq!(message.client_msg_id, "client-req-send");
            assert_eq!(message.conversation_id, "single:user-1:user-2");
            assert_eq!(message.seq, 42);
            assert_eq!(message.sender_id, "user-1");
            assert_eq!(message.content, "hello");
            assert!(!send.deduplicated);
        }
        other => panic!("unexpected result: {other:?}"),
    }
    {
        let requests = mock_state.sends.lock().expect("sends lock");
        assert_eq!(requests.len(), 1);
        // The client cannot spoof a sender: messages always sees the JWT user.
        assert_eq!(requests[0].sender_id, "user-1");
        assert_eq!(requests[0].receiver_id, "user-2");
        assert_eq!(requests[0].chat_type, "single");
        assert_eq!(requests[0].content, "hello");
    }

    send(
        &mut socket,
        client_frame(
            "req-pull",
            "trace-pull",
            ws::client_frame::Command::PullMessages(ws::PullMessagesCommand {
                conversation_id: "single:user-1:user-2".to_owned(),
                from_seq: 1,
                to_seq: 10,
                limit: 20,
                order: "asc".to_owned(),
            }),
        ),
    )
    .await;
    let ack = command_ack(next_event(&mut socket).await);
    assert_eq!(ack.command, "pull_messages");
    assert_eq!(ack.status, "ok");
    match ack.result.expect("result") {
        ws::command_ack::Result::PullMessages(pull) => {
            assert_eq!(pull.messages.len(), 2);
            assert_eq!(pull.messages[1].content, "two");
            assert_eq!(pull.messages[1].seq, 2);
            assert!(pull.is_end);
            assert_eq!(pull.next_seq, 11);
        }
        other => panic!("unexpected result: {other:?}"),
    }
    {
        let requests = mock_state.pulls.lock().expect("pulls lock");
        assert_eq!(requests.len(), 1);
        assert_eq!(requests[0].user_id, "user-1");
        assert_eq!(requests[0].conversation_id, "single:user-1:user-2");
        assert_eq!(requests[0].from_seq, 1);
        assert_eq!(requests[0].to_seq, 10);
        assert_eq!(requests[0].limit, 20);
        assert_eq!(requests[0].order, "asc");
    }

    send(
        &mut socket,
        client_frame(
            "req-seqs",
            "",
            ws::client_frame::Command::GetConversationSeqs(ws::GetConversationSeqsCommand {
                conversation_ids: vec!["c1".to_owned(), "c2".to_owned()],
            }),
        ),
    )
    .await;
    let ack = command_ack(next_event(&mut socket).await);
    assert_eq!(ack.command, "get_conversation_seqs");
    match ack.result.expect("result") {
        ws::command_ack::Result::GetConversationSeqs(seqs) => {
            assert_eq!(seqs.states.len(), 2);
            assert_eq!(seqs.states[0].conversation_id, "c1");
            assert_eq!(seqs.states[0].max_seq, 9);
            assert_eq!(seqs.states[0].has_read_seq, 3);
            assert_eq!(seqs.states[0].unread_count, 6);
            assert_eq!(seqs.states[0].max_seq_time, 1_000);
            let last = seqs.states[0].last_message.as_ref().expect("last message");
            assert_eq!(last.server_msg_id, "server-last");
            assert_eq!(last.seq, 9);
        }
        other => panic!("unexpected result: {other:?}"),
    }
    {
        let requests = mock_state.seqs.lock().expect("seqs lock");
        assert_eq!(requests[0].user_id, "user-1");
        assert_eq!(requests[0].conversation_ids, vec!["c1", "c2"]);
    }

    send(
        &mut socket,
        client_frame(
            "req-mark",
            "",
            ws::client_frame::Command::MarkConversationRead(ws::MarkConversationReadCommand {
                conversation_id: "c1".to_owned(),
                has_read_seq: 7,
            }),
        ),
    )
    .await;
    let ack = command_ack(next_event(&mut socket).await);
    assert_eq!(ack.command, "mark_conversation_read");
    match ack.result.expect("result") {
        ws::command_ack::Result::MarkConversationRead(mark) => {
            assert_eq!(mark.conversation_id, "c1");
            assert_eq!(mark.has_read_seq, 7);
            assert_eq!(mark.max_seq, 9);
            assert_eq!(mark.unread_count, 0);
            assert!(mark.updated);
        }
        other => panic!("unexpected result: {other:?}"),
    }
    {
        let requests = mock_state.marks.lock().expect("marks lock");
        assert_eq!(requests[0].user_id, "user-1");
        assert_eq!(requests[0].has_read_seq, 7);
    }

    shutdown(server).await;
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn grpc_statuses_map_to_the_go_frontend_error_codes() {
    let (mock_addr, _mock_state) = start_mock().await;
    let server = start_server(&mock_addr.to_string(), |_| {}).await;
    let mut socket = connect(&server, "user-1").await;

    send(
        &mut socket,
        client_frame(
            "req-invalid",
            "",
            ws::client_frame::Command::SendMessage(ws::SendMessageCommand {
                chat_type: "single".to_owned(),
                receiver_id: "user-2".to_owned(),
                group_id: String::new(),
                client_msg_id: "fail-invalid".to_owned(),
                content_type: "text".to_owned(),
                content: "boom".to_owned(),
            }),
        ),
    )
    .await;
    let ack = command_ack(next_event(&mut socket).await);
    assert_eq!(ack.status, "error");
    let error = ack.error.expect("error");
    assert_eq!(error.code, "VALIDATION_ERROR");
    assert_eq!(error.message, "client_msg_id is invalid");

    send(
        &mut socket,
        client_frame(
            "req-forbidden",
            "",
            ws::client_frame::Command::PullMessages(ws::PullMessagesCommand {
                conversation_id: "fail-forbidden".to_owned(),
                from_seq: 0,
                to_seq: 0,
                limit: 10,
                order: String::new(),
            }),
        ),
    )
    .await;
    let ack = command_ack(next_event(&mut socket).await);
    let error = ack.error.expect("error");
    assert_eq!(error.code, "FORBIDDEN");
    assert_eq!(error.message, "not a member of this conversation");

    send(
        &mut socket,
        client_frame(
            "req-unauthenticated",
            "",
            ws::client_frame::Command::GetConversationSeqs(ws::GetConversationSeqsCommand {
                conversation_ids: vec!["fail-unauthenticated".to_owned()],
            }),
        ),
    )
    .await;
    let ack = command_ack(next_event(&mut socket).await);
    let error = ack.error.expect("error");
    assert_eq!(error.code, "UNAUTHORIZED");

    shutdown(server).await;
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn protocol_and_command_errors_keep_the_connection_usable() {
    let (mock_addr, _mock_state) = start_mock().await;
    let server = start_server(&mock_addr.to_string(), |_| {}).await;
    let mut socket = connect(&server, "user-1").await;

    // Short frame: fails the length-prefix/protobuf decode before any command.
    socket
        .socket
        .send(WsMessage::Binary(vec![0, 0, 0, 9, 1].into()))
        .await
        .expect("send malformed frame");
    let event = next_event(&mut socket).await;
    match event.event.expect("event") {
        ws::server_event::Event::Error(error) => {
            assert_eq!(error.code, "VALIDATION_ERROR");
            assert_eq!(error.message, "binary frame is invalid");
        }
        other => panic!("expected protocol error, got {other:?}"),
    }

    send(
        &mut socket,
        client_frame(
            "req-unknown",
            "",
            ws::client_frame::Command::Raw(ws::RawCommand {
                command: "future_command".to_owned(),
                payload_json: "{}".to_owned(),
            }),
        ),
    )
    .await;
    let ack = command_ack(next_event(&mut socket).await);
    assert_eq!(ack.command, "future_command");
    assert_eq!(ack.status, "error");
    assert_eq!(ack.error.expect("error").code, "VALIDATION_ERROR");

    // Still connected: a heartbeat is answered locally as a HeartbeatAck.
    send(
        &mut socket,
        client_frame(
            "req-heartbeat",
            "trace-heartbeat",
            ws::client_frame::Command::Heartbeat(ws::Heartbeat {}),
        ),
    )
    .await;
    match next_event(&mut socket).await.event.expect("event") {
        ws::server_event::Event::HeartbeatAck(ack) => {
            assert_eq!(ack.request_id, "req-heartbeat");
            assert_eq!(ack.trace_id, "trace-heartbeat");
            assert_eq!(ack.user_id, "user-1");
            assert_eq!(ack.instance_id, "wsfanout-it");
            assert!(!ack.connection_id.is_empty());
            assert!(ack.server_time > 0);
        }
        other => panic!("expected heartbeat_ack, got {other:?}"),
    }

    shutdown(server).await;
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn command_responses_preserve_request_order() {
    let (mock_addr, mock_state) = start_mock().await;
    let server = start_server(&mock_addr.to_string(), |_| {}).await;
    let mut socket = connect(&server, "user-1").await;

    for index in 0..8 {
        send(
            &mut socket,
            client_frame(
                &format!("req-{index}"),
                "",
                ws::client_frame::Command::PullMessages(ws::PullMessagesCommand {
                    conversation_id: format!("c{index}"),
                    from_seq: index,
                    to_seq: index,
                    limit: 1,
                    order: String::new(),
                }),
            ),
        )
        .await;
    }
    for index in 0..8 {
        let ack = command_ack(next_event(&mut socket).await);
        assert_eq!(ack.request_id, format!("req-{index}"));
        assert_eq!(ack.command, "pull_messages");
        match ack.result.expect("result") {
            ws::command_ack::Result::PullMessages(pull) => {
                assert_eq!(pull.messages[0].conversation_id, format!("c{index}"));
            }
            other => panic!("unexpected result: {other:?}"),
        }
    }
    {
        let requests = mock_state.pulls.lock().expect("pulls lock");
        let order: Vec<_> = requests
            .iter()
            .map(|request| request.conversation_id.as_str())
            .collect();
        assert_eq!(order, vec!["c0", "c1", "c2", "c3", "c4", "c5", "c6", "c7"]);
    }

    shutdown(server).await;
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn rate_limiter_rejects_commands_above_burst() {
    let (mock_addr, _mock_state) = start_mock().await;
    let server = start_server(&mock_addr.to_string(), |config| {
        config.commands.rate_limit_per_second = 1;
        config.commands.rate_limit_burst = 1;
    })
    .await;
    let mut socket = connect(&server, "user-1").await;

    for request_id in ["req-1", "req-2"] {
        send(
            &mut socket,
            client_frame(
                request_id,
                "",
                ws::client_frame::Command::Heartbeat(ws::Heartbeat {}),
            ),
        )
        .await;
    }

    match next_event(&mut socket).await.event.expect("event") {
        ws::server_event::Event::HeartbeatAck(ack) => {
            assert_eq!(ack.request_id, "req-1");
        }
        other => panic!("expected first heartbeat ack, got {other:?}"),
    }
    let ack = command_ack(next_event(&mut socket).await);
    assert_eq!(ack.request_id, "req-2");
    assert_eq!(ack.command, "heartbeat");
    assert_eq!(ack.status, "error");
    let error = ack.error.expect("error");
    assert_eq!(error.code, "RATE_LIMITED");
    assert_eq!(error.message, "command rate limit exceeded");

    shutdown(server).await;
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn unresponsive_msg_rpc_maps_to_internal_without_closing_the_socket() {
    // Hold a listening socket but never accept/serve HTTP/2. The gRPC call then
    // hits the per-command deadline; this is deterministic and also exercises
    // the timeout path (the unit test covers the Unavailable status mapping).
    let listener = TcpListener::bind("127.0.0.1:0")
        .await
        .expect("reserve port");
    let dead_addr = listener.local_addr().expect("dead addr");

    let server = start_server(&dead_addr.to_string(), |config| {
        config.msg_rpc.timeout_ms = 300;
    })
    .await;
    let mut socket = connect(&server, "user-1").await;

    send(
        &mut socket,
        client_frame(
            "req-down",
            "",
            ws::client_frame::Command::PullMessages(ws::PullMessagesCommand {
                conversation_id: "c1".to_owned(),
                from_seq: 0,
                to_seq: 0,
                limit: 10,
                order: String::new(),
            }),
        ),
    )
    .await;
    let ack = command_ack(next_event(&mut socket).await);
    assert_eq!(ack.status, "error");
    assert_eq!(ack.error.expect("error").code, "INTERNAL");

    // A failed RPC must not tear down the WebSocket.
    send(
        &mut socket,
        client_frame(
            "req-heartbeat",
            "",
            ws::client_frame::Command::Heartbeat(ws::Heartbeat {}),
        ),
    )
    .await;
    assert!(matches!(
        next_event(&mut socket).await.event,
        Some(ws::server_event::Event::HeartbeatAck(_))
    ));

    shutdown(server).await;
}
