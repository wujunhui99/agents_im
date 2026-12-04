//! `wsfanout` entry point.

use std::env;
use std::path::PathBuf;
use std::process::ExitCode;

use tracing_subscriber::EnvFilter;
use wsfanout::config::Config;
use wsfanout::server::WsFanoutServer;

const USAGE: &str = "\
wsfanout — Rust WebSocket fanout + command proxy (Phase 1 + Phase A)

Usage:
  wsfanout [-f <config.toml>]

Options:
  -f, --config <path>   TOML config file (default: $WSFANOUT_CONFIG or
                        ./etc/wsfanout.toml when it exists)
  -h, --help            print this help
  -V, --version         print the version

Environment:
  WSFANOUT_LISTEN, WSFANOUT_GRPC_LISTEN, WSFANOUT_JWT_SECRET (or
  JWT_ACCESS_SECRET), WSFANOUT_REDIS_ADDR (or REDIS_ADDR),
  WSFANOUT_REDIS_PASSWORD (or REDIS_PASSWORD), WSFANOUT_REDIS_DB (or REDIS_DB),
  WSFANOUT_COALESCE_WINDOW_MS, WSFANOUT_MAX_EVENTS_PER_FRAME,
  WSFANOUT_QUEUE_CAPACITY, WSFANOUT_OVERFLOW_POLICY,
  WSFANOUT_MSG_RPC_ADDR, WSFANOUT_MSG_RPC_TIMEOUT_MS,
  WSFANOUT_COMMAND_RATE_LIMIT_PER_SECOND, WSFANOUT_COMMAND_RATE_LIMIT_BURST,
  WSFANOUT_INSTANCE_ID. See etc/wsfanout.toml.
";

#[tokio::main]
async fn main() -> ExitCode {
    let config_path = match parse_args() {
        Ok(Some(path)) => Some(path),
        Ok(None) => default_config_path(),
        Err(message) => {
            eprintln!("{message}\n\n{USAGE}");
            return ExitCode::from(2);
        }
    };

    init_tracing();

    let config = match Config::load(config_path.as_deref()) {
        Ok(config) => config,
        Err(error) => {
            tracing::error!(error = %error, "invalid configuration");
            eprintln!("invalid configuration: {error}");
            return ExitCode::FAILURE;
        }
    };
    if config.uses_default_jwt_secret() {
        tracing::warn!(
            "auth.jwt_secret is the built-in development default; set WSFANOUT_JWT_SECRET or JWT_ACCESS_SECRET in production"
        );
    }

    let server = match WsFanoutServer::start(config).await {
        Ok(server) => server,
        Err(error) => {
            tracing::error!(error = %error, "failed to start wsfanout");
            eprintln!("failed to start wsfanout: {error}");
            return ExitCode::FAILURE;
        }
    };

    tracing::info!(
        version = env!("CARGO_PKG_VERSION"),
        http_addr = %server.http_addr,
        grpc_addr = %server.grpc_addr,
        "wsfanout started (Phase A: WebSocket fanout + client command proxy)"
    );

    shutdown_signal().await;
    server.shutdown().await;
    ExitCode::SUCCESS
}

fn parse_args() -> Result<Option<PathBuf>, String> {
    let mut args = env::args().skip(1);
    let mut config_path = None;
    while let Some(arg) = args.next() {
        match arg.as_str() {
            "-f" | "--config" => {
                let value = args
                    .next()
                    .ok_or_else(|| format!("{arg} requires a path argument"))?;
                config_path = Some(PathBuf::from(value));
            }
            "-h" | "--help" => {
                print!("{USAGE}");
                std::process::exit(0);
            }
            "-V" | "--version" => {
                println!("wsfanout {}", env!("CARGO_PKG_VERSION"));
                std::process::exit(0);
            }
            other => return Err(format!("unknown argument: {other}")),
        }
    }
    Ok(config_path)
}

fn default_config_path() -> Option<PathBuf> {
    if let Ok(path) = env::var("WSFANOUT_CONFIG") {
        let path = path.trim();
        if !path.is_empty() {
            return Some(PathBuf::from(path));
        }
    }
    let local = PathBuf::from("etc/wsfanout.toml");
    local.exists().then_some(local)
}

fn init_tracing() {
    let filter = EnvFilter::try_from_default_env().unwrap_or_else(|_| EnvFilter::new("info"));
    let json = env::var("WSFANOUT_LOG_FORMAT")
        .map(|value| value.eq_ignore_ascii_case("json"))
        .unwrap_or(false);
    if json {
        tracing_subscriber::fmt()
            .with_env_filter(filter)
            .json()
            .init();
    } else {
        tracing_subscriber::fmt().with_env_filter(filter).init();
    }
}

async fn shutdown_signal() {
    #[cfg(unix)]
    {
        use tokio::signal::unix::{signal, SignalKind};

        let mut terminate = match signal(SignalKind::terminate()) {
            Ok(signal) => signal,
            Err(error) => {
                tracing::warn!(error = %error, "failed to install SIGTERM handler; using Ctrl-C only");
                let _ = tokio::signal::ctrl_c().await;
                return;
            }
        };
        tokio::select! {
            _ = terminate.recv() => tracing::info!("received SIGTERM"),
            result = tokio::signal::ctrl_c() => {
                match result {
                    Ok(()) => tracing::info!("received SIGINT"),
                    Err(error) => tracing::warn!(error = %error, "ctrl-c handler failed"),
                }
            }
        }
    }

    #[cfg(not(unix))]
    {
        let _ = tokio::signal::ctrl_c().await;
        tracing::info!("received interrupt");
    }
}
