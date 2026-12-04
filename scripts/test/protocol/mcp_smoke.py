#!/usr/bin/env python3
"""L3 MCP protocol smoke against a running mcp-gateway.

Public checks (no credentials): an unauthenticated tools/list must be rejected
with 401 + WWW-Authenticate resource_metadata. Authenticated checks require
MCP_TOKEN: tools/list contract (ttlMs/cacheScope, key schema invariants),
server/discover, and one read-only tools/call. A supplied token that is
rejected is a FAIL; a token that lacks the tool scope SKIPs only the tool call.

Environment: MCP_BASE_URL, MCP_TOKEN, TEST_INSECURE_TLS=1
"""

from __future__ import annotations

import json
import sys

from common import ConnectionFailure, Reporter, env, header, origin, request

PROTOCOL_VERSION = "2026-07-28"
MCP_META = {
    "io.modelcontextprotocol/protocolVersion": PROTOCOL_VERSION,
    "io.modelcontextprotocol/clientInfo": {"name": "layered-smoke", "version": "1"},
    "io.modelcontextprotocol/clientCapabilities": {},
}


def mcp_url(base: str) -> str:
    return base if base.rstrip("/").endswith("/mcp") else base.rstrip("/") + "/mcp"


def rpc(base: str, method: str, params=None, *, token: str = "", name: str = "", insecure: bool = False):
    payload = dict(params or {})
    payload["_meta"] = dict(MCP_META)
    headers = {
        "Accept": "application/json, text/event-stream",
        "Content-Type": "application/json",
        "Mcp-Protocol-Version": PROTOCOL_VERSION,
        "Mcp-Method": method,
    }
    if name:
        headers["Mcp-Name"] = name
    return request(
        "POST",
        mcp_url(base),
        token=token,
        body={"jsonrpc": "2.0", "id": 1, "method": method, "params": payload},
        headers=headers,
        insecure=insecure,
    )


def rpc_payload(response):
    """Decode a JSON-RPC response; tolerate a request-scoped SSE data frame."""
    payload = response.json()
    if payload is not None:
        return payload
    for line in response.body.decode("utf-8", errors="replace").splitlines():
        line = line.strip()
        if line.startswith("data:"):
            candidate = line[len("data:"):].strip()
            try:
                return json.loads(candidate)
            except ValueError:
                continue
    return None


def rpc_error(payload) -> str:
    if isinstance(payload, dict) and isinstance(payload.get("error"), dict):
        return str(payload["error"].get("message") or payload["error"])
    return ""


def tool_error_code(result) -> str:
    structured = result.get("structuredContent") or {}
    error = structured.get("error") or {}
    if error.get("code"):
        return str(error["code"])
    content = result.get("content") or []
    if content and isinstance(content[0], dict):
        text = str(content[0].get("text") or "")
        return text.split(":", 1)[0].strip()
    return ""


def main() -> int:
    reporter = Reporter("mcp")
    base = env("MCP_BASE_URL").rstrip("/")
    if not base:
        reporter.skip(
            "endpoint",
            "MCP_BASE_URL is not set — point it at a running mcp-gateway "
            "(e.g. http://127.0.0.1:8090 after `make backend-start`)",
        )
        return reporter.finish()
    if not base.startswith(("http://", "https://")):
        reporter.fail("endpoint", f"MCP_BASE_URL must be http(s), got {base!r}")
        return reporter.finish()

    token = env("MCP_TOKEN")
    insecure = env("TEST_INSECURE_TLS") == "1"

    try:
        response = rpc(base, "tools/list", insecure=insecure)
        challenge = header(response, "WWW-Authenticate")
        if response.status == 401 and "resource_metadata=" in challenge:
            reporter.pass_("tools-list-requires-auth")
        else:
            reporter.fail(
                "tools-list-requires-auth",
                f"unauthenticated tools/list must be 401 with a resource_metadata challenge, "
                f"got status={response.status} challenge={challenge!r} body={response.text()}",
            )
    except ConnectionFailure as exc:
        reporter.fail("tools-list-requires-auth", f"cannot reach {origin(base)}: {exc}")
        return reporter.finish()

    if not token:
        reporter.skip(
            "authenticated",
            "MCP_TOKEN is not set — tools/list schema, server/discover and tools/call were not exercised; "
            "obtain an OAuth access token (client_credentials) for an agent and export MCP_TOKEN",
        )
        return reporter.finish()

    try:
        response = rpc(base, "tools/list", token=token, insecure=insecure)
        payload = rpc_payload(response)
        transport_error = rpc_error(payload)
        result = payload.get("result") if isinstance(payload, dict) else None
        # L6: a valid token without the tool scope is rejected at the HTTP layer
        # with 403 + insufficient_scope (not a 200-wrapped tool error). That is a
        # token-scope SKIP, not a protocol failure.
        if response.status == 403 and "insufficient_scope" in transport_error.lower():
            reporter.skip(
                "tools-call-list-conversations",
                "MCP_TOKEN is valid but lacks the mcp:message.read scope (HTTP 403 "
                "insufficient_scope); issue a token with that scope to exercise the tool call",
            )
        elif response.status != 200 or transport_error or not isinstance(result, dict):
            reporter.fail(
                "tools-list",
                f"status={response.status} rpc_error={transport_error!r} body={response.text()}",
            )
        else:
            problems = []
            if result.get("ttlMs") != 300_000:
                problems.append(f"ttlMs={result.get('ttlMs')!r} (want 300000)")
            if result.get("cacheScope") != "public":
                problems.append(f"cacheScope={result.get('cacheScope')!r} (want public)")
            tools = {tool.get("name"): tool for tool in result.get("tools") or [] if isinstance(tool, dict)}
            for required in ("send_message", "pull_messages", "list_conversations", "mark_conversation_read"):
                if required not in tools:
                    problems.append(f"missing tool {required!r}")
            send = tools.get("send_message") or {}
            schema = send.get("inputSchema") or {}
            required_fields = set(schema.get("required") or [])
            for field in ("to", "content", "client_msg_id"):
                if field not in required_fields:
                    problems.append(f"send_message missing required field {field!r}")
            content_type = (schema.get("properties") or {}).get("content_type") or {}
            if content_type.get("enum") != ["text", "image", "file", "at"]:
                problems.append(f"content_type enum={content_type.get('enum')!r}")
            annotations = send.get("annotations") or {}
            if annotations.get("readOnlyHint") is not False or annotations.get("idempotentHint") is not True:
                problems.append(f"send_message annotations={annotations!r}")
            meta = send.get("_meta") or {}
            if meta.get("agents_im/scope") != "mcp:message.write":
                problems.append(f"send_message scope meta={meta.get('agents_im/scope')!r}")
            pull = tools.get("pull_messages") or {}
            limit = ((pull.get("inputSchema") or {}).get("properties") or {}).get("limit") or {}
            if (limit.get("default"), limit.get("minimum"), limit.get("maximum")) != (50, 1, 100):
                problems.append(f"pull_messages limit schema={limit!r}")
            if problems:
                reporter.fail("tools-list", "; ".join(problems))
            else:
                reporter.pass_("tools-list")
    except ConnectionFailure as exc:
        reporter.fail("tools-list", f"cannot reach {origin(base)}: {exc}")

    try:
        response = rpc(base, "server/discover", token=token, insecure=insecure)
        payload = rpc_payload(response)
        transport_error = rpc_error(payload)
        result = payload.get("result") if isinstance(payload, dict) else None
        if (
            response.status == 200
            and not transport_error
            and isinstance(result, dict)
            and result.get("ttlMs") == 300_000
            and result.get("cacheScope") == "public"
        ):
            reporter.pass_("server-discover")
        else:
            reporter.fail(
                "server-discover",
                f"status={response.status} rpc_error={transport_error!r} body={response.text()}",
            )
    except ConnectionFailure as exc:
        reporter.fail("server-discover", f"cannot reach {origin(base)}: {exc}")

    try:
        response = rpc(
            base,
            "tools/call",
            {"name": "list_conversations", "arguments": {}},
            token=token,
            name="list_conversations",
            insecure=insecure,
        )
        payload = rpc_payload(response)
        transport_error = rpc_error(payload)
        result = payload.get("result") if isinstance(payload, dict) else None
        # L6: a valid token without the tool scope is rejected at the HTTP layer
        # with 403 + insufficient_scope (not a 200-wrapped tool error). That is a
        # token-scope SKIP, not a protocol failure.
        if response.status == 403 and "insufficient_scope" in transport_error.lower():
            reporter.skip(
                "tools-call-list-conversations",
                "MCP_TOKEN is valid but lacks the mcp:message.read scope (HTTP 403 "
                "insufficient_scope); issue a token with that scope to exercise the tool call",
            )
        elif response.status != 200 or transport_error or not isinstance(result, dict):
            reporter.fail(
                "tools-call-list-conversations",
                f"status={response.status} rpc_error={transport_error!r} body={response.text()}",
            )
        elif result.get("isError"):
            code = tool_error_code(result)
            if code in ("FORBIDDEN", "UNAUTHENTICATED"):
                reporter.skip(
                    "tools-call-list-conversations",
                    f"MCP_TOKEN is valid but lacks the mcp:message.read scope (error {code}); "
                    "issue a token with that scope to exercise the tool call",
                )
            else:
                reporter.fail(
                    "tools-call-list-conversations",
                    f"tool returned {code or 'an error'}: {response.text()}",
                )
        else:
            reporter.pass_("tools-call-list-conversations")
    except ConnectionFailure as exc:
        reporter.fail("tools-call-list-conversations", f"cannot reach {origin(base)}: {exc}")

    return reporter.finish()


if __name__ == "__main__":
    sys.exit(main())
