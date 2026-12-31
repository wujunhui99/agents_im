//! Generates Rust bindings for the proto contracts this prototype speaks.
//!
//! Provenance: `proto/ws/v1/ws.proto`, `proto/gateway/v1/gateway.proto` and
//! `proto/msg/v1/msg.proto` are copied verbatim from
//! `github.com/wujunhui99/agents_im_protocol` tag `v0.5.0` (commit `bafbeb9`).
//! They are vendored instead of taken from the repository's `rust/` crate
//! because that crate's `lib.rs` does not expose a `ws` module, even though its
//! `build.rs` compiles `ws.proto`. Keeping the proto files here also lets the
//! Docker build run without a git dependency.
//!
//! Phase A adds `msg.v1` so the WebSocket command proxy can call messages without
//! a JSON/HTTP hop. The vendored copy is byte-for-byte the upstream contract;
//! no field or RPC is added.
fn main() -> Result<(), Box<dyn std::error::Error>> {
    tonic_build::configure()
        .build_client(true)
        .build_server(true)
        .compile_protos(
            &[
                "proto/ws/v1/ws.proto",
                "proto/gateway/v1/gateway.proto",
                "proto/msg/v1/msg.proto",
            ],
            &["proto"],
        )?;

    println!("cargo:rerun-if-changed=proto/ws/v1/ws.proto");
    println!("cargo:rerun-if-changed=proto/gateway/v1/gateway.proto");
    println!("cargo:rerun-if-changed=proto/msg/v1/msg.proto");
    Ok(())
}
