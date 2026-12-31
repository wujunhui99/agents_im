//! Server composition: HTTP/WS listener, gRPC push listener, shared state and
//! graceful shutdown.

use std::net::SocketAddr;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;

use axum::Router;
use tokio::net::TcpListener;
use tokio::task::JoinHandle;
use tokio_stream::wrappers::TcpListenerStream;
use tokio_util::sync::CancellationToken;

use crate::auth::Authenticator;
use crate::config::Config;
use crate::metrics::Metrics;
use crate::msg_rpc::{MsgRpc, MsgRpcClient};
use crate::protocol::gateway::gateway_service_server::GatewayServiceServer;
use crate::push::PushService;
use crate::registry::Registry;
use crate::ws;

#[derive(Clone)]
pub struct AppState {
    pub config: Arc<Config>,
    pub metrics: Arc<Metrics>,
    pub auth: Arc<Authenticator>,
    pub registry: Arc<Registry>,
    /// Shared messages client for the Phase A command proxy.
    pub msg_rpc: Arc<dyn MsgRpc>,
    /// Reported in `HeartbeatAck.instance_id`.
    pub instance_id: Arc<str>,
    pub shutting_down: Arc<AtomicBool>,
}

impl AppState {
    pub fn router(&self) -> Router {
        ws::router(self.clone())
    }
}

/// A running prototype server. `http_addr` / `grpc_addr` expose the bound
/// addresses (including an ephemeral port when configured with `:0`), which the
/// integration test uses.
pub struct WsFanoutServer {
    pub http_addr: SocketAddr,
    pub grpc_addr: SocketAddr,
    state: AppState,
    shutdown: CancellationToken,
    http_task: JoinHandle<()>,
    grpc_task: JoinHandle<()>,
}

impl WsFanoutServer {
    pub async fn start(config: Config) -> anyhow::Result<Self> {
        config.validate()?;
        let metrics = Metrics::new(env!("CARGO_PKG_VERSION"))?;
        let auth = Arc::new(Authenticator::new(&config, metrics.clone()).await);
        let registry = Arc::new(Registry::new(
            metrics.clone(),
            config.server.max_connections_per_user,
            config.fanout.overflow_policy,
        ));
        // Lazily connected: a rolling messages does not block startup; the first
        // command then fails with Unavailable and is mapped like any RPC error.
        let msg_rpc: Arc<dyn MsgRpc> = Arc::new(MsgRpcClient::connect_lazy(
            &config.msg_rpc.addr,
            config.msg_rpc_timeout(),
        )?);
        let instance_id: Arc<str> = Arc::from(resolve_instance_id(&config));
        let state = AppState {
            config: Arc::new(config.clone()),
            metrics: metrics.clone(),
            auth,
            registry: registry.clone(),
            msg_rpc,
            instance_id,
            shutting_down: Arc::new(AtomicBool::new(false)),
        };

        let http_listener = TcpListener::bind(&config.server.listen).await?;
        let http_addr = http_listener.local_addr()?;
        let grpc_listener = TcpListener::bind(&config.server.grpc_listen).await?;
        let grpc_addr = grpc_listener.local_addr()?;

        let shutdown = CancellationToken::new();

        let app = state.router();
        let http_shutdown = shutdown.clone();
        let http_task = tokio::spawn(async move {
            let result = axum::serve(http_listener, app)
                .with_graceful_shutdown(async move { http_shutdown.cancelled().await })
                .await;
            if let Err(error) = result {
                tracing::error!(error = %error, "http/websocket server stopped");
            }
        });

        let push_service = PushService::new(registry, metrics);
        let grpc_shutdown = shutdown.clone();
        let grpc_task = tokio::spawn(async move {
            let incoming = TcpListenerStream::new(grpc_listener);
            let result = tonic::transport::Server::builder()
                .add_service(GatewayServiceServer::new(push_service))
                .serve_with_incoming_shutdown(
                    incoming,
                    async move { grpc_shutdown.cancelled().await },
                )
                .await;
            if let Err(error) = result {
                tracing::error!(error = %error, "grpc push server stopped");
            }
        });

        Ok(Self {
            http_addr,
            grpc_addr,
            state,
            shutdown,
            http_task,
            grpc_task,
        })
    }

    pub fn state(&self) -> &AppState {
        &self.state
    }

    /// Stop accepting, flush and close every WebSocket connection, then wait for
    /// both servers to finish. A stuck connection is aborted after the configured
    /// shutdown timeout plus a small grace period.
    pub async fn shutdown(self) {
        let Self {
            state,
            shutdown,
            mut http_task,
            mut grpc_task,
            ..
        } = self;

        tracing::info!("shutdown requested");
        state.shutting_down.store(true, Ordering::Release);
        shutdown.cancel();

        state
            .registry
            .shutdown(state.config.shutdown_timeout())
            .await;

        let grace = state.config.shutdown_timeout() + std::time::Duration::from_secs(5);
        if tokio::time::timeout(grace, &mut http_task).await.is_err() {
            tracing::warn!("http server did not stop in time; aborting");
            http_task.abort();
        }
        if tokio::time::timeout(grace, &mut grpc_task).await.is_err() {
            tracing::warn!("grpc server did not stop in time; aborting");
            grpc_task.abort();
        }
        tracing::info!(
            connections = state.registry.active_connections(),
            "shutdown complete"
        );
    }
}

/// `server.instance_id`, else `WSFANOUT_INSTANCE_ID`, else the pod hostname.
fn resolve_instance_id(config: &Config) -> String {
    let configured = config.server.instance_id.trim();
    if !configured.is_empty() {
        return configured.to_owned();
    }
    for key in ["WSFANOUT_INSTANCE_ID", "HOSTNAME"] {
        if let Ok(value) = std::env::var(key) {
            let value = value.trim();
            if !value.is_empty() {
                return value.to_owned();
            }
        }
    }
    "wsfanout".to_owned()
}
