//! WebSocket authentication.
//!
//! The Go gateway validates the access JWT (HS256, shared `JWT_ACCESS_SECRET`)
//! and then checks that the token's `jti` is still the active session for
//! `(user_id, device_type)` in Redis:
//!
//! ```text
//! HGET user_active_sessions:{user_id} {device_type}  ->  active jti
//! ```
//!
//! This module reuses that convention. Redis being unreachable is fail-open by
//! default (configurable) and is recorded in metrics; a reachable Redis with a
//! missing or mismatched jti still rejects the connection.

use std::collections::HashSet;
use std::sync::Arc;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use jsonwebtoken::errors::ErrorKind;
use jsonwebtoken::{decode, encode, Algorithm, DecodingKey, EncodingKey, Header, Validation};
use redis::aio::ConnectionManager;
use redis::AsyncCommands;
use serde::{Deserialize, Serialize};

use crate::config::Config;
use crate::metrics::Metrics;

#[derive(Debug, Clone)]
pub struct AuthContext {
    pub user_id: String,
    pub identifier: String,
    pub jti: String,
    pub device: String,
    pub expires_at: usize,
}

#[derive(Debug, thiserror::Error)]
pub enum AuthError {
    #[error("token is required")]
    MissingToken,
    #[error("token is invalid: {0}")]
    InvalidToken(String),
    #[error("token expired")]
    Expired,
    #[error("authenticated user is required")]
    MissingUser,
    #[error("token identifier is required")]
    MissingIdentifier,
    #[error("token jti is required")]
    MissingJti,
    #[error("token session is not active")]
    SessionNotActive,
    #[error("auth session store is unavailable: {0}")]
    RedisUnavailable(String),
}

impl AuthError {
    pub fn metric_reason(&self) -> &'static str {
        match self {
            Self::MissingToken => "missing_token",
            Self::InvalidToken(_) => "invalid_token",
            Self::Expired => "expired",
            Self::MissingUser => "missing_user",
            Self::MissingIdentifier => "missing_identifier",
            Self::MissingJti => "missing_jti",
            Self::SessionNotActive => "session_not_active",
            Self::RedisUnavailable(_) => "redis_unavailable",
        }
    }
}

/// JWT claims used by the existing Go token manager. `sub` / `jti` are the
/// registered claims; `user_id` / `session_id` / `device_type` are the mirrored
/// non-registered keys the Go middleware also writes.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct Claims {
    #[serde(default)]
    pub sub: String,
    #[serde(default)]
    pub user_id: String,
    #[serde(default)]
    pub identifier: String,
    #[serde(default)]
    pub jti: String,
    #[serde(default)]
    pub session_id: String,
    #[serde(default)]
    pub device_type: String,
    #[serde(default)]
    pub login_ip: String,
    #[serde(default)]
    pub iat: usize,
    #[serde(default)]
    pub exp: usize,
}

impl Claims {
    /// Build a token payload mirroring the Go `tokenPayload` layout. Useful for
    /// the bench client, tests and local smoke runs.
    pub fn access(
        user_id: impl Into<String>,
        identifier: impl Into<String>,
        jti: impl Into<String>,
        device: impl Into<String>,
        ttl: Duration,
    ) -> Self {
        let user_id = user_id.into();
        let jti = jti.into();
        let now = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap_or_default()
            .as_secs() as usize;
        Self {
            sub: user_id.clone(),
            user_id,
            identifier: identifier.into(),
            jti: jti.clone(),
            session_id: jti,
            device_type: device.into(),
            login_ip: String::new(),
            iat: now,
            exp: now.saturating_add(ttl.as_secs() as usize),
        }
    }

    pub fn resolved_user_id(&self) -> &str {
        if self.sub.trim().is_empty() {
            &self.user_id
        } else {
            &self.sub
        }
    }

    pub fn resolved_jti(&self) -> &str {
        if self.jti.trim().is_empty() {
            &self.session_id
        } else {
            &self.jti
        }
    }
}

/// Encode a claims object with HS256. Shared by the bench binary and tests.
pub fn encode_access_token(
    secret: &str,
    claims: &Claims,
) -> Result<String, jsonwebtoken::errors::Error> {
    encode(
        &Header::new(Algorithm::HS256),
        claims,
        &EncodingKey::from_secret(secret.as_bytes()),
    )
}

pub struct Authenticator {
    secret: Arc<str>,
    redis: Option<ConnectionManager>,
    redis_enabled: bool,
    key_prefix: Arc<str>,
    fail_open: bool,
    lookup_timeout: Duration,
    metrics: Arc<Metrics>,
}

impl Authenticator {
    pub async fn new(config: &Config, metrics: Arc<Metrics>) -> Self {
        let redis_enabled = !config.redis.addr.trim().is_empty();
        let redis = if redis_enabled {
            match build_redis_client(config) {
                Ok(client) => {
                    let connect = tokio::time::timeout(
                        Duration::from_secs(2),
                        ConnectionManager::new(client),
                    )
                    .await;
                    match connect {
                        Ok(Ok(manager)) => Some(manager),
                        Ok(Err(error)) => {
                            tracing::warn!(
                                error = %error,
                                fail_open = config.auth.redis_fail_open,
                                "redis unavailable at startup; using the configured fail-open policy"
                            );
                            None
                        }
                        Err(_) => {
                            tracing::warn!(
                                fail_open = config.auth.redis_fail_open,
                                "redis connection timed out at startup; using the configured fail-open policy"
                            );
                            None
                        }
                    }
                }
                Err(error) => {
                    tracing::warn!(
                        error = %error,
                        fail_open = config.auth.redis_fail_open,
                        "invalid redis configuration; using the configured fail-open policy"
                    );
                    None
                }
            }
        } else {
            None
        };

        Self {
            secret: Arc::from(config.auth.jwt_secret.as_str()),
            redis,
            redis_enabled,
            key_prefix: Arc::from(config.redis.key_prefix.as_str()),
            fail_open: config.auth.redis_fail_open,
            lookup_timeout: config.redis_lookup_timeout(),
            metrics,
        }
    }

    pub async fn authenticate(&self, token: &str) -> Result<AuthContext, AuthError> {
        let result = self.authenticate_inner(token).await;
        match &result {
            Ok(_) => self.metrics.record_auth("success"),
            Err(error) => {
                self.metrics.record_auth(error.metric_reason());
                tracing::info!(
                    reason = error.metric_reason(),
                    error = %error,
                    "websocket authentication rejected"
                );
            }
        }
        result
    }

    async fn authenticate_inner(&self, token: &str) -> Result<AuthContext, AuthError> {
        let token = token.trim();
        if token.is_empty() {
            return Err(AuthError::MissingToken);
        }

        let mut validation = Validation::new(Algorithm::HS256);
        validation.validate_exp = true;
        validation.validate_aud = false;
        validation.leeway = 0;
        validation.required_spec_claims = HashSet::from(["exp".to_owned()]);

        let decoded = decode::<Claims>(
            token,
            &DecodingKey::from_secret(self.secret.as_bytes()),
            &validation,
        )
        .map_err(|error| match error.kind() {
            ErrorKind::ExpiredSignature => AuthError::Expired,
            _ => AuthError::InvalidToken(error.to_string()),
        })?;

        let claims = decoded.claims;
        let user_id = claims.resolved_user_id().trim().to_owned();
        if user_id.is_empty() {
            return Err(AuthError::MissingUser);
        }
        if claims.identifier.trim().is_empty() {
            return Err(AuthError::MissingIdentifier);
        }
        let jti = claims.resolved_jti().trim().to_owned();
        if jti.is_empty() {
            return Err(AuthError::MissingJti);
        }
        if claims.exp == 0 {
            return Err(AuthError::Expired);
        }
        let device = claims.device_type.trim().to_owned();

        self.validate_session(&user_id, &device, &jti).await?;

        Ok(AuthContext {
            user_id,
            identifier: claims.identifier.trim().to_owned(),
            jti,
            device,
            expires_at: claims.exp,
        })
    }

    /// Re-check the Redis active-session entry for an already authenticated
    /// connection. The Go gateway runs the same check before every inbound
    /// frame, so a session revoked after the handshake stops working instead of
    /// living until the socket closes.
    pub async fn validate_session(
        &self,
        user_id: &str,
        device: &str,
        jti: &str,
    ) -> Result<(), AuthError> {
        let Some(mut redis) = self.redis.clone() else {
            if self.redis_enabled {
                self.metrics.record_redis_auth("unavailable");
                if self.fail_open {
                    tracing::warn!(
                        user_id,
                        "redis session store unavailable; allowing connection (fail-open)"
                    );
                    return Ok(());
                }
                return Err(AuthError::RedisUnavailable(
                    "redis session store is not connected".to_owned(),
                ));
            }
            self.metrics.record_redis_auth("disabled");
            return Ok(());
        };

        let key = format!("{}:{}", self.key_prefix, user_id);
        let lookup = tokio::time::timeout(
            self.lookup_timeout,
            redis.hget::<_, _, Option<String>>(key, device),
        )
        .await;

        match lookup {
            Ok(Ok(Some(active))) if active.trim() == jti => {
                self.metrics.record_redis_auth("ok");
                Ok(())
            }
            Ok(Ok(_)) => {
                self.metrics.record_redis_auth("mismatch");
                Err(AuthError::SessionNotActive)
            }
            Ok(Err(error)) => {
                self.metrics.record_redis_auth("unavailable");
                self.handle_redis_unavailable(error.to_string())
            }
            Err(_) => {
                self.metrics.record_redis_auth("timeout");
                self.handle_redis_unavailable("redis lookup timed out".to_owned())
            }
        }
    }

    fn handle_redis_unavailable(&self, reason: String) -> Result<(), AuthError> {
        if self.fail_open {
            tracing::warn!(
                reason = %reason,
                "redis session check failed; allowing connection (fail-open)"
            );
            Ok(())
        } else {
            Err(AuthError::RedisUnavailable(reason))
        }
    }

    #[cfg(test)]
    fn for_test(secret: &str, metrics: Arc<Metrics>) -> Self {
        Self {
            secret: Arc::from(secret),
            redis: None,
            redis_enabled: false,
            key_prefix: Arc::from("user_active_sessions"),
            fail_open: true,
            lookup_timeout: Duration::from_millis(100),
            metrics,
        }
    }
}

fn build_redis_client(config: &Config) -> Result<redis::Client, redis::RedisError> {
    let address = config.redis.addr.trim();
    let url = if address.starts_with("redis://") || address.starts_with("rediss://") {
        address.to_owned()
    } else {
        let (host, port) = split_host_port(address);
        let password = percent_encode_userinfo(&config.redis.password);
        let host = if host.contains(':') && !host.starts_with('[') {
            format!("[{host}]")
        } else {
            host
        };
        if password.is_empty() {
            format!("redis://{host}:{port}/{}", config.redis.db)
        } else {
            format!("redis://:{password}@{host}:{port}/{}", config.redis.db)
        }
    };
    redis::Client::open(url)
}

fn split_host_port(address: &str) -> (String, u16) {
    if let Some((host, port)) = address.rsplit_once(':') {
        if let Ok(port) = port.parse::<u16>() {
            let host = host.trim_start_matches('[').trim_end_matches(']');
            if !host.is_empty() {
                return (host.to_owned(), port);
            }
        }
    }
    (address.trim_matches(['[', ']']).to_owned(), 6379)
}

fn percent_encode_userinfo(value: &str) -> String {
    let mut encoded = String::with_capacity(value.len());
    for byte in value.bytes() {
        match byte {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'.' | b'_' | b'~' => {
                encoded.push(byte as char);
            }
            _ => encoded.push_str(&format!("%{byte:02X}")),
        }
    }
    encoded
}

#[cfg(test)]
mod tests {
    use super::*;

    fn test_metrics() -> Arc<Metrics> {
        Metrics::new("test").expect("metrics")
    }

    fn token(secret: &str, claims: &Claims) -> String {
        encode_access_token(secret, claims).expect("encode token")
    }

    #[tokio::test]
    async fn valid_token_authenticates_without_redis() {
        let metrics = test_metrics();
        let auth = Authenticator::for_test("test-secret", metrics);
        let claims = Claims::access("user-1", "alice", "jti-1", "web", Duration::from_secs(60));
        let context = auth
            .authenticate(&token("test-secret", &claims))
            .await
            .expect("valid token");
        assert_eq!(context.user_id, "user-1");
        assert_eq!(context.jti, "jti-1");
        assert_eq!(context.device, "web");
    }

    #[tokio::test]
    async fn expired_token_is_rejected() {
        let auth = Authenticator::for_test("test-secret", test_metrics());
        let mut claims = Claims::access("user-1", "alice", "jti-1", "web", Duration::from_secs(60));
        claims.exp = claims.iat.saturating_sub(10);
        let error = auth
            .authenticate(&token("test-secret", &claims))
            .await
            .expect_err("expired token");
        assert!(matches!(error, AuthError::Expired));
    }

    #[tokio::test]
    async fn wrong_secret_is_rejected() {
        let auth = Authenticator::for_test("test-secret", test_metrics());
        let claims = Claims::access("user-1", "alice", "jti-1", "web", Duration::from_secs(60));
        let error = auth
            .authenticate(&token("other-secret", &claims))
            .await
            .expect_err("bad signature");
        assert!(matches!(error, AuthError::InvalidToken(_)));
    }

    #[tokio::test]
    async fn missing_jti_is_rejected() {
        let auth = Authenticator::for_test("test-secret", test_metrics());
        let mut claims = Claims::access("user-1", "alice", "jti-1", "web", Duration::from_secs(60));
        claims.jti.clear();
        claims.session_id.clear();
        let error = auth
            .authenticate(&token("test-secret", &claims))
            .await
            .expect_err("missing jti");
        assert!(matches!(error, AuthError::MissingJti));
    }

    #[tokio::test]
    async fn missing_identifier_is_rejected() {
        let auth = Authenticator::for_test("test-secret", test_metrics());
        let mut claims = Claims::access("user-1", "alice", "jti-1", "web", Duration::from_secs(60));
        claims.identifier.clear();
        let error = auth
            .authenticate(&token("test-secret", &claims))
            .await
            .expect_err("missing identifier");
        assert!(matches!(error, AuthError::MissingIdentifier));
    }

    #[test]
    fn host_port_parsing_handles_default_port_and_ipv6() {
        assert_eq!(split_host_port("redis:6379"), ("redis".to_owned(), 6379));
        assert_eq!(split_host_port("redis"), ("redis".to_owned(), 6379));
        assert_eq!(split_host_port("[::1]:6380"), ("::1".to_owned(), 6380));
    }

    #[test]
    fn userinfo_is_percent_encoded() {
        assert_eq!(percent_encode_userinfo("a:b@c/d"), "a%3Ab%40c%2Fd");
        assert_eq!(
            percent_encode_userinfo("simple-password_1"),
            "simple-password_1"
        );
    }
}
