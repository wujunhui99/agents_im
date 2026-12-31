//! Wire protocol: `ws.v1` binary frames and the mapping from
//! `gateway.v1.PushEvent` (`delivery.Event` JSON) to `ws.v1.ServerEvent`.
//!
//! Wire format (identical to the Go gateway):
//!
//! ```text
//! one WebSocket binary message = u32 big-endian length N + N bytes ws.v1.ServerFrame
//! ```

use std::sync::Arc;

use prost::Message as ProstMessage;
use serde::Deserialize;

#[allow(clippy::large_enum_variant)]
pub mod gateway {
    tonic::include_proto!("gateway.v1");
}

#[allow(clippy::large_enum_variant)]
pub mod ws {
    tonic::include_proto!("ws.v1");
}

/// `msg.v1` command RPC contract (Phase A). Generated from the same vendored
/// `agents_im_protocol` tag as `ws.v1`, so field numbers match messages.
#[allow(clippy::large_enum_variant)]
pub mod msg {
    tonic::include_proto!("msg.v1");
}

/// WebSocket subprotocol negotiated for the binary protobuf wire.
pub const SUBPROTOCOL: &str = "agents-im.ws.v1";
pub const LENGTH_PREFIX_BYTES: usize = 4;
/// Go gateway caps one frame at 1 MiB (payload, excluding the prefix).
pub const DEFAULT_MAX_FRAME_BYTES: usize = 1 << 20;

/// `ServerFrame.events` is field 1, wire type 2 (length-delimited).
const SERVER_FRAME_EVENTS_KEY: u8 = (1 << 3) | 2;

#[derive(Debug, thiserror::Error)]
pub enum ProtocolError {
    #[error("server frame has no events")]
    EmptyFrame,
    #[error("frame payload is {size} bytes, above the {max} byte limit")]
    FrameTooLarge { size: usize, max: usize },
    #[error("frame is {0} bytes, shorter than the 4-byte length prefix")]
    FrameTooShort(usize),
    #[error("declared frame length {declared} does not match payload {actual}")]
    FrameLengthMismatch { declared: usize, actual: usize },
    #[error("protobuf decode failed: {0}")]
    Decode(#[from] prost::DecodeError),
    #[error("protobuf encode failed: {0}")]
    Encode(#[from] prost::EncodeError),
    #[error("event_json is not valid JSON: {0}")]
    EventJson(#[from] serde_json::Error),
    #[error("event_type is required")]
    MissingEventType,
}

/// Encode one coalesced `ServerFrame` without cloning each `ServerEvent`.
///
/// The frame payload is built directly: tag `0x0a` for field 1, varint length,
/// then the encoded `ServerEvent`. This is byte-identical to encoding
/// `ws::ServerFrame { events }` with prost and avoids one `ServerEvent` clone per
/// connection on the fanout path.
pub fn encode_server_frame(
    events: &[Arc<ws::ServerEvent>],
    max_frame_bytes: usize,
) -> Result<Vec<u8>, ProtocolError> {
    if events.is_empty() {
        return Err(ProtocolError::EmptyFrame);
    }

    let mut payload = Vec::with_capacity(64);
    for event in events {
        let len = event.encoded_len();
        payload.push(SERVER_FRAME_EVENTS_KEY);
        put_varint(len as u64, &mut payload);
        event.encode(&mut payload)?;
    }

    if payload.len() > max_frame_bytes {
        return Err(ProtocolError::FrameTooLarge {
            size: payload.len(),
            max: max_frame_bytes,
        });
    }

    let mut frame = Vec::with_capacity(LENGTH_PREFIX_BYTES + payload.len());
    frame.extend_from_slice(&(payload.len() as u32).to_be_bytes());
    frame.extend_from_slice(&payload);
    Ok(frame)
}

/// Decode one length-prefixed `ServerFrame` (used by tests and the bench client).
pub fn decode_server_frame(raw: &[u8]) -> Result<ws::ServerFrame, ProtocolError> {
    let payload = strip_length_prefix(raw)?;
    Ok(ws::ServerFrame::decode(payload)?)
}

/// Decode one length-prefixed `ClientFrame` (Phase 1 only validates the shape;
/// commands are deliberately not implemented yet).
pub fn decode_client_frame(raw: &[u8]) -> Result<ws::ClientFrame, ProtocolError> {
    let payload = strip_length_prefix(raw)?;
    Ok(ws::ClientFrame::decode(payload)?)
}

fn strip_length_prefix(raw: &[u8]) -> Result<&[u8], ProtocolError> {
    if raw.len() < LENGTH_PREFIX_BYTES {
        return Err(ProtocolError::FrameTooShort(raw.len()));
    }
    let mut length = [0u8; LENGTH_PREFIX_BYTES];
    length.copy_from_slice(&raw[..LENGTH_PREFIX_BYTES]);
    let declared = u32::from_be_bytes(length) as usize;
    if declared == 0 {
        return Err(ProtocolError::FrameTooShort(raw.len()));
    }
    if declared > DEFAULT_MAX_FRAME_BYTES {
        return Err(ProtocolError::FrameTooLarge {
            size: declared,
            max: DEFAULT_MAX_FRAME_BYTES,
        });
    }
    let actual = raw.len() - LENGTH_PREFIX_BYTES;
    if declared != actual {
        return Err(ProtocolError::FrameLengthMismatch { declared, actual });
    }
    Ok(&raw[LENGTH_PREFIX_BYTES..])
}

fn put_varint(mut value: u64, out: &mut Vec<u8>) {
    while value >= 0x80 {
        out.push((value as u8) | 0x80);
        value >>= 7;
    }
    out.push(value as u8);
}

/// `delivery.Event` JSON envelope: `{"type": "...", "data": {...}}`.
#[derive(Debug, Default, Deserialize)]
#[serde(default)]
struct DeliveryEvent {
    #[serde(rename = "type")]
    event_type: String,
    data: serde_json::Value,
}

/// `delivery.Message` JSON. Field names match the Go struct tags exactly.
#[derive(Debug, Default, Deserialize)]
#[serde(default)]
struct DeliveryMessage {
    server_msg_id: String,
    client_msg_id: String,
    conversation_id: String,
    seq: i64,
    sender_id: String,
    receiver_id: String,
    group_id: String,
    chat_type: String,
    content_type: String,
    content: String,
    content_metadata: Option<serde_json::Value>,
    message_origin: String,
    agent_account_id: String,
    trigger_server_msg_id: String,
    agent_run_id: String,
    allow_recursive_trigger: bool,
    send_time: i64,
    created_at: i64,
    trace_id: String,
    request_id: String,
    traceparent: String,
    tracestate: String,
}

/// Decode one `gateway.v1.PushEvent` into the `ws.v1.ServerEvent` shape the Go
/// gateway sends. `event_json` wins over the envelope fields, except that empty
/// `data.conversation_id` / `data.trace_id` fall back to the `PushEvent` fields;
/// that is exactly `decodePushEvent` in the Go gateway.
pub fn server_event_from_push_event(
    push: &gateway::PushEvent,
) -> Result<ws::ServerEvent, ProtocolError> {
    let decoded: DeliveryEvent = if push.event_json.is_empty() {
        DeliveryEvent::default()
    } else {
        let value: serde_json::Value = serde_json::from_slice(&push.event_json)?;
        if value.is_null() {
            DeliveryEvent::default()
        } else {
            serde_json::from_value(value)?
        }
    };

    let mut event_type = decoded.event_type.trim().to_owned();
    if event_type.is_empty() {
        event_type = push.event_type.trim().to_owned();
    }
    if event_type.is_empty() {
        return Err(ProtocolError::MissingEventType);
    }

    let data = decoded.data;
    let mut message: DeliveryMessage = if data.is_null() {
        DeliveryMessage::default()
    } else {
        serde_json::from_value(data.clone())?
    };
    if message.conversation_id.trim().is_empty() {
        message.conversation_id = push.conversation_id.clone();
    }
    if message.trace_id.trim().is_empty() {
        message.trace_id = push.trace_id.clone();
    }

    let proto_message = message_to_proto(&message);
    let event = match event_type.as_str() {
        "message_received" => ws::ServerEvent {
            event: Some(ws::server_event::Event::MessageReceived(proto_message)),
        },
        "message_delivered" => ws::ServerEvent {
            event: Some(ws::server_event::Event::MessageDelivered(proto_message)),
        },
        _ => {
            // Unknown delivery types keep the original data JSON so a binary
            // client sees the same semantic payload as the JSON path.
            let data_json = if data.is_null() {
                "null".to_owned()
            } else {
                serde_json::to_string(&data)?
            };
            ws::ServerEvent {
                event: Some(ws::server_event::Event::Raw(ws::RawEvent {
                    r#type: event_type,
                    data_json,
                })),
            }
        }
    };
    Ok(event)
}

fn message_to_proto(message: &DeliveryMessage) -> ws::Message {
    let content_metadata_json = match &message.content_metadata {
        Some(serde_json::Value::Object(map)) if !map.is_empty() => {
            serde_json::to_string(&serde_json::Value::Object(map.clone())).unwrap_or_default()
        }
        _ => String::new(),
    };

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
        content_metadata_json,
        message_origin: message.message_origin.clone(),
        agent_account_id: message.agent_account_id.clone(),
        trigger_server_msg_id: message.trigger_server_msg_id.clone(),
        agent_run_id: message.agent_run_id.clone(),
        allow_recursive_trigger: message.allow_recursive_trigger,
        send_time: message.send_time,
        created_at: message.created_at,
        trace_id: message.trace_id.clone(),
        request_id: message.request_id.clone(),
        traceparent: message.traceparent.clone(),
        tracestate: message.tracestate.clone(),
    }
}

/// Stable, low-cardinality metric label for a `ServerEvent`.
pub fn event_kind(event: &ws::ServerEvent) -> &'static str {
    match event.event.as_ref() {
        Some(ws::server_event::Event::MessageReceived(_)) => "message_received",
        Some(ws::server_event::Event::MessageDelivered(_)) => "message_delivered",
        Some(ws::server_event::Event::HeartbeatAck(_)) => "heartbeat_ack",
        Some(ws::server_event::Event::CommandAck(_)) => "command_ack",
        Some(ws::server_event::Event::Error(_)) => "error",
        Some(ws::server_event::Event::Raw(_)) => "raw",
        None => "unknown",
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn message_event(text: &str) -> ws::ServerEvent {
        ws::ServerEvent {
            event: Some(ws::server_event::Event::MessageReceived(ws::Message {
                server_msg_id: "m1".to_owned(),
                conversation_id: "c1".to_owned(),
                seq: 7,
                content: text.to_owned(),
                content_type: "text".to_owned(),
                ..ws::Message::default()
            })),
        }
    }

    #[test]
    fn frame_roundtrip_preserves_events() {
        let events = vec![
            Arc::new(message_event("hello")),
            Arc::new(message_event("world")),
        ];
        let raw = encode_server_frame(&events, DEFAULT_MAX_FRAME_BYTES).expect("encode");
        let declared = u32::from_be_bytes(raw[..4].try_into().expect("prefix")) as usize;
        assert_eq!(declared, raw.len() - 4);
        let frame = decode_server_frame(&raw).expect("decode");
        assert_eq!(frame.events.len(), 2);
        match frame.events[1].event.as_ref().expect("event") {
            ws::server_event::Event::MessageReceived(message) => {
                assert_eq!(message.content, "world");
                assert_eq!(message.seq, 7);
            }
            other => panic!("unexpected event: {other:?}"),
        }
    }

    #[test]
    fn client_frame_rejects_truncated_and_mismatched_lengths() {
        // Shorter than the 4-byte prefix.
        assert!(matches!(
            decode_client_frame(&[0, 0, 0]),
            Err(ProtocolError::FrameTooShort(3))
        ));
        // Length prefix does not match the payload length.
        assert!(matches!(
            decode_client_frame(&[0, 0, 0, 4, 1]),
            Err(ProtocolError::FrameLengthMismatch {
                declared: 4,
                actual: 1
            })
        ));
        // Declared length above the 1 MiB cap.
        assert!(matches!(
            decode_client_frame(&[0, 16, 0, 1]),
            Err(ProtocolError::FrameTooLarge { .. })
        ));
    }

    #[test]
    fn client_frame_roundtrip_decodes_the_command() {
        let frame = ws::ClientFrame {
            request_id: "req-1".to_owned(),
            trace_id: "trace-1".to_owned(),
            command: Some(ws::client_frame::Command::Heartbeat(ws::Heartbeat {})),
        };
        let payload = {
            use prost::Message as _;
            frame.encode_to_vec()
        };
        let mut raw = (payload.len() as u32).to_be_bytes().to_vec();
        raw.extend_from_slice(&payload);
        let decoded = decode_client_frame(&raw).expect("decode");
        assert_eq!(decoded.request_id, "req-1");
        assert_eq!(decoded.trace_id, "trace-1");
        assert!(matches!(
            decoded.command,
            Some(ws::client_frame::Command::Heartbeat(_))
        ));
    }

    #[test]
    fn empty_frame_is_rejected() {
        let result = encode_server_frame(&[], DEFAULT_MAX_FRAME_BYTES);
        assert!(matches!(result, Err(ProtocolError::EmptyFrame)));
    }

    #[test]
    fn frame_over_the_limit_is_rejected() {
        let events = vec![Arc::new(message_event("a long message"))];
        let result = encode_server_frame(&events, 8);
        assert!(matches!(result, Err(ProtocolError::FrameTooLarge { .. })));
    }

    #[test]
    fn push_event_maps_message_received() {
        let push = gateway::PushEvent {
            event_type: "message_received".to_owned(),
            conversation_id: "conversation-1".to_owned(),
            push_to_user_ids: vec!["u1".to_owned()],
            event_json: br#"{
                "type": "message_received",
                "data": {
                    "server_msg_id": "s1",
                    "client_msg_id": "c1",
                    "conversation_id": "conversation-1",
                    "seq": 42,
                    "sender_id": "u2",
                    "content_type": "text",
                    "content": "hi",
                    "content_metadata": {"k": "v"},
                    "allow_recursive_trigger": true
                }
            }"#
            .to_vec(),
            trace_id: String::new(),
        };
        let event = server_event_from_push_event(&push).expect("map");
        assert_eq!(event_kind(&event), "message_received");
        match event.event.expect("event") {
            ws::server_event::Event::MessageReceived(message) => {
                assert_eq!(message.server_msg_id, "s1");
                assert_eq!(message.seq, 42);
                assert_eq!(message.content, "hi");
                assert_eq!(message.content_metadata_json, r#"{"k":"v"}"#);
                assert!(message.allow_recursive_trigger);
            }
            other => panic!("unexpected event: {other:?}"),
        }
    }

    #[test]
    fn push_event_falls_back_to_envelope_fields() {
        let push = gateway::PushEvent {
            event_type: "message_received".to_owned(),
            conversation_id: "fallback-conversation".to_owned(),
            push_to_user_ids: vec![],
            event_json: br#"{"data":{"server_msg_id":"s2","seq":1}}"#.to_vec(),
            trace_id: "trace-1".to_owned(),
        };
        let event = server_event_from_push_event(&push).expect("map");
        match event.event.expect("event") {
            ws::server_event::Event::MessageReceived(message) => {
                assert_eq!(message.conversation_id, "fallback-conversation");
                assert_eq!(message.trace_id, "trace-1");
            }
            other => panic!("unexpected event: {other:?}"),
        }
    }

    #[test]
    fn unknown_event_type_maps_to_raw_event() {
        let push = gateway::PushEvent {
            event_type: "conversation_muted".to_owned(),
            conversation_id: "c1".to_owned(),
            push_to_user_ids: vec![],
            event_json: br#"{"type":"conversation_muted","data":{"muted":true}}"#.to_vec(),
            trace_id: String::new(),
        };
        let event = server_event_from_push_event(&push).expect("map");
        match event.event.expect("event") {
            ws::server_event::Event::Raw(raw) => {
                assert_eq!(raw.r#type, "conversation_muted");
                assert_eq!(raw.data_json, r#"{"muted":true}"#);
            }
            other => panic!("unexpected event: {other:?}"),
        }
    }

    #[test]
    fn missing_event_type_is_rejected() {
        let push = gateway::PushEvent {
            event_type: String::new(),
            conversation_id: "c1".to_owned(),
            push_to_user_ids: vec![],
            event_json: br#"{"data":{}}"#.to_vec(),
            trace_id: String::new(),
        };
        assert!(matches!(
            server_event_from_push_event(&push),
            Err(ProtocolError::MissingEventType)
        ));
    }
}
