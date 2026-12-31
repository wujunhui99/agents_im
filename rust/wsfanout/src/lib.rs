//! Rust WebSocket fanout service (Phase 1 downlink + Phase A command proxy).
//!
//! Modules:
//!
//! - [`protocol`] — `ws.v1` binary frames, `gateway.v1` push mapping, `msg.v1`;
//! - [`auth`] — JWT HS256 + Redis jti session validation;
//! - [`commands`] — `ws.v1.ClientFrame` → `msg.v1` mapping, error codes, limiter;
//! - [`msg_rpc`] — messages gRPC client (one shared lazy channel);
//! - [`registry`] — local `user_id -> connections` registry, fanout, priority lane;
//! - [`ws`] — WebSocket upgrade, per-connection writer/coalescing, commands;
//! - [`push`] — `gateway.v1.GatewayService` gRPC entry;
//! - [`server`] — listener composition and graceful shutdown.

#![forbid(unsafe_code)]

pub mod auth;
pub mod commands;
pub mod config;
pub mod metrics;
pub mod msg_rpc;
pub mod protocol;
pub mod push;
pub mod registry;
pub mod server;
pub mod ws;
