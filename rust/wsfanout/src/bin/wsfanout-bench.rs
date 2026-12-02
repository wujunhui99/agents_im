//! `wsfanout-bench` — black-box WebSocket + gRPC fanout benchmark.
//!
//! Opens N authenticated WebSocket connections, sends M `message_received`
//! events through `gateway.v1.GatewayService/BatchPushEvents` (each targeting all
//! bench users), and measures per-event end-to-end latency from just before the
//! push RPC to the client-side binary frame decode.
//!
//! Example:
//!
//! ```bash
//! cargo run --release --bin wsfanout-bench -- \
//!   --connections 200 --users 200 --events 1000 --batch 16 \
//!   --ws-url ws://127.0.0.1:8085/ws --grpc-url http://127.0.0.1:9102
//! ```

use std::collections::BTreeMap;
use std::env;
use std::process::ExitCode;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, OnceLock};
use std::time::{Duration, Instant};

use futures_util::future::join_all;
use futures_util::StreamExt;
use tokio::sync::watch;
use tokio_tungstenite::connect_async;
use tokio_tungstenite::tungstenite::client::IntoClientRequest;
use tokio_tungstenite::tungstenite::http::HeaderValue;
use tokio_tungstenite::tungstenite::Message;
use tonic::Request;
use wsfanout::auth::{encode_access_token, Claims};
use wsfanout::protocol::gateway::gateway_service_client::GatewayServiceClient;
use wsfanout::protocol::gateway::{BatchPushEventsReq, PushEvent};
use wsfanout::protocol::{self, ws};

const USAGE: &str = "\
wsfanout-bench — WebSocket fanout benchmark

Usage:
  wsfanout-bench [options]

Options:
  --ws-url <url>             WebSocket URL (default: ws://127.0.0.1:8085/ws)
  --grpc-url <url>           gRPC URL (default: http://127.0.0.1:9102)
  --connections <n>          number of WebSocket connections (default: 100)
  --users <n>                number of distinct users (default: connections)
  --events <n>               events pushed, each to all users (default: 1000)
  --batch <n>                events per BatchPushEvents RPC (default: 16, max 128)
  --jwt-secret <secret>      HS256 secret (default: dev-auth-secret-change-me)
  --redis-url <url>          seed user_active_sessions:{user} device->jti before
                             connecting; needed when the server has Redis enabled
  --redis-key-prefix <s>     Redis hash prefix (default: user_active_sessions)
  --device <name>            device_type claim (default: bench)
  --timeout-seconds <n>      wait for all events after the push (default: 30)
  --warmup-ms <n>            settle time after connects (default: 300)
  -h, --help                 print this help
";

#[derive(Debug, Clone)]
struct Args {
    ws_url: String,
    grpc_url: String,
    connections: usize,
    users: usize,
    events: usize,
    batch: usize,
    jwt_secret: String,
    redis_url: Option<String>,
    redis_key_prefix: String,
    device: String,
    timeout: Duration,
    warmup: Duration,
}

impl Default for Args {
    fn default() -> Self {
        Self {
            ws_url: "ws://127.0.0.1:8085/ws".to_owned(),
            grpc_url: "http://127.0.0.1:9102".to_owned(),
            connections: 100,
            users: 100,
            events: 1_000,
            batch: 16,
            jwt_secret: "dev-auth-secret-change-me".to_owned(),
            redis_url: None,
            redis_key_prefix: "user_active_sessions".to_owned(),
            device: "bench".to_owned(),
            timeout: Duration::from_secs(30),
            warmup: Duration::from_millis(300),
        }
    }
}

#[derive(Default)]
struct ReaderStats {
    frames: u64,
    events: u64,
    latencies_us: Vec<u64>,
}

#[derive(Default)]
struct BenchStats {
    frames: u64,
    events: u64,
    latencies_us: Vec<u64>,
    reader_errors: u64,
}

#[tokio::main]
async fn main() -> ExitCode {
    let args = match parse_args() {
        Ok(args) => args,
        Err(message) => {
            eprintln!("{message}\n\n{USAGE}");
            return ExitCode::from(2);
        }
    };
    match run(args).await {
        Ok(success) => {
            if success {
                ExitCode::SUCCESS
            } else {
                ExitCode::FAILURE
            }
        }
        Err(error) => {
            eprintln!("benchmark failed: {error}");
            ExitCode::FAILURE
        }
    }
}

async fn run(mut args: Args) -> anyhow::Result<bool> {
    if args.connections == 0 {
        anyhow::bail!("--connections must be > 0");
    }
    if args.events == 0 {
        anyhow::bail!("--events must be > 0");
    }
    if args.users == 0 {
        args.users = args.connections;
    }
    if args.users > args.connections {
        eprintln!(
            "warning: --users {} > --connections {}; clamping users to connections",
            args.users, args.connections
        );
        args.users = args.connections;
    }
    if args.batch == 0 {
        anyhow::bail!("--batch must be > 0");
    }
    if args.batch > 128 {
        eprintln!("warning: --batch {} > 128; clamping to 128", args.batch);
        args.batch = 128;
    }

    let run_id = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let users: Vec<String> = (0..args.users)
        .map(|index| format!("bench-user-{index}"))
        .collect();
    let jtis: Vec<String> = (0..args.users)
        .map(|index| format!("bench-{run_id}-{index}"))
        .collect();
    let tokens: Vec<String> = users
        .iter()
        .zip(jtis.iter())
        .map(|(user, jti)| {
            let claims =
                Claims::access(user, "bench", jti, &args.device, Duration::from_secs(3600));
            encode_access_token(&args.jwt_secret, &claims)
        })
        .collect::<Result<Vec<_>, _>>()?;

    if let Some(redis_url) = &args.redis_url {
        seed_sessions(
            redis_url,
            &args.redis_key_prefix,
            &users,
            &jtis,
            &args.device,
        )
        .await?;
    }

    let send_times: Arc<Vec<AtomicU64>> =
        Arc::new((0..args.events).map(|_| AtomicU64::new(0)).collect());
    let received_total = Arc::new(AtomicU64::new(0));
    let (stop_tx, stop_rx) = watch::channel(false);
    let latency_epoch: Arc<OnceLock<Instant>> = Arc::new(OnceLock::new());

    let mut readers = Vec::with_capacity(args.connections);
    for index in 0..args.connections {
        let user_index = index % args.users;
        let token = &tokens[user_index];
        let url = with_token(&args.ws_url, token);
        let mut request = url.into_client_request()?;
        request.headers_mut().insert(
            "Sec-WebSocket-Protocol",
            HeaderValue::from_static(protocol::SUBPROTOCOL),
        );
        let (socket, response) = connect_async(request).await?;
        if response.status()
            != tokio_tungstenite::tungstenite::http::StatusCode::SWITCHING_PROTOCOLS
        {
            anyhow::bail!("connection {index} failed: HTTP {}", response.status());
        }
        let (_sink, stream) = socket.split();
        readers.push(tokio::spawn(reader_loop(
            stream,
            send_times.clone(),
            args.events,
            received_total.clone(),
            stop_rx.clone(),
            latency_epoch.clone(),
        )));
    }

    tokio::time::sleep(args.warmup).await;

    let channel = tonic::transport::Channel::from_shared(args.grpc_url.clone())?
        .connect()
        .await?;
    let mut client = GatewayServiceClient::new(channel);
    let expected_events = (args.events as u64).saturating_mul(args.connections as u64);
    let push_start = Instant::now();
    latency_epoch.set(push_start).ok();
    let mut push_errors = 0u64;
    let mut recipient_statuses: BTreeMap<String, u64> = BTreeMap::new();

    let mut sequence = 0usize;
    while sequence < args.events {
        let end = (sequence + args.batch).min(args.events);
        let mut events = Vec::with_capacity(end - sequence);
        for seq in sequence..end {
            let sent_at = elapsed_micros(push_start);
            send_times[seq].store(sent_at, Ordering::Release);
            let event_json = format!(
                r#"{{"type":"message_received","data":{{"server_msg_id":"bench-{seq}","conversation_id":"bench-conversation","seq":{seq},"sender_id":"bench-sender","chat_type":"single","content_type":"text","content":"bench payload {seq}","send_time":{}}},"trace_id":"bench-{seq}"}}"#,
                std::time::SystemTime::now()
                    .duration_since(std::time::UNIX_EPOCH)
                    .unwrap_or_default()
                    .as_millis()
            );
            events.push(PushEvent {
                event_type: "message_received".to_owned(),
                conversation_id: "bench-conversation".to_owned(),
                push_to_user_ids: users.clone(),
                event_json: event_json.into_bytes(),
                trace_id: format!("bench-{seq}"),
            });
        }

        let response = client
            .batch_push_events(Request::new(BatchPushEventsReq { events }))
            .await?;
        for result in response.into_inner().results {
            if !result.error.is_empty() {
                push_errors += 1;
                eprintln!("push event {} error: {}", result.index, result.error);
            }
            for recipient in result.recipients {
                *recipient_statuses.entry(recipient.status).or_default() += 1;
            }
        }
        sequence = end;
    }
    let push_elapsed = push_start.elapsed();

    let deadline = Instant::now() + args.timeout;
    while received_total.load(Ordering::Acquire) < expected_events && Instant::now() < deadline {
        tokio::time::sleep(Duration::from_millis(10)).await;
    }
    let received = received_total.load(Ordering::Acquire);
    stop_tx.send(true).ok();
    let stats = collect_reader_stats(readers).await;
    let wall = push_start.elapsed();

    let mut all_latencies = stats.latencies_us.clone();
    all_latencies.sort_unstable();
    println!("wsfanout benchmark");
    println!(
        "  connections={} users={} events={} batch={} expected_events={}",
        args.connections, args.users, args.events, args.batch, expected_events
    );
    println!(
        "  push_rpc_seconds={:.6} wall_seconds={:.6}",
        push_elapsed.as_secs_f64(),
        wall.as_secs_f64()
    );
    println!(
        "  received_events={received} frames={} reader_errors={}",
        stats.frames, stats.reader_errors
    );
    println!("  recipient_statuses={recipient_statuses:?} push_errors={push_errors}");
    if !all_latencies.is_empty() {
        println!(
            "  latency_us min={} p50={} p95={} p99={} max={} mean={:.1}",
            all_latencies[0],
            percentile(&all_latencies, 50.0),
            percentile(&all_latencies, 95.0),
            percentile(&all_latencies, 99.0),
            all_latencies[all_latencies.len() - 1],
            all_latencies.iter().map(|value| *value as f64).sum::<f64>()
                / all_latencies.len() as f64
        );
    } else {
        println!("  latency_us: no samples");
    }
    let throughput = if wall.as_secs_f64() > 0.0 {
        received as f64 / wall.as_secs_f64()
    } else {
        0.0
    };
    println!("  fanout_throughput_events_per_second={throughput:.1}");

    let delivered = recipient_statuses.get("delivered").copied().unwrap_or(0);
    let offline = recipient_statuses.get("offline").copied().unwrap_or(0);
    let failed = recipient_statuses.get("failed").copied().unwrap_or(0);
    let success = received == expected_events && push_errors == 0 && offline == 0 && failed == 0;
    if !success {
        eprintln!(
            "benchmark did not reach the expected result (received={received}/{expected_events}, delivered={delivered}, offline={offline}, failed={failed}, push_errors={push_errors})"
        );
    }
    Ok(success)
}

async fn reader_loop(
    mut stream: futures_util::stream::SplitStream<
        tokio_tungstenite::WebSocketStream<
            tokio_tungstenite::MaybeTlsStream<tokio::net::TcpStream>,
        >,
    >,
    send_times: Arc<Vec<AtomicU64>>,
    event_count: usize,
    received_total: Arc<AtomicU64>,
    mut stop: watch::Receiver<bool>,
    latency_epoch: Arc<OnceLock<Instant>>,
) -> ReaderStats {
    let mut stats = ReaderStats::default();
    loop {
        tokio::select! {
            _ = stop.changed() => break,
            message = stream.next() => {
                let Some(Ok(message)) = message else { break };
                match message {
                    Message::Binary(data) => {
                        stats.frames += 1;
                        match protocol::decode_server_frame(&data) {
                            Ok(frame) => {
                                for event in frame.events {
                                    stats.events += 1;
                                    received_total.fetch_add(1, Ordering::AcqRel);
                                    if let Some(seq) = event_sequence(&event) {
                                        if seq >= 0 && (seq as usize) < event_count {
                                            let sent = send_times[seq as usize].load(Ordering::Acquire);
                                            if sent > 0 {
                                                if let Some(epoch) = latency_epoch.get() {
                                                    let now = elapsed_micros(*epoch);
                                                    stats.latencies_us.push(now.saturating_sub(sent));
                                                }
                                            }
                                        }
                                    }
                                }
                            }
                            Err(error) => {
                                eprintln!("frame decode failed: {error}");
                                break;
                            }
                        }
                    }
                    Message::Close(_) => break,
                    _ => {}
                }
            }
        }
    }
    stats
}

fn event_sequence(event: &ws::ServerEvent) -> Option<i64> {
    match event.event.as_ref()? {
        ws::server_event::Event::MessageReceived(message) => Some(message.seq),
        ws::server_event::Event::MessageDelivered(message) => Some(message.seq),
        _ => None,
    }
}

async fn collect_reader_stats(readers: Vec<tokio::task::JoinHandle<ReaderStats>>) -> BenchStats {
    let mut stats = BenchStats::default();
    for result in join_all(readers).await {
        match result {
            Ok(reader) => {
                stats.frames += reader.frames;
                stats.events += reader.events;
                stats.latencies_us.extend(reader.latencies_us);
            }
            Err(error) => {
                stats.reader_errors += 1;
                eprintln!("reader task failed: {error}");
            }
        }
    }
    stats
}

async fn seed_sessions(
    redis_url: &str,
    key_prefix: &str,
    users: &[String],
    jtis: &[String],
    device: &str,
) -> anyhow::Result<()> {
    let client = redis::Client::open(redis_url.to_owned())?;
    let mut connection = client.get_multiplexed_async_connection().await?;
    let mut pipe = redis::pipe();
    for (user, jti) in users.iter().zip(jtis.iter()) {
        let key = format!("{key_prefix}:{user}");
        pipe.cmd("HSET").arg(&key).arg(device).arg(jti).ignore();
        pipe.cmd("EXPIRE").arg(&key).arg(3600).ignore();
    }
    let _: () = pipe.query_async(&mut connection).await?;
    Ok(())
}

fn with_token(base: &str, token: &str) -> String {
    let separator = if base.contains('?') { '&' } else { '?' };
    format!("{base}{separator}token={token}")
}

fn elapsed_micros(start: Instant) -> u64 {
    start.elapsed().as_micros() as u64
}

fn percentile(sorted: &[u64], percentile: f64) -> u64 {
    if sorted.is_empty() {
        return 0;
    }
    let rank = ((percentile / 100.0) * (sorted.len() - 1) as f64).round() as usize;
    sorted[rank.min(sorted.len() - 1)]
}

fn parse_args() -> Result<Args, String> {
    let mut args = Args::default();
    let mut iter = env::args().skip(1);
    while let Some(flag) = iter.next() {
        match flag.as_str() {
            "-h" | "--help" => {
                print!("{USAGE}");
                std::process::exit(0);
            }
            "--ws-url" => args.ws_url = next_value(&mut iter, &flag)?,
            "--grpc-url" => args.grpc_url = next_value(&mut iter, &flag)?,
            "--connections" => {
                args.connections = parse_number(&flag, &next_value(&mut iter, &flag)?)?
            }
            "--users" => args.users = parse_number(&flag, &next_value(&mut iter, &flag)?)?,
            "--events" => args.events = parse_number(&flag, &next_value(&mut iter, &flag)?)?,
            "--batch" => args.batch = parse_number(&flag, &next_value(&mut iter, &flag)?)?,
            "--jwt-secret" => args.jwt_secret = next_value(&mut iter, &flag)?,
            "--redis-url" => args.redis_url = Some(next_value(&mut iter, &flag)?),
            "--redis-key-prefix" => args.redis_key_prefix = next_value(&mut iter, &flag)?,
            "--device" => args.device = next_value(&mut iter, &flag)?,
            "--timeout-seconds" => {
                args.timeout =
                    Duration::from_secs(parse_number(&flag, &next_value(&mut iter, &flag)?)? as u64)
            }
            "--warmup-ms" => {
                args.warmup = Duration::from_millis(parse_number(
                    &flag,
                    &next_value(&mut iter, &flag)?,
                )? as u64)
            }
            other => return Err(format!("unknown argument: {other}")),
        }
    }
    Ok(args)
}

fn next_value(iter: &mut impl Iterator<Item = String>, flag: &str) -> Result<String, String> {
    iter.next()
        .ok_or_else(|| format!("{flag} requires a value"))
}

fn parse_number(flag: &str, value: &str) -> Result<usize, String> {
    value
        .parse::<usize>()
        .map_err(|_| format!("{flag} requires a non-negative integer: {value:?}"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn token_is_appended_with_the_right_separator() {
        assert_eq!(
            with_token("ws://host/ws", "a.b.c"),
            "ws://host/ws?token=a.b.c"
        );
        assert_eq!(
            with_token("ws://host/ws?x=1", "a.b.c"),
            "ws://host/ws?x=1&token=a.b.c"
        );
    }

    #[test]
    fn percentiles_use_nearest_rank() {
        let values = [10, 20, 30, 40, 50];
        assert_eq!(percentile(&values, 50.0), 30);
        assert_eq!(percentile(&values, 99.0), 50);
        assert_eq!(percentile(&[], 50.0), 0);
    }
}
