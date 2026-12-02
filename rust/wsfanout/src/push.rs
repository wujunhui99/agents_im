//! `gateway.v1.GatewayService` implementation (downlink push only).
//!
//! Contract parity with the Go gateway:
//!
//! - one result per request event, aligned by `index`;
//! - a bad event_json fails only that event;
//! - an empty `events` list or more than 128 events is `InvalidArgument`;
//! - per-recipient status is `delivered` / `offline` / `failed`;
//! - delivery is at-least-once; duplicate frames share `server_msg_id` and the
//!   client deduplicates.

use std::collections::HashSet;
use std::sync::Arc;

use tonic::{Request, Response, Status};

use crate::metrics::Metrics;
use crate::protocol;
use crate::protocol::gateway::gateway_service_server::GatewayService;
use crate::protocol::gateway::{
    BatchPushEventsReq, BatchPushEventsResp, BatchPushOneMsgReq, BatchPushOneMsgResp, PushEvent,
    PushEventResult, RecipientDeliveryResult,
};
use crate::registry::{DispatchOutcome, Registry};

/// Same cap as the Go gateway (`MaxBatchEvents`).
pub const MAX_BATCH_EVENTS: usize = 128;

pub struct PushService {
    registry: Arc<Registry>,
    metrics: Arc<Metrics>,
}

impl PushService {
    pub fn new(registry: Arc<Registry>, metrics: Arc<Metrics>) -> Self {
        Self { registry, metrics }
    }

    fn route_events(&self, events: Vec<PushEvent>) -> Vec<PushEventResult> {
        let mut results = Vec::with_capacity(events.len());

        for (index, push_event) in events.into_iter().enumerate() {
            let mut result = PushEventResult {
                index: index as i32,
                recipients: Vec::new(),
                error: String::new(),
            };

            let server_event = match protocol::server_event_from_push_event(&push_event) {
                Ok(event) => Arc::new(event),
                Err(error) => {
                    self.metrics
                        .grpc_push_errors_total
                        .with_label_values(&["decode"])
                        .inc();
                    tracing::warn!(
                        index,
                        conversation_id = %push_event.conversation_id,
                        error = %error,
                        "batch push event decode failed"
                    );
                    result.error = error.to_string();
                    results.push(result);
                    continue;
                }
            };

            // Go's DeliverEvents rejects an empty envelope conversation_id
            // before looking at the event data. Keep that per-event behavior.
            if push_event.conversation_id.trim().is_empty() {
                self.metrics
                    .grpc_push_errors_total
                    .with_label_values(&["missing_conversation"])
                    .inc();
                result.recipients.push(RecipientDeliveryResult {
                    user_id: String::new(),
                    status: "failed".to_owned(),
                    error: "conversation_id is required".to_owned(),
                });
                results.push(result);
                continue;
            }

            let mut seen = HashSet::new();
            for user_id in &push_event.push_to_user_ids {
                let user_id = user_id.trim();
                if user_id.is_empty() || !seen.insert(user_id.to_owned()) {
                    continue;
                }
                let outcome = self.registry.dispatch(user_id, server_event.clone());
                let recipient = match outcome {
                    DispatchOutcome::Delivered { .. } => RecipientDeliveryResult {
                        user_id: user_id.to_owned(),
                        status: "delivered".to_owned(),
                        error: String::new(),
                    },
                    DispatchOutcome::Offline => RecipientDeliveryResult {
                        user_id: user_id.to_owned(),
                        status: "offline".to_owned(),
                        error: String::new(),
                    },
                    DispatchOutcome::Failed { error } => RecipientDeliveryResult {
                        user_id: user_id.to_owned(),
                        status: "failed".to_owned(),
                        error,
                    },
                };
                self.metrics.record_recipient(&recipient.status);
                result.recipients.push(recipient);
            }

            self.metrics.grpc_push_events_total.inc();
            results.push(result);
        }

        results
    }
}

#[tonic::async_trait]
impl GatewayService for PushService {
    async fn batch_push_events(
        &self,
        request: Request<BatchPushEventsReq>,
    ) -> Result<Response<BatchPushEventsResp>, Status> {
        let request = request.into_inner();
        if request.events.is_empty() {
            self.metrics
                .grpc_push_errors_total
                .with_label_values(&["empty_batch"])
                .inc();
            return Err(Status::invalid_argument("events are required"));
        }
        if request.events.len() > MAX_BATCH_EVENTS {
            self.metrics
                .grpc_push_errors_total
                .with_label_values(&["batch_too_large"])
                .inc();
            return Err(Status::invalid_argument(format!(
                "too many events: {} > {MAX_BATCH_EVENTS}",
                request.events.len()
            )));
        }

        self.metrics.grpc_inflight.inc();
        let results = self.route_events(request.events);
        self.metrics.grpc_inflight.dec();

        Ok(Response::new(BatchPushEventsResp { results }))
    }

    async fn batch_push_one_msg(
        &self,
        request: Request<BatchPushOneMsgReq>,
    ) -> Result<Response<BatchPushOneMsgResp>, Status> {
        let request = request.into_inner();
        let push_event = PushEvent {
            event_type: String::new(),
            conversation_id: request.conversation_id,
            push_to_user_ids: request.push_to_user_ids,
            event_json: request.event_json,
            trace_id: String::new(),
        };
        self.metrics.grpc_inflight.inc();
        let results = self.route_events(vec![push_event]);
        self.metrics.grpc_inflight.dec();

        let mut results = results;
        let result = results.pop().unwrap_or_default();
        if !result.error.is_empty() {
            return Err(Status::invalid_argument(result.error));
        }
        Ok(Response::new(BatchPushOneMsgResp {
            recipients: result.recipients,
        }))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::OverflowPolicy;
    use crate::protocol::ws;
    use crate::registry::{Connection, NewConnection};
    use tokio::sync::mpsc;

    fn test_service() -> (PushService, Arc<Registry>, Arc<Metrics>) {
        let metrics = Metrics::new("test").expect("metrics");
        let registry = Arc::new(Registry::new(
            metrics.clone(),
            0,
            OverflowPolicy::Disconnect,
        ));
        (
            PushService::new(registry.clone(), metrics.clone()),
            registry,
            metrics,
        )
    }

    fn register_user(registry: &Registry, user_id: &str) -> mpsc::Receiver<Arc<ws::ServerEvent>> {
        let (connection, channels) = Connection::new(NewConnection {
            id: uuid::Uuid::new_v4().to_string(),
            user_id: user_id.to_owned(),
            device: "web".to_owned(),
            jti: "jti".to_owned(),
            remote_addr: "127.0.0.1:1".to_owned(),
            queue_capacity: 8,
            command_rate_limit_per_second: 0,
            command_rate_limit_burst: 0,
        });
        registry.register(connection).expect("register");
        channels.events
    }

    fn push_event(user_id: &str) -> PushEvent {
        PushEvent {
            event_type: "message_received".to_owned(),
            conversation_id: "c1".to_owned(),
            push_to_user_ids: vec![user_id.to_owned()],
            event_json: br#"{"type":"message_received","data":{"server_msg_id":"m1","conversation_id":"c1","seq":1,"content_type":"text","content":"hi"}}"#.to_vec(),
            trace_id: String::new(),
        }
    }

    #[tokio::test]
    async fn batch_push_routes_to_local_connection() {
        let (service, registry, _metrics) = test_service();
        let mut rx = register_user(&registry, "u1");
        let response = service
            .batch_push_events(Request::new(BatchPushEventsReq {
                events: vec![push_event("u1"), push_event("offline-user")],
            }))
            .await
            .expect("push")
            .into_inner();

        assert_eq!(response.results.len(), 2);
        assert_eq!(response.results[0].recipients[0].status, "delivered");
        assert_eq!(response.results[1].recipients[0].status, "offline");
        assert!(rx.recv().await.is_some());
    }

    #[tokio::test]
    async fn bad_event_json_fails_only_that_event() {
        let (service, registry, _metrics) = test_service();
        let _rx = register_user(&registry, "u1");
        let mut bad = push_event("u1");
        bad.event_json = b"{not json".to_vec();
        let response = service
            .batch_push_events(Request::new(BatchPushEventsReq {
                events: vec![bad, push_event("u1")],
            }))
            .await
            .expect("push")
            .into_inner();
        assert!(!response.results[0].error.is_empty());
        assert!(response.results[1].error.is_empty());
        assert_eq!(response.results[1].recipients[0].status, "delivered");
    }

    #[tokio::test]
    async fn empty_batch_is_invalid_argument() {
        let (service, _registry, _metrics) = test_service();
        let error = service
            .batch_push_events(Request::new(BatchPushEventsReq { events: vec![] }))
            .await
            .expect_err("empty batch");
        assert_eq!(error.code(), tonic::Code::InvalidArgument);
    }

    #[tokio::test]
    async fn batch_push_one_msg_is_supported_for_compatibility() {
        let (service, registry, _metrics) = test_service();
        let _rx = register_user(&registry, "u1");
        let response = service
            .batch_push_one_msg(Request::new(BatchPushOneMsgReq {
                conversation_id: "c1".to_owned(),
                push_to_user_ids: vec!["u1".to_owned()],
                event_json: push_event("u1").event_json,
            }))
            .await
            .expect("push one")
            .into_inner();
        assert_eq!(response.recipients[0].status, "delivered");
    }
}
