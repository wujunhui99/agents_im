//! Generates Rust bindings for the two proto contracts this prototype speaks.
//!
//! Provenance: `proto/ws/v1/ws.proto` and `proto/gateway/v1/gateway.proto` are
//! copied verbatim from `github.com/wujunhui99/agents_im_protocol` tag `v0.5.0`
//! (commit `bafbeb9`). They are vendored instead of taken from the repository's
//! `rust/` crate because that crate's `lib.rs` does not expose a `ws` module,
//! even though its `build.rs` compiles `ws.proto`. Keeping the two proto files
//! here also lets the Docker build run without a git dependency.
fn main() -> Result<(), Box<dyn std::error::Error>> {
    tonic_build::configure()
        .build_client(true)
        .build_server(true)
        .compile_protos(
            &["proto/ws/v1/ws.proto", "proto/gateway/v1/gateway.proto"],
            &["proto"],
        )?;

    println!("cargo:rerun-if-changed=proto/ws/v1/ws.proto");
    println!("cargo:rerun-if-changed=proto/gateway/v1/gateway.proto");
    Ok(())
}
