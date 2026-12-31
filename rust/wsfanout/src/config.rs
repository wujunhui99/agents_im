//! Configuration: TOML file plus environment overrides.
//!
//! Precedence is `defaults < TOML file < environment`. The same binary is used
//! locally (`etc/wsfanout.toml`) and in Kubernetes (environment only), so every
//! field has a default and every field can be overridden with an environment
//! variable. Shared agents-im names (`JWT_ACCESS_SECRET`, `REDIS_ADDR`,
//! `REDIS_PASSWORD`, `REDIS_DB`) are accepted so the existing ConfigMap/Secret
//! can be reused without duplicating values.

use std::env;
use std::fs;
use std::path::Path;
use std::time::Duration;

use serde::Deserialize;

/// Default JWT secret used by the Go token manager when none is configured.
/// It exists so a local prototype starts without ceremony; production must set
/// `WSFANOUT_JWT_SECRET` (or `JWT_ACCESS_SECRET`).
pub const DEFAULT_JWT_SECRET: &str = "dev-auth-secret-change-me";

#[derive(Debug, Clone, Deserialize, Default)]
#[serde(default)]
pub struct Config {
    pub server: ServerConfig,
    pub fanout: FanoutConfig,
    pub auth: AuthConfig,
    pub redis: RedisConfig,
    pub metrics: MetricsConfig,
    /// Phase A: upstream messages used by the WebSocket command proxy.
    pub msg_rpc: MsgRpcConfig,
    /// Phase A: per-connection command token bucket.
    pub commands: CommandConfig,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct ServerConfig {
    /// WebSocket + HTTP (`/metrics`, `/healthz`, `/readyz`) listener.
    pub listen: String,
    /// Downlink-push gRPC listener (`gateway.v1.GatewayService`).
    pub grpc_listen: String,
    pub ping_interval_seconds: u64,
    pub heartbeat_timeout_seconds: u64,
    pub write_timeout_seconds: u64,
    /// Upper bound for one shutdown; pending frames are flushed best-effort.
    pub shutdown_timeout_seconds: u64,
    /// Time one graceful shutdown may spend draining a connection's queue.
    pub shutdown_flush_timeout_ms: u64,
    /// Maximum protobuf payload per WebSocket binary frame (Go gateway: 1 MiB).
    pub max_frame_bytes: usize,
    /// 0 means unlimited. The Go gateway replaces earlier connections instead;
    /// see docs/design-docs/rust-ws-fanout.md.
    pub max_connections_per_user: usize,
    /// Reported to clients in `HeartbeatAck.instance_id`. Empty means "resolve
    /// from `WSFANOUT_INSTANCE_ID`, then `HOSTNAME`, then `wsfanout`".
    pub instance_id: String,
}

impl Default for ServerConfig {
    fn default() -> Self {
        Self {
            listen: "0.0.0.0:8085".to_owned(),
            grpc_listen: "0.0.0.0:9102".to_owned(),
            ping_interval_seconds: 30,
            heartbeat_timeout_seconds: 75,
            write_timeout_seconds: 10,
            shutdown_timeout_seconds: 15,
            shutdown_flush_timeout_ms: 5_000,
            max_frame_bytes: 1 << 20,
            max_connections_per_user: 0,
            instance_id: String::new(),
        }
    }
}

/// messages endpoint used by the Phase A WebSocket command proxy.
#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct MsgRpcConfig {
    /// Accepts `host:port`, `http://host:port` or `https://host:port`.
    pub addr: String,
    /// Per-RPC deadline. The Go gateway's client deadline is 5s.
    pub timeout_ms: u64,
}

impl Default for MsgRpcConfig {
    fn default() -> Self {
        Self {
            addr: "messages.agents-im.svc.cluster.local:9098".to_owned(),
            timeout_ms: 5_000,
        }
    }
}

/// Per-connection command rate limit. Matches the Go gateway defaults
/// (`GatewayWS.CommandRateLimitPerSecond` / `CommandRateLimitBurst`).
#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct CommandConfig {
    /// Token refill rate. `0` disables the limiter (same as the Go gateway).
    pub rate_limit_per_second: u32,
    /// Bucket capacity. `0` falls back to `rate_limit_per_second`.
    pub rate_limit_burst: u32,
}

impl Default for CommandConfig {
    fn default() -> Self {
        Self {
            rate_limit_per_second: 20,
            rate_limit_burst: 40,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum OverflowPolicy {
    /// Disconnect a client whose queue is full. The client reconnects and syncs
    /// through the existing Go gateway, so no message is silently lost forever.
    Disconnect,
    /// Drop the event and keep the connection. Cheaper for pure metric tests,
    /// but loses a push.
    Drop,
}

impl Default for OverflowPolicy {
    fn default() -> Self {
        Self::Disconnect
    }
}

#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct FanoutConfig {
    /// Coalescing window. A single event is flushed immediately; a burst is
    /// merged for at most this long.
    pub coalesce_window_ms: u64,
    /// Maximum `ServerEvent`s in one `ServerFrame`.
    pub max_events_per_frame: usize,
    /// Per-connection event queue capacity (events, not bytes).
    pub queue_capacity: usize,
    pub overflow_policy: OverflowPolicy,
}

impl Default for FanoutConfig {
    fn default() -> Self {
        Self {
            coalesce_window_ms: 10,
            max_events_per_frame: 128,
            queue_capacity: 4096,
            overflow_policy: OverflowPolicy::Disconnect,
        }
    }
}

#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct AuthConfig {
    pub jwt_secret: String,
    /// Redis being unreachable allows the connection (and records a metric).
    /// A reachable Redis with a missing/mismatched jti still rejects.
    pub redis_fail_open: bool,
    pub redis_lookup_timeout_ms: u64,
}

impl Default for AuthConfig {
    fn default() -> Self {
        Self {
            jwt_secret: DEFAULT_JWT_SECRET.to_owned(),
            redis_fail_open: true,
            redis_lookup_timeout_ms: 100,
        }
    }
}

#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct RedisConfig {
    /// Empty disables the jti check entirely (local tests / standalone bench).
    pub addr: String,
    pub password: String,
    pub db: i64,
    /// Same Redis HASH layout as the Go gateway:
    /// `user_active_sessions:{user_id}` field `device_type` -> active jti.
    pub key_prefix: String,
}

impl Default for RedisConfig {
    fn default() -> Self {
        Self {
            addr: "127.0.0.1:6379".to_owned(),
            password: String::new(),
            db: 0,
            key_prefix: "user_active_sessions".to_owned(),
        }
    }
}

#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct MetricsConfig {
    pub enabled: bool,
}

impl Default for MetricsConfig {
    fn default() -> Self {
        Self { enabled: true }
    }
}

impl Config {
    /// Load defaults, then an optional TOML file, then environment overrides.
    pub fn load(path: Option<&Path>) -> Result<Self, ConfigError> {
        let mut config = match path {
            Some(path) => {
                let raw = fs::read_to_string(path).map_err(|source| ConfigError::Read {
                    path: path.display().to_string(),
                    source,
                })?;
                toml::from_str(&raw).map_err(|source| ConfigError::Toml {
                    path: path.display().to_string(),
                    source,
                })?
            }
            None => Self::default(),
        };
        config.apply_env()?;
        config.validate()?;
        Ok(config)
    }

    /// Apply environment overrides. Public for tests and for callers that build
    /// a config programmatically.
    pub fn apply_env(&mut self) -> Result<(), ConfigError> {
        if let Some(value) = env_any(&["WSFANOUT_LISTEN"]) {
            self.server.listen = value;
        }
        if let Some(value) = env_any(&["WSFANOUT_GRPC_LISTEN"]) {
            self.server.grpc_listen = value;
        }
        if let Some(value) = env_any(&["WSFANOUT_PING_INTERVAL_SECONDS"]) {
            self.server.ping_interval_seconds =
                parse_u64("WSFANOUT_PING_INTERVAL_SECONDS", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_HEARTBEAT_TIMEOUT_SECONDS"]) {
            self.server.heartbeat_timeout_seconds =
                parse_u64("WSFANOUT_HEARTBEAT_TIMEOUT_SECONDS", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_WRITE_TIMEOUT_SECONDS"]) {
            self.server.write_timeout_seconds =
                parse_u64("WSFANOUT_WRITE_TIMEOUT_SECONDS", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_SHUTDOWN_TIMEOUT_SECONDS"]) {
            self.server.shutdown_timeout_seconds =
                parse_u64("WSFANOUT_SHUTDOWN_TIMEOUT_SECONDS", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_SHUTDOWN_FLUSH_TIMEOUT_MS"]) {
            self.server.shutdown_flush_timeout_ms =
                parse_u64("WSFANOUT_SHUTDOWN_FLUSH_TIMEOUT_MS", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_MAX_FRAME_BYTES"]) {
            self.server.max_frame_bytes = parse_usize("WSFANOUT_MAX_FRAME_BYTES", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_MAX_CONNECTIONS_PER_USER"]) {
            self.server.max_connections_per_user =
                parse_usize("WSFANOUT_MAX_CONNECTIONS_PER_USER", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_INSTANCE_ID"]) {
            self.server.instance_id = value;
        }

        if let Some(value) = env_any(&["WSFANOUT_COALESCE_WINDOW_MS"]) {
            self.fanout.coalesce_window_ms = parse_u64("WSFANOUT_COALESCE_WINDOW_MS", &value)?;
        }
        if let Some(value) = env_any(&[
            "WSFANOUT_MAX_EVENTS_PER_FRAME",
            "WSFANOUT_COALESCE_MAX_EVENTS",
        ]) {
            self.fanout.max_events_per_frame =
                parse_usize("WSFANOUT_MAX_EVENTS_PER_FRAME", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_QUEUE_CAPACITY"]) {
            self.fanout.queue_capacity = parse_usize("WSFANOUT_QUEUE_CAPACITY", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_OVERFLOW_POLICY"]) {
            self.fanout.overflow_policy = parse_overflow_policy(&value)?;
        }

        if let Some(value) = env_any_raw(&["WSFANOUT_JWT_SECRET", "JWT_ACCESS_SECRET"]) {
            self.auth.jwt_secret = value;
        }
        if let Some(value) = env_any(&["WSFANOUT_REDIS_FAIL_OPEN"]) {
            self.auth.redis_fail_open = parse_bool("WSFANOUT_REDIS_FAIL_OPEN", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_REDIS_LOOKUP_TIMEOUT_MS"]) {
            self.auth.redis_lookup_timeout_ms =
                parse_u64("WSFANOUT_REDIS_LOOKUP_TIMEOUT_MS", &value)?;
        }

        if let Some(value) = env_any(&["WSFANOUT_REDIS_ADDR", "REDIS_ADDR"]) {
            self.redis.addr = value;
        }
        if let Some(value) = env_any_raw(&["WSFANOUT_REDIS_PASSWORD", "REDIS_PASSWORD"]) {
            self.redis.password = value;
        }
        if let Some(value) = env_any(&["WSFANOUT_REDIS_DB", "REDIS_DB"]) {
            self.redis.db = parse_i64("WSFANOUT_REDIS_DB", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_REDIS_KEY_PREFIX"]) {
            self.redis.key_prefix = value;
        }

        if let Some(value) = env_any(&["WSFANOUT_METRICS_ENABLED"]) {
            self.metrics.enabled = parse_bool("WSFANOUT_METRICS_ENABLED", &value)?;
        }

        if let Some(value) = env_any(&["WSFANOUT_MSG_RPC_ADDR"]) {
            self.msg_rpc.addr = value;
        }
        if let Some(value) = env_any(&["WSFANOUT_MSG_RPC_TIMEOUT_MS"]) {
            self.msg_rpc.timeout_ms = parse_u64("WSFANOUT_MSG_RPC_TIMEOUT_MS", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_COMMAND_RATE_LIMIT_PER_SECOND"]) {
            self.commands.rate_limit_per_second =
                parse_u32("WSFANOUT_COMMAND_RATE_LIMIT_PER_SECOND", &value)?;
        }
        if let Some(value) = env_any(&["WSFANOUT_COMMAND_RATE_LIMIT_BURST"]) {
            self.commands.rate_limit_burst =
                parse_u32("WSFANOUT_COMMAND_RATE_LIMIT_BURST", &value)?;
        }
        Ok(())
    }

    pub fn validate(&self) -> Result<(), ConfigError> {
        if self.server.listen.trim().is_empty() {
            return Err(ConfigError::Invalid("server.listen is required".to_owned()));
        }
        if self.server.grpc_listen.trim().is_empty() {
            return Err(ConfigError::Invalid(
                "server.grpc_listen is required".to_owned(),
            ));
        }
        if self.server.ping_interval_seconds == 0 {
            return Err(ConfigError::Invalid(
                "server.ping_interval_seconds must be > 0".to_owned(),
            ));
        }
        if self.server.heartbeat_timeout_seconds <= self.server.ping_interval_seconds {
            return Err(ConfigError::Invalid(
                "server.heartbeat_timeout_seconds must be greater than ping_interval_seconds"
                    .to_owned(),
            ));
        }
        if self.server.write_timeout_seconds == 0 {
            return Err(ConfigError::Invalid(
                "server.write_timeout_seconds must be > 0".to_owned(),
            ));
        }
        if self.server.shutdown_timeout_seconds == 0 {
            return Err(ConfigError::Invalid(
                "server.shutdown_timeout_seconds must be > 0".to_owned(),
            ));
        }
        if self.server.max_frame_bytes < 1024 {
            return Err(ConfigError::Invalid(
                "server.max_frame_bytes must be at least 1024".to_owned(),
            ));
        }
        if self.fanout.max_events_per_frame == 0 {
            return Err(ConfigError::Invalid(
                "fanout.max_events_per_frame must be > 0".to_owned(),
            ));
        }
        if self.fanout.queue_capacity == 0 {
            return Err(ConfigError::Invalid(
                "fanout.queue_capacity must be > 0".to_owned(),
            ));
        }
        if self.auth.jwt_secret.trim().is_empty() {
            return Err(ConfigError::Invalid(
                "auth.jwt_secret is required (WSFANOUT_JWT_SECRET / JWT_ACCESS_SECRET)".to_owned(),
            ));
        }
        if self.auth.redis_lookup_timeout_ms == 0 {
            return Err(ConfigError::Invalid(
                "auth.redis_lookup_timeout_ms must be > 0".to_owned(),
            ));
        }
        if self.redis.key_prefix.trim().is_empty() {
            return Err(ConfigError::Invalid(
                "redis.key_prefix is required".to_owned(),
            ));
        }
        if self.msg_rpc.addr.trim().is_empty() {
            return Err(ConfigError::Invalid(
                "msg_rpc.addr is required (WSFANOUT_MSG_RPC_ADDR)".to_owned(),
            ));
        }
        if self.msg_rpc.timeout_ms == 0 {
            return Err(ConfigError::Invalid(
                "msg_rpc.timeout_ms must be > 0".to_owned(),
            ));
        }
        Ok(())
    }

    pub fn coalesce_window(&self) -> Duration {
        Duration::from_millis(self.fanout.coalesce_window_ms)
    }

    pub fn write_timeout(&self) -> Duration {
        Duration::from_secs(self.server.write_timeout_seconds)
    }

    pub fn shutdown_timeout(&self) -> Duration {
        Duration::from_secs(self.server.shutdown_timeout_seconds)
    }

    pub fn heartbeat_timeout(&self) -> Duration {
        Duration::from_secs(self.server.heartbeat_timeout_seconds)
    }

    pub fn ping_interval(&self) -> Duration {
        Duration::from_secs(self.server.ping_interval_seconds)
    }

    pub fn redis_lookup_timeout(&self) -> Duration {
        Duration::from_millis(self.auth.redis_lookup_timeout_ms)
    }

    pub fn msg_rpc_timeout(&self) -> Duration {
        Duration::from_millis(self.msg_rpc.timeout_ms)
    }

    pub fn uses_default_jwt_secret(&self) -> bool {
        self.auth.jwt_secret == DEFAULT_JWT_SECRET
    }
}

fn env_any(keys: &[&str]) -> Option<String> {
    keys.iter().find_map(|key| {
        env::var(key)
            .ok()
            .map(|value| value.trim().to_owned())
            .filter(|value| !value.is_empty())
    })
}

/// Secrets and passwords must keep leading/trailing whitespace and may be set
/// to an empty value deliberately (for example to clear a password).
fn env_any_raw(keys: &[&str]) -> Option<String> {
    keys.iter().find_map(|key| env::var(key).ok())
}

fn parse_u64(name: &str, value: &str) -> Result<u64, ConfigError> {
    value
        .parse::<u64>()
        .map_err(|_| ConfigError::Invalid(format!("{name} must be an unsigned integer: {value:?}")))
}

fn parse_usize(name: &str, value: &str) -> Result<usize, ConfigError> {
    value
        .parse::<usize>()
        .map_err(|_| ConfigError::Invalid(format!("{name} must be an unsigned integer: {value:?}")))
}

fn parse_u32(name: &str, value: &str) -> Result<u32, ConfigError> {
    value
        .parse::<u32>()
        .map_err(|_| ConfigError::Invalid(format!("{name} must be an unsigned integer: {value:?}")))
}

fn parse_i64(name: &str, value: &str) -> Result<i64, ConfigError> {
    value
        .parse::<i64>()
        .map_err(|_| ConfigError::Invalid(format!("{name} must be an integer: {value:?}")))
}

fn parse_bool(name: &str, value: &str) -> Result<bool, ConfigError> {
    match value.trim().to_ascii_lowercase().as_str() {
        "1" | "true" | "yes" | "on" => Ok(true),
        "0" | "false" | "no" | "off" => Ok(false),
        _ => Err(ConfigError::Invalid(format!(
            "{name} must be a boolean: {value:?}"
        ))),
    }
}

fn parse_overflow_policy(value: &str) -> Result<OverflowPolicy, ConfigError> {
    match value.trim().to_ascii_lowercase().as_str() {
        "disconnect" => Ok(OverflowPolicy::Disconnect),
        "drop" => Ok(OverflowPolicy::Drop),
        _ => Err(ConfigError::Invalid(format!(
            "WSFANOUT_OVERFLOW_POLICY must be disconnect or drop: {value:?}"
        ))),
    }
}

#[derive(Debug, thiserror::Error)]
pub enum ConfigError {
    #[error("read config {path}: {source}")]
    Read {
        path: String,
        #[source]
        source: std::io::Error,
    },
    #[error("parse config {path}: {source}")]
    Toml {
        path: String,
        #[source]
        source: toml::de::Error,
    },
    #[error("invalid config: {0}")]
    Invalid(String),
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn defaults_match_the_contract() {
        let config = Config::default();
        assert_eq!(config.server.listen, "0.0.0.0:8085");
        assert_eq!(config.server.grpc_listen, "0.0.0.0:9102");
        assert_eq!(config.fanout.coalesce_window_ms, 10);
        assert_eq!(config.fanout.max_events_per_frame, 128);
        assert_eq!(config.fanout.queue_capacity, 4096);
        assert_eq!(config.fanout.overflow_policy, OverflowPolicy::Disconnect);
        assert_eq!(config.server.max_frame_bytes, 1 << 20);
        assert_eq!(
            config.msg_rpc.addr,
            "messages.agents-im.svc.cluster.local:9098"
        );
        assert_eq!(config.msg_rpc.timeout_ms, 5_000);
        assert_eq!(config.commands.rate_limit_per_second, 20);
        assert_eq!(config.commands.rate_limit_burst, 40);
        config.validate().expect("defaults are valid");
    }

    #[test]
    fn toml_overrides_defaults() {
        let raw = r#"
            [server]
            listen = "127.0.0.1:18085"
            grpc_listen = "127.0.0.1:19102"
            [fanout]
            coalesce_window_ms = 5
            max_events_per_frame = 64
            queue_capacity = 128
            overflow_policy = "drop"
            [auth]
            jwt_secret = "s3cret"
            [msg_rpc]
            addr = "127.0.0.1:19098"
            timeout_ms = 2500
            [commands]
            rate_limit_per_second = 50
            rate_limit_burst = 100
        "#;
        let config: Config = toml::from_str(raw).expect("toml parses");
        assert_eq!(config.server.listen, "127.0.0.1:18085");
        assert_eq!(config.server.grpc_listen, "127.0.0.1:19102");
        assert_eq!(config.fanout.coalesce_window_ms, 5);
        assert_eq!(config.fanout.max_events_per_frame, 64);
        assert_eq!(config.fanout.queue_capacity, 128);
        assert_eq!(config.fanout.overflow_policy, OverflowPolicy::Drop);
        assert_eq!(config.auth.jwt_secret, "s3cret");
        assert_eq!(config.msg_rpc.addr, "127.0.0.1:19098");
        assert_eq!(config.msg_rpc.timeout_ms, 2500);
        assert_eq!(config.commands.rate_limit_per_second, 50);
        assert_eq!(config.commands.rate_limit_burst, 100);
        config.validate().expect("config is valid");
    }

    #[test]
    fn invalid_heartbeat_order_is_rejected() {
        let mut config = Config::default();
        config.server.ping_interval_seconds = 75;
        config.server.heartbeat_timeout_seconds = 75;
        assert!(config.validate().is_err());
    }

    #[test]
    fn overflow_policy_parser_is_strict() {
        assert_eq!(
            parse_overflow_policy("Disconnect").expect("parses"),
            OverflowPolicy::Disconnect
        );
        assert!(parse_overflow_policy("explode").is_err());
    }
}
