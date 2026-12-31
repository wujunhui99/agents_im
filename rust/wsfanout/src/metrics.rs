//! Prometheus metrics owned by one `Registry` (no global default registry, so
//! tests can create independent instances).

use std::sync::Arc;

use prometheus::{
    Encoder, Gauge, Histogram, HistogramOpts, HistogramVec, IntCounter, IntCounterVec, IntGaugeVec,
    Opts, Registry as PromRegistry, TextEncoder,
};

const WRITE_BUCKETS: &[f64] = &[
    0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0,
];
const FRAME_EVENT_BUCKETS: &[f64] = &[1.0, 2.0, 4.0, 8.0, 16.0, 32.0, 64.0, 128.0];

#[derive(Debug)]
pub struct Metrics {
    registry: PromRegistry,
    pub connections_active: Gauge,
    pub connections_total: IntCounterVec,
    pub ws_frames_total: IntCounterVec,
    pub ws_events_total: IntCounterVec,
    pub frame_events: Histogram,
    pub write_duration_seconds: Histogram,
    pub dropped_events_total: IntCounterVec,
    pub auth_total: IntCounterVec,
    pub redis_auth_total: IntCounterVec,
    pub grpc_push_events_total: IntCounter,
    pub grpc_push_recipients_total: IntCounterVec,
    pub grpc_push_errors_total: IntCounterVec,
    pub grpc_inflight: Gauge,
    pub commands_total: IntCounterVec,
    pub command_duration_seconds: HistogramVec,
    pub command_errors_total: IntCounterVec,
    pub command_rate_limited_total: IntCounter,
    pub build_info: IntGaugeVec,
}

impl Metrics {
    pub fn new(version: &str) -> Result<Arc<Self>, prometheus::Error> {
        let registry = PromRegistry::new();

        let connections_active = Gauge::with_opts(Opts::new(
            "wsfanout_connections_active",
            "Currently registered WebSocket connections.",
        ))?;
        let connections_total = IntCounterVec::new(
            Opts::new(
                "wsfanout_connections_total",
                "WebSocket connection attempts by result.",
            ),
            &["result"],
        )?;
        let ws_frames_total = IntCounterVec::new(
            Opts::new(
                "wsfanout_ws_frames_total",
                "WebSocket frames by direction and encoding.",
            ),
            &["direction", "encoding"],
        )?;
        let ws_events_total = IntCounterVec::new(
            Opts::new(
                "wsfanout_ws_events_total",
                "ServerEvents by direction and event type.",
            ),
            &["direction", "event_type"],
        )?;
        let frame_events = Histogram::with_opts(
            HistogramOpts::new(
                "wsfanout_frame_events",
                "ServerEvents carried by one outbound WebSocket frame.",
            )
            .buckets(FRAME_EVENT_BUCKETS.to_vec()),
        )?;
        let write_duration_seconds = Histogram::with_opts(
            HistogramOpts::new(
                "wsfanout_write_duration_seconds",
                "Time to write one WebSocket frame.",
            )
            .buckets(WRITE_BUCKETS.to_vec()),
        )?;
        let dropped_events_total = IntCounterVec::new(
            Opts::new(
                "wsfanout_dropped_events_total",
                "Events not delivered because of queue overflow or closed connections.",
            ),
            &["reason"],
        )?;
        let auth_total = IntCounterVec::new(
            Opts::new("wsfanout_auth_total", "WebSocket authentication results."),
            &["result"],
        )?;
        let redis_auth_total = IntCounterVec::new(
            Opts::new(
                "wsfanout_redis_auth_total",
                "jti session checks against Redis by outcome.",
            ),
            &["result"],
        )?;
        let grpc_push_events_total = IntCounter::with_opts(Opts::new(
            "wsfanout_grpc_push_events_total",
            "PushEvents accepted by BatchPushEvents.",
        ))?;
        let grpc_push_recipients_total = IntCounterVec::new(
            Opts::new(
                "wsfanout_grpc_push_recipients_total",
                "Recipient delivery results returned to the push caller.",
            ),
            &["status"],
        )?;
        let grpc_push_errors_total = IntCounterVec::new(
            Opts::new(
                "wsfanout_grpc_push_errors_total",
                "Per-event push decode failures and rejected batches.",
            ),
            &["reason"],
        )?;
        let grpc_inflight = Gauge::with_opts(Opts::new(
            "wsfanout_grpc_inflight",
            "BatchPushEvents calls currently being routed.",
        ))?;
        let commands_total = IntCounterVec::new(
            Opts::new(
                "wsfanout_commands_total",
                "Client commands by command name and status.",
            ),
            &["command", "status"],
        )?;
        let command_duration_seconds = HistogramVec::new(
            HistogramOpts::new(
                "wsfanout_command_duration_seconds",
                "Time to execute one client command, including the messages call.",
            )
            .buckets(WRITE_BUCKETS.to_vec()),
            &["command"],
        )?;
        let command_errors_total = IntCounterVec::new(
            Opts::new(
                "wsfanout_command_errors_total",
                "Client command errors by frontend error code.",
            ),
            &["code"],
        )?;
        let command_rate_limited_total = IntCounter::with_opts(Opts::new(
            "wsfanout_command_rate_limited_total",
            "Client commands rejected by the per-connection rate limiter.",
        ))?;
        let build_info = IntGaugeVec::new(
            Opts::new("wsfanout_build_info", "Build information."),
            &["version"],
        )?;

        registry.register(Box::new(connections_active.clone()))?;
        registry.register(Box::new(connections_total.clone()))?;
        registry.register(Box::new(ws_frames_total.clone()))?;
        registry.register(Box::new(ws_events_total.clone()))?;
        registry.register(Box::new(frame_events.clone()))?;
        registry.register(Box::new(write_duration_seconds.clone()))?;
        registry.register(Box::new(dropped_events_total.clone()))?;
        registry.register(Box::new(auth_total.clone()))?;
        registry.register(Box::new(redis_auth_total.clone()))?;
        registry.register(Box::new(grpc_push_events_total.clone()))?;
        registry.register(Box::new(grpc_push_recipients_total.clone()))?;
        registry.register(Box::new(grpc_push_errors_total.clone()))?;
        registry.register(Box::new(grpc_inflight.clone()))?;
        registry.register(Box::new(commands_total.clone()))?;
        registry.register(Box::new(command_duration_seconds.clone()))?;
        registry.register(Box::new(command_errors_total.clone()))?;
        registry.register(Box::new(command_rate_limited_total.clone()))?;
        registry.register(Box::new(build_info.clone()))?;

        build_info.with_label_values(&[version]).set(1);

        Ok(Arc::new(Self {
            registry,
            connections_active,
            connections_total,
            ws_frames_total,
            ws_events_total,
            frame_events,
            write_duration_seconds,
            dropped_events_total,
            auth_total,
            redis_auth_total,
            grpc_push_events_total,
            grpc_push_recipients_total,
            grpc_push_errors_total,
            grpc_inflight,
            commands_total,
            command_duration_seconds,
            command_errors_total,
            command_rate_limited_total,
            build_info,
        }))
    }

    pub fn registry(&self) -> &PromRegistry {
        &self.registry
    }

    pub fn render(&self) -> Result<Vec<u8>, prometheus::Error> {
        let encoder = TextEncoder::new();
        let mut buffer = Vec::new();
        encoder.encode(&self.registry.gather(), &mut buffer)?;
        Ok(buffer)
    }

    pub fn record_auth(&self, result: &str) {
        self.auth_total.with_label_values(&[result]).inc();
    }

    pub fn record_redis_auth(&self, result: &str) {
        self.redis_auth_total.with_label_values(&[result]).inc();
    }

    pub fn record_dropped(&self, reason: &str) {
        self.dropped_events_total.with_label_values(&[reason]).inc();
    }

    pub fn record_frame(&self, direction: &str, encoding: &str, events: usize) {
        self.ws_frames_total
            .with_label_values(&[direction, encoding])
            .inc();
        self.frame_events.observe(events as f64);
    }

    pub fn record_event(&self, direction: &str, event_type: &str) {
        self.ws_events_total
            .with_label_values(&[direction, event_type])
            .inc();
    }

    pub fn record_recipient(&self, status: &str) {
        self.grpc_push_recipients_total
            .with_label_values(&[status])
            .inc();
    }

    pub fn record_command(&self, command: &str, status: &str, elapsed: std::time::Duration) {
        self.commands_total
            .with_label_values(&[command, status])
            .inc();
        self.command_duration_seconds
            .with_label_values(&[command])
            .observe(elapsed.as_secs_f64());
    }

    pub fn record_command_error(&self, code: &str) {
        self.command_errors_total.with_label_values(&[code]).inc();
    }

    pub fn record_command_rate_limited(&self) {
        self.command_rate_limited_total.inc();
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn renders_expected_metric_names() {
        let metrics = Metrics::new("test").expect("metrics");
        metrics.connections_active.set(3.0);
        metrics
            .connections_total
            .with_label_values(&["accepted"])
            .inc();
        metrics.record_auth("success");
        metrics.record_redis_auth("ok");
        metrics.record_dropped("queue_full");
        metrics.record_frame("outbound", "pb", 4);
        metrics.record_event("outbound", "message_received");
        metrics.record_recipient("delivered");
        metrics
            .grpc_push_errors_total
            .with_label_values(&["decode"])
            .inc();
        metrics.record_command("send_message", "ok", std::time::Duration::from_millis(2));
        metrics.record_command_error("VALIDATION_ERROR");
        metrics.record_command_rate_limited();
        let text = String::from_utf8(metrics.render().expect("render")).expect("utf8");

        for name in [
            "wsfanout_connections_active 3",
            "wsfanout_connections_total",
            "wsfanout_ws_frames_total",
            "wsfanout_ws_events_total",
            "wsfanout_frame_events",
            "wsfanout_write_duration_seconds",
            "wsfanout_dropped_events_total",
            "wsfanout_auth_total",
            "wsfanout_redis_auth_total",
            "wsfanout_grpc_push_events_total",
            "wsfanout_grpc_push_recipients_total",
            "wsfanout_grpc_push_errors_total",
            "wsfanout_commands_total",
            "wsfanout_command_duration_seconds",
            "wsfanout_command_errors_total",
            "wsfanout_command_rate_limited_total",
            "wsfanout_build_info",
        ] {
            assert!(text.contains(name), "missing {name} in:\n{text}");
        }
    }
}
