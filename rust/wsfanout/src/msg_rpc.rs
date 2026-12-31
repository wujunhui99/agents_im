//! messages gRPC client used by the Phase A WebSocket command proxy.
//!
//! One long-lived `tonic` channel per process is shared by every WebSocket
//! connection. `tonic`/HTTP/2 multiplexes concurrent calls over that channel, so
//! "reuse" does not mean opening a TCP connection per client socket. The channel
//! is created with [`Endpoint::connect_lazy`], which keeps `wsfanout` startable
//! while messages is rolling; a dead upstream then surfaces as the usual
//! `Unavailable` status on the first command instead of a failed startup.
//!
//! Every call has a hard deadline (`msg_rpc.timeout_ms`, default 5s). A timeout
//! becomes `DeadlineExceeded`, which the command error mapper renders the same
//! way the Go gateway renders a failed RPC (`INTERNAL`).

use std::future::Future;
use std::time::Duration;

use tonic::transport::{Channel, Endpoint};
use tonic::{Response, Status};

use crate::protocol::msg;
use crate::protocol::msg::msg_client::MsgClient;

/// The four messages calls the WS command surface needs.
///
/// A trait (instead of exposing the generated client everywhere) keeps command
/// mapping unit-testable and gives integration tests a seam for a mock gRPC
/// server without a live messages.
#[tonic::async_trait]
pub trait MsgRpc: Send + Sync {
    async fn send_message(
        &self,
        request: msg::SendMessageRequest,
    ) -> Result<msg::SendMessageResponse, Status>;

    async fn pull_messages(
        &self,
        request: msg::PullMessagesRequest,
    ) -> Result<msg::PullMessagesResponse, Status>;

    async fn get_conversations_seq_state(
        &self,
        request: msg::GetConversationsSeqStateRequest,
    ) -> Result<msg::GetConversationsSeqStateResponse, Status>;

    async fn mark_conversation_as_read(
        &self,
        request: msg::MarkConversationAsReadRequest,
    ) -> Result<msg::MarkConversationAsReadResponse, Status>;
}

/// Tonic-backed [`MsgRpc`] sharing one lazily connected channel.
#[derive(Clone)]
pub struct MsgRpcClient {
    client: MsgClient<Channel>,
    timeout: Duration,
}

impl MsgRpcClient {
    /// Build a lazily connected client. `addr` may be `host:port`,
    /// `http://host:port` or `https://host:port`.
    pub fn connect_lazy(addr: &str, timeout: Duration) -> Result<Self, tonic::transport::Error> {
        let endpoint = Endpoint::from_shared(normalize_endpoint(addr))?
            .connect_timeout(timeout)
            .timeout(timeout);
        Ok(Self {
            client: MsgClient::new(endpoint.connect_lazy()),
            timeout,
        })
    }

    pub fn timeout(&self) -> Duration {
        self.timeout
    }
}

#[tonic::async_trait]
impl MsgRpc for MsgRpcClient {
    async fn send_message(
        &self,
        request: msg::SendMessageRequest,
    ) -> Result<msg::SendMessageResponse, Status> {
        let mut client = self.client.clone();
        finish(self.timeout, client.send_message(request)).await
    }

    async fn pull_messages(
        &self,
        request: msg::PullMessagesRequest,
    ) -> Result<msg::PullMessagesResponse, Status> {
        let mut client = self.client.clone();
        finish(self.timeout, client.pull_messages(request)).await
    }

    async fn get_conversations_seq_state(
        &self,
        request: msg::GetConversationsSeqStateRequest,
    ) -> Result<msg::GetConversationsSeqStateResponse, Status> {
        let mut client = self.client.clone();
        finish(self.timeout, client.get_conversations_seq_state(request)).await
    }

    async fn mark_conversation_as_read(
        &self,
        request: msg::MarkConversationAsReadRequest,
    ) -> Result<msg::MarkConversationAsReadResponse, Status> {
        let mut client = self.client.clone();
        finish(self.timeout, client.mark_conversation_as_read(request)).await
    }
}

async fn finish<T>(
    timeout: Duration,
    call: impl Future<Output = Result<Response<T>, Status>>,
) -> Result<T, Status> {
    match tokio::time::timeout(timeout, call).await {
        Ok(Ok(response)) => Ok(response.into_inner()),
        Ok(Err(status)) => Err(status),
        Err(_) => Err(Status::deadline_exceeded("messages request timed out")),
    }
}

fn normalize_endpoint(addr: &str) -> String {
    let addr = addr.trim();
    if addr.starts_with("http://") || addr.starts_with("https://") {
        addr.to_owned()
    } else {
        format!("http://{addr}")
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn endpoint_normalization_accepts_host_port_and_urls() {
        assert_eq!(normalize_endpoint("messages:9098"), "http://messages:9098");
        assert_eq!(
            normalize_endpoint(" http://127.0.0.1:9098 "),
            "http://127.0.0.1:9098"
        );
        assert_eq!(
            normalize_endpoint("https://messages.example"),
            "https://messages.example"
        );
    }

    #[tokio::test]
    async fn lazy_client_accepts_a_valid_endpoint() {
        let client = MsgRpcClient::connect_lazy("127.0.0.1:19098", Duration::from_millis(500))
            .expect("valid endpoint");
        assert_eq!(client.timeout(), Duration::from_millis(500));
    }

    #[tokio::test]
    async fn lazy_client_rejects_an_invalid_endpoint() {
        assert!(MsgRpcClient::connect_lazy("http://", Duration::from_secs(1)).is_err());
    }
}
