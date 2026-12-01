//! Rust WebSocket fanout prototype (Phase 1: downlink only).
//!
//! Modules:
//!
//! - [`protocol`] — `ws.v1` binary frames and `gateway.v1` push mapping;
//! - [`auth`] — JWT HS256 + Redis jti session validation;
//! - [`registry`] — local `user_id -> connections` registry and fanout;
//! - [`ws`] — WebSocket upgrade, per-connection writer/coalescing, metrics;
//! - [`push`] — `gateway.v1.GatewayService` gRPC entry;
//! - [`server`] — listener composition and graceful shutdown.

#![forbid(unsafe_code)]

pub mod auth;
pub mod config;
pub mod metrics;
pub mod protocol;
pub mod push;
pub mod registry;
pub mod server;
pub mod ws;
