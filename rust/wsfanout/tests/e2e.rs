//! End-to-end test: authenticated WebSocket clients receive a gRPC
//! `BatchPushEvents` push over the exact binary wire format.

use std::time::Duration;

use futures_util::{SinkExt, StreamExt};
use tokio_tungstenite::connect_async;
use tokio_tungstenite::tungstenite::client::IntoClientRequest;
use tokio_tungstenite::tungstenite::http::{HeaderValue, StatusCode};
use tokio_tungstenite::tungstenite::Message;
use tonic::Request;
use wsfanout::auth::{encode_access_token, Claims};
use wsfanout::config::Config;
use wsfanout::protocol::gateway::gateway_service_client::GatewayServiceClient;
use wsfanout::protocol::gateway::{BatchPushEventsReq, PushEvent};
use wsfanout::protocol::{self, ws};
use wsfanout::server::WsFanoutServer;

async fn connect_client(
    http_addr: std::net::SocketAddr,
    token: &str,
) -> tokio_tungstenite::WebSocketStream<tokio_tungstenite::MaybeTlsStream<tokio::net::TcpStream>> {
    let url = format!("ws://{http_addr}/ws?token={token}");
    let mut request = url.into_client_request().expect("request");
    request.headers_mut().insert(
        "Sec-WebSocket-Protocol",
        HeaderValue::from_static(protocol::SUBPROTOCOL),
    );
    let (socket, response) = connect_async(request).await.expect("websocket connect");
    assert_eq!(response.status(), StatusCode::SWITCHING_PROTOCOLS);
    socket
}

async fn next_frame(
    socket: &mut tokio_tungstenite::WebSocketStream<
        tokio_tungstenite::MaybeTlsStream<tokio::net::TcpStream>,
    >,
) -> ws::ServerFrame {
    let message = tokio::time::timeout(Duration::from_secs(3), socket.next())
        .await
        .expect("frame timeout")
        .expect("stream ended")
        .expect("websocket message");
    match message {
        Message::Binary(data) => protocol::decode_server_frame(&data).expect("decode frame"),
        other => panic!("expected binary frame, got {other:?}"),
    }
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn grpc_push_reaches_every_local_connection() {
    let mut config = Config::default();
    config.server.listen = "127.0.0.1:0".to_owned();
    config.server.grpc_listen = "127.0.0.1:0".to_owned();
    config.auth.jwt_secret = "integration-secret".to_owned();
    config.redis.addr.clear();
    config.server.shutdown_timeout_seconds = 5;
    config.fanout.coalesce_window_ms = 1;

    let server = WsFanoutServer::start(config).await.expect("start server");
    let claims = Claims::access(
        "user-1",
        "alice",
        "jti-integration",
        "web",
        Duration::from_secs(60),
    );
    let token = encode_access_token("integration-secret", &claims).expect("token");

    let mut first = connect_client(server.http_addr, &token).await;
    let mut second = connect_client(server.http_addr, &token).await;

    for _ in 0..200 {
        if server.state().registry.active_connections() == 2 {
            break;
        }
        tokio::time::sleep(Duration::from_millis(10)).await;
    }
    assert_eq!(
        server.state().registry.active_connections(),
        2,
        "both websocket connections are registered"
    );

    let mut client = GatewayServiceClient::connect(format!("http://{}", server.grpc_addr))
        .await
        .expect("grpc connect");
    let push = PushEvent {
        event_type: "message_received".to_owned(),
        conversation_id: "conversation-1".to_owned(),
        push_to_user_ids: vec!["user-1".to_owned()],
        event_json: br#"{"type":"message_received","data":{"server_msg_id":"server-1","conversation_id":"conversation-1","seq":9,"sender_id":"user-2","content_type":"text","content":"hello over grpc"}}"#.to_vec(),
        trace_id: "trace-integration".to_owned(),
    };
    let response = client
        .batch_push_events(Request::new(BatchPushEventsReq { events: vec![push] }))
        .await
        .expect("push")
        .into_inner();
    assert_eq!(response.results.len(), 1);
    assert_eq!(response.results[0].recipients.len(), 1);
    assert_eq!(response.results[0].recipients[0].status, "delivered");

    for socket in [&mut first, &mut second] {
        let frame = next_frame(socket).await;
        assert_eq!(frame.events.len(), 1, "one event per single-event flush");
        match frame.events[0].event.as_ref().expect("event") {
            ws::server_event::Event::MessageReceived(message) => {
                assert_eq!(message.server_msg_id, "server-1");
                assert_eq!(message.seq, 9);
                assert_eq!(message.content, "hello over grpc");
                assert_eq!(message.conversation_id, "conversation-1");
                assert_eq!(message.trace_id, "trace-integration");
            }
            other => panic!("unexpected event: {other:?}"),
        }
    }

    tokio::time::timeout(Duration::from_secs(10), server.shutdown())
        .await
        .expect("shutdown completes");

    for socket in [&mut first, &mut second] {
        let message = tokio::time::timeout(Duration::from_secs(2), socket.next())
            .await
            .expect("close frame timeout")
            .expect("stream ended")
            .expect("close message");
        assert!(
            matches!(message, Message::Close(_)),
            "shutdown must close the websocket, got {message:?}"
        );
    }
}

#[tokio::test(flavor = "multi_thread", worker_threads = 2)]
async fn invalid_token_is_rejected_before_upgrade() {
    let mut config = Config::default();
    config.server.listen = "127.0.0.1:0".to_owned();
    config.server.grpc_listen = "127.0.0.1:0".to_owned();
    config.auth.jwt_secret = "integration-secret".to_owned();
    config.redis.addr.clear();
    config.server.shutdown_timeout_seconds = 5;

    let server = WsFanoutServer::start(config).await.expect("start server");
    let url = format!("ws://{}/ws?token=not-a-jwt", server.http_addr);
    let mut request = url.into_client_request().expect("request");
    request.headers_mut().insert(
        "Sec-WebSocket-Protocol",
        HeaderValue::from_static(protocol::SUBPROTOCOL),
    );
    let error = connect_async(request)
        .await
        .expect_err("invalid token must not upgrade");
    match error {
        tokio_tungstenite::tungstenite::Error::Http(response) => {
            assert_eq!(response.status(), StatusCode::UNAUTHORIZED);
        }
        other => panic!("unexpected websocket error: {other:?}"),
    }

    tokio::time::timeout(Duration::from_secs(10), server.shutdown())
        .await
        .expect("shutdown completes");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 2)]
async fn websocket_ping_gets_a_pong() {
    let mut config = Config::default();
    config.server.listen = "127.0.0.1:0".to_owned();
    config.server.grpc_listen = "127.0.0.1:0".to_owned();
    config.auth.jwt_secret = "integration-secret".to_owned();
    config.redis.addr.clear();
    config.server.shutdown_timeout_seconds = 5;

    let server = WsFanoutServer::start(config).await.expect("start server");
    let claims = Claims::access(
        "user-ping",
        "alice",
        "jti-ping",
        "web",
        Duration::from_secs(60),
    );
    let token = encode_access_token("integration-secret", &claims).expect("token");
    let socket = connect_client(server.http_addr, &token).await;
    let (mut sink, mut stream) = socket.split();

    sink.send(Message::Ping(bytes::Bytes::from_static(b"ping-payload")))
        .await
        .expect("send ping");
    let message = tokio::time::timeout(Duration::from_secs(2), stream.next())
        .await
        .expect("pong timeout")
        .expect("stream ended")
        .expect("pong message");
    match message {
        Message::Pong(payload) => assert_eq!(payload.as_ref(), b"ping-payload"),
        other => panic!("expected pong, got {other:?}"),
    }

    tokio::time::timeout(Duration::from_secs(10), server.shutdown())
        .await
        .expect("shutdown completes");
}
