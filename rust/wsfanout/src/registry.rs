//! Local connection registry and fanout routing.
//!
//! `user_id -> {connection_id -> Connection}`. A user may hold several local
//! connections in this prototype (the Go gateway currently replaces earlier
//! connections on register; see the design doc for that difference).
//!
//! Each connection has a bounded event queue consumed by exactly one writer
//! task. Routing uses `try_send`: a full queue is handled by the configured
//! overflow policy (disconnect by default) rather than blocking the gRPC push
//! caller.

use std::collections::HashMap;
use std::sync::atomic::{AtomicBool, AtomicI64, Ordering};
use std::sync::{Arc, RwLock};
use std::time::{Instant, SystemTime, UNIX_EPOCH};

use tokio::sync::mpsc;
use tokio::sync::Notify;
use tokio_util::sync::CancellationToken;

use crate::commands::CommandLimiter;
use crate::config::OverflowPolicy;
use crate::metrics::Metrics;
use crate::protocol::ws;

/// ACK/heartbeat lane capacity. The reader executes at most one command at a
/// time per connection, so this only needs to absorb a writer that is briefly
/// busy; a full lane means the socket is stuck and the connection is kicked.
pub const PRIORITY_QUEUE_CAPACITY: usize = 64;

/// Shutdown is out-of-band from the event queue so it never waits behind a
/// message burst.
#[derive(Debug)]
pub enum Control {
    Shutdown,
    /// Close with an explicit WebSocket close code (for example 4002 when the
    /// Redis session was revoked after the handshake).
    Close {
        code: u16,
        reason: String,
    },
}

#[derive(Debug, Clone)]
pub struct NewConnection {
    pub id: String,
    pub user_id: String,
    pub device: String,
    pub jti: String,
    pub remote_addr: String,
    pub queue_capacity: usize,
    pub command_rate_limit_per_second: u32,
    pub command_rate_limit_burst: u32,
}

/// Receivers owned by the connection's writer task.
pub struct ConnectionChannels {
    pub events: mpsc::Receiver<Arc<ws::ServerEvent>>,
    pub priority: mpsc::Receiver<Arc<ws::ServerEvent>>,
    pub control: mpsc::UnboundedReceiver<Control>,
}

pub struct Connection {
    pub id: String,
    pub user_id: String,
    pub device: String,
    pub jti: String,
    pub remote_addr: String,
    pub connected_at: Instant,
    pub event_tx: mpsc::Sender<Arc<ws::ServerEvent>>,
    /// Command ACKs and heartbeat ACKs: drained before `event_tx`.
    pub priority_tx: mpsc::Sender<Arc<ws::ServerEvent>>,
    pub control_tx: mpsc::UnboundedSender<Control>,
    pub limiter: CommandLimiter,
    /// Kicked (slow consumer / socket error): close immediately, do not drain.
    pub cancel: CancellationToken,
    /// Process shutdown: drain the queued events, then close.
    pub graceful: CancellationToken,
    closed: AtomicBool,
    closing: AtomicBool,
    done: AtomicBool,
    done_notify: Notify,
    last_pong_ms: AtomicI64,
}

impl Connection {
    pub fn new(spec: NewConnection) -> (Arc<Self>, ConnectionChannels) {
        let (event_tx, event_rx) = mpsc::channel(spec.queue_capacity.max(1));
        let (priority_tx, priority_rx) = mpsc::channel(PRIORITY_QUEUE_CAPACITY);
        let (control_tx, control_rx) = mpsc::unbounded_channel();
        let limiter = CommandLimiter::new(
            spec.command_rate_limit_per_second,
            spec.command_rate_limit_burst,
        );
        let connection = Arc::new(Self {
            id: spec.id,
            user_id: spec.user_id,
            device: spec.device,
            jti: spec.jti,
            remote_addr: spec.remote_addr,
            connected_at: Instant::now(),
            event_tx,
            priority_tx,
            control_tx,
            limiter,
            cancel: CancellationToken::new(),
            graceful: CancellationToken::new(),
            closed: AtomicBool::new(false),
            closing: AtomicBool::new(false),
            done: AtomicBool::new(false),
            done_notify: Notify::new(),
            last_pong_ms: AtomicI64::new(now_millis()),
        });
        (
            connection,
            ConnectionChannels {
                events: event_rx,
                priority: priority_rx,
                control: control_rx,
            },
        )
    }

    pub fn is_closed(&self) -> bool {
        self.closed.load(Ordering::Acquire)
    }

    pub fn is_done(&self) -> bool {
        self.done.load(Ordering::Acquire)
    }

    pub fn mark_done(&self) {
        self.closed.store(true, Ordering::Release);
        if !self.done.swap(true, Ordering::AcqRel) {
            self.done_notify.notify_waiters();
        }
    }

    /// Slow consumer or broken socket: stop buffering and close immediately.
    pub fn kick(&self, reason: &str) {
        if !self.closed.swap(true, Ordering::AcqRel) {
            tracing::warn!(
                connection_id = %self.id,
                user_id = %self.user_id,
                reason,
                "closing websocket connection"
            );
            self.cancel.cancel();
        }
    }

    pub fn request_shutdown(&self) {
        self.graceful.cancel();
        self.control_tx.send(Control::Shutdown).ok();
    }

    /// Queue an ACK/heartbeat response on the priority lane. Returns false and
    /// kicks the connection when the writer cannot keep up.
    pub fn send_priority(&self, event: Arc<ws::ServerEvent>) -> bool {
        match self.priority_tx.try_send(event) {
            Ok(()) => true,
            // The writer already exited (client close/shutdown): not an error.
            Err(mpsc::error::TrySendError::Closed(_)) => false,
            Err(error @ mpsc::error::TrySendError::Full(_)) => {
                tracing::warn!(
                    connection_id = %self.id,
                    user_id = %self.user_id,
                    error = %error,
                    "command response queue full"
                );
                self.kick("command response queue overflow");
                false
            }
        }
    }

    /// Ask the writer to close with a specific WebSocket close code. Used when
    /// the session check fails after the handshake (Go closes with 4002).
    pub fn request_close(&self, code: u16, reason: &str) {
        if !self.closing.swap(true, Ordering::AcqRel) {
            self.control_tx
                .send(Control::Close {
                    code,
                    reason: reason.to_owned(),
                })
                .ok();
        }
    }

    pub fn is_closing(&self) -> bool {
        self.closing.load(Ordering::Acquire)
    }

    pub fn touch_pong(&self) {
        self.last_pong_ms.store(now_millis(), Ordering::Release);
    }

    pub fn last_pong_age(&self) -> std::time::Duration {
        let elapsed = now_millis().saturating_sub(self.last_pong_ms.load(Ordering::Acquire));
        std::time::Duration::from_millis(elapsed.max(0) as u64)
    }

    pub async fn wait_done(&self, deadline: tokio::time::Instant) -> bool {
        if self.is_done() {
            return true;
        }
        let notified = self.done_notify.notified();
        if self.is_done() {
            return true;
        }
        tokio::time::timeout_at(deadline, notified).await.is_ok()
    }
}

#[derive(Debug, PartialEq, Eq)]
pub enum DispatchOutcome {
    Delivered { connections: usize },
    Offline,
    Failed { error: String },
}

#[derive(Debug, thiserror::Error, PartialEq, Eq)]
pub enum RegisterError {
    #[error("too many connections for user {user_id}: limit {limit}")]
    TooManyConnections { user_id: String, limit: usize },
}

pub struct Registry {
    users: RwLock<HashMap<String, HashMap<String, Arc<Connection>>>>,
    metrics: Arc<Metrics>,
    max_connections_per_user: usize,
    overflow_policy: OverflowPolicy,
}

impl Registry {
    pub fn new(
        metrics: Arc<Metrics>,
        max_connections_per_user: usize,
        overflow_policy: OverflowPolicy,
    ) -> Self {
        Self {
            users: RwLock::new(HashMap::new()),
            metrics,
            max_connections_per_user,
            overflow_policy,
        }
    }

    pub fn register(&self, connection: Arc<Connection>) -> Result<(), RegisterError> {
        let mut users = self
            .users
            .write()
            .unwrap_or_else(|error| error.into_inner());
        let user_connections = users.entry(connection.user_id.clone()).or_default();
        if self.max_connections_per_user > 0
            && user_connections.len() >= self.max_connections_per_user
        {
            self.metrics
                .connections_total
                .with_label_values(&["rejected"])
                .inc();
            return Err(RegisterError::TooManyConnections {
                user_id: connection.user_id.clone(),
                limit: self.max_connections_per_user,
            });
        }
        user_connections.insert(connection.id.clone(), connection);
        drop(users);

        self.metrics
            .connections_total
            .with_label_values(&["accepted"])
            .inc();
        self.metrics.connections_active.inc();
        Ok(())
    }

    pub fn unregister(&self, connection: &Arc<Connection>) {
        // Mark closed before removing so a concurrent dispatch that already
        // cloned the Arc sees a closed connection instead of enqueueing into a
        // queue whose writer is about to exit.
        connection.mark_done();
        let mut removed = false;
        {
            let mut users = self
                .users
                .write()
                .unwrap_or_else(|error| error.into_inner());
            if let Some(user_connections) = users.get_mut(&connection.user_id) {
                removed = user_connections.remove(&connection.id).is_some();
                if user_connections.is_empty() {
                    users.remove(&connection.user_id);
                }
            }
        }
        if removed {
            self.metrics.connections_active.dec();
        }
    }

    pub fn connections_for(&self, user_id: &str) -> Vec<Arc<Connection>> {
        let users = self.users.read().unwrap_or_else(|error| error.into_inner());
        users
            .get(user_id)
            .map(|connections| connections.values().cloned().collect())
            .unwrap_or_default()
    }

    /// Route one event to every local connection of `user_id`.
    pub fn dispatch(&self, user_id: &str, event: Arc<ws::ServerEvent>) -> DispatchOutcome {
        let connections = self.connections_for(user_id);
        if connections.is_empty() {
            return DispatchOutcome::Offline;
        }

        let mut delivered = 0usize;
        let mut errors: Vec<String> = Vec::new();
        for connection in connections {
            if connection.is_closed() {
                self.metrics.record_dropped("connection_closed");
                errors.push(format!("connection {} is closed", connection.id));
                continue;
            }
            match connection.event_tx.try_send(event.clone()) {
                Ok(()) => delivered += 1,
                Err(mpsc::error::TrySendError::Full(_)) => {
                    self.metrics.record_dropped("queue_full");
                    match self.overflow_policy {
                        OverflowPolicy::Disconnect => {
                            connection.kick("outbound queue overflow");
                            errors.push(format!(
                                "connection {} outbound queue overflow; disconnected",
                                connection.id
                            ));
                        }
                        OverflowPolicy::Drop => {
                            errors.push(format!(
                                "connection {} outbound queue overflow; event dropped",
                                connection.id
                            ));
                        }
                    }
                }
                Err(mpsc::error::TrySendError::Closed(_)) => {
                    self.metrics.record_dropped("connection_closed");
                    errors.push(format!("connection {} is closed", connection.id));
                }
            }
        }

        if delivered > 0 {
            DispatchOutcome::Delivered {
                connections: delivered,
            }
        } else {
            DispatchOutcome::Failed {
                error: errors.join("; "),
            }
        }
    }

    pub fn active_connections(&self) -> usize {
        let users = self.users.read().unwrap_or_else(|error| error.into_inner());
        users.values().map(HashMap::len).sum()
    }

    pub fn all_connections(&self) -> Vec<Arc<Connection>> {
        let users = self.users.read().unwrap_or_else(|error| error.into_inner());
        users
            .values()
            .flat_map(|connections| connections.values().cloned())
            .collect()
    }

    /// Stop accepting, ask every writer to drain and close, then force-close any
    /// connection that did not finish before `timeout`.
    pub async fn shutdown(&self, timeout: std::time::Duration) {
        let connections = self.all_connections();
        if connections.is_empty() {
            return;
        }
        tracing::info!(
            connections = connections.len(),
            "draining websocket connections"
        );
        for connection in &connections {
            connection.request_shutdown();
        }

        let deadline = tokio::time::Instant::now() + timeout;
        let mut forced = 0usize;
        for connection in &connections {
            if !connection.wait_done(deadline).await {
                forced += 1;
                connection.kick("graceful shutdown timeout");
            }
        }
        if forced > 0 {
            tracing::warn!(forced, "force-closed websocket connections at shutdown");
        }
    }
}

fn now_millis() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|duration| duration.as_millis() as i64)
        .unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use super::*;
    use tokio::sync::mpsc::error::TryRecvError;

    fn test_metrics() -> Arc<Metrics> {
        Metrics::new("test").expect("metrics")
    }

    fn connection(user_id: &str, queue_capacity: usize) -> Arc<Connection> {
        let (connection, _channels) = Connection::new(NewConnection {
            id: uuid::Uuid::new_v4().to_string(),
            user_id: user_id.to_owned(),
            device: "web".to_owned(),
            jti: "jti".to_owned(),
            remote_addr: "127.0.0.1:1234".to_owned(),
            queue_capacity,
            command_rate_limit_per_second: 0,
            command_rate_limit_burst: 0,
        });
        connection
    }

    #[tokio::test]
    async fn dispatch_reaches_every_connection_of_a_user() {
        let metrics = test_metrics();
        let registry = Registry::new(metrics, 0, OverflowPolicy::Disconnect);
        let (conn_a, mut channels_a) = Connection::new(NewConnection {
            id: "a".to_owned(),
            user_id: "u1".to_owned(),
            device: "web".to_owned(),
            jti: "jti-a".to_owned(),
            remote_addr: "127.0.0.1:1".to_owned(),
            queue_capacity: 8,
            command_rate_limit_per_second: 0,
            command_rate_limit_burst: 0,
        });
        let (conn_b, mut channels_b) = Connection::new(NewConnection {
            id: "b".to_owned(),
            user_id: "u1".to_owned(),
            device: "ios".to_owned(),
            jti: "jti-b".to_owned(),
            remote_addr: "127.0.0.1:2".to_owned(),
            queue_capacity: 8,
            command_rate_limit_per_second: 0,
            command_rate_limit_burst: 0,
        });
        registry.register(conn_a).expect("register a");
        registry.register(conn_b).expect("register b");

        let event = Arc::new(ws::ServerEvent::default());
        let outcome = registry.dispatch("u1", event);
        assert_eq!(outcome, DispatchOutcome::Delivered { connections: 2 });
        assert!(channels_a.events.recv().await.is_some());
        assert!(channels_b.events.recv().await.is_some());
        assert_eq!(registry.active_connections(), 2);
    }

    #[tokio::test]
    async fn offline_user_is_reported_without_error() {
        let registry = Registry::new(test_metrics(), 0, OverflowPolicy::Disconnect);
        assert_eq!(
            registry.dispatch("nobody", Arc::new(ws::ServerEvent::default())),
            DispatchOutcome::Offline
        );
    }

    #[tokio::test]
    async fn queue_overflow_disconnects_the_slow_client() {
        let metrics = test_metrics();
        let registry = Registry::new(metrics, 0, OverflowPolicy::Disconnect);
        let (connection, mut channels) = Connection::new(NewConnection {
            id: "slow".to_owned(),
            user_id: "u1".to_owned(),
            device: "web".to_owned(),
            jti: "jti".to_owned(),
            remote_addr: "127.0.0.1:1".to_owned(),
            queue_capacity: 1,
            command_rate_limit_per_second: 0,
            command_rate_limit_burst: 0,
        });
        connection
            .event_tx
            .try_send(Arc::new(ws::ServerEvent::default()))
            .expect("fill queue");
        registry.register(connection.clone()).expect("register");

        let outcome = registry.dispatch("u1", Arc::new(ws::ServerEvent::default()));
        assert!(matches!(outcome, DispatchOutcome::Failed { .. }));
        assert!(connection.cancel.is_cancelled());
        // The first event is still queued; the overflow event is not.
        assert!(channels.events.try_recv().is_ok());
        assert!(matches!(
            channels.events.try_recv(),
            Err(TryRecvError::Empty)
        ));
    }

    #[tokio::test]
    async fn max_connections_per_user_is_enforced() {
        let registry = Registry::new(test_metrics(), 1, OverflowPolicy::Disconnect);
        registry.register(connection("u1", 4)).expect("first");
        let error = registry.register(connection("u1", 4)).expect_err("limit");
        assert!(matches!(
            error,
            RegisterError::TooManyConnections { limit: 1, .. }
        ));
    }

    #[tokio::test]
    async fn unregister_removes_the_connection() {
        let metrics = test_metrics();
        let registry = Registry::new(metrics, 0, OverflowPolicy::Disconnect);
        let conn = connection("u1", 4);
        registry.register(conn.clone()).expect("register");
        assert_eq!(registry.active_connections(), 1);
        registry.unregister(&conn);
        assert_eq!(registry.active_connections(), 0);
        assert!(conn.is_done());
        assert_eq!(
            registry.dispatch("u1", Arc::new(ws::ServerEvent::default())),
            DispatchOutcome::Offline
        );
    }
}
