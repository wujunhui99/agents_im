#!/usr/bin/env python3
"""L3 OAuth discovery smoke (public endpoints, no credentials needed).

RFC 9728 protected-resource metadata is served by the MCP gateway;
RFC 8414 authorization-server metadata is served by the OAuth issuer. Both are
public, so this check runs whenever the corresponding URL is configured.

Environment: MCP_BASE_URL, ISSUER_URL, TEST_INSECURE_TLS=1
"""

from __future__ import annotations

import sys

from common import ConnectionFailure, Reporter, env, origin, request


def string_list(value) -> list[str]:
    return [item for item in value if isinstance(item, str)] if isinstance(value, list) else []


def main() -> int:
    reporter = Reporter("oauth")
    mcp_base = env("MCP_BASE_URL").rstrip("/")
    if mcp_base.endswith("/mcp"):
        mcp_base = mcp_base[: -len("/mcp")]
    issuer = env("ISSUER_URL").rstrip("/")
    insecure = env("TEST_INSECURE_TLS") == "1"

    if not mcp_base and not issuer:
        reporter.skip(
            "discovery",
            "MCP_BASE_URL / ISSUER_URL are not set — OAuth discovery endpoints were not exercised",
        )
        return reporter.finish()

    if mcp_base:
        try:
            response = request(
                "GET",
                f"{mcp_base}/.well-known/oauth-protected-resource",
                insecure=insecure,
            )
            payload = response.json() if response.status == 200 else None
            problems = []
            if not isinstance(payload, dict):
                problems.append(f"status={response.status} body={response.text()}")
            else:
                if not str(payload.get("resource") or ""):
                    problems.append("resource is empty")
                if not string_list(payload.get("authorization_servers")):
                    problems.append("authorization_servers is empty")
                if not string_list(payload.get("scopes_supported")):
                    problems.append("scopes_supported is empty")
                if "header" not in string_list(payload.get("bearer_methods_supported")):
                    problems.append("bearer_methods_supported must include 'header'")
            if problems:
                reporter.fail("protected-resource-metadata", "; ".join(problems))
            else:
                reporter.pass_("protected-resource-metadata")
        except ConnectionFailure as exc:
            reporter.fail("protected-resource-metadata", f"cannot reach {origin(mcp_base)}: {exc}")

    if issuer:
        try:
            response = request(
                "GET",
                f"{issuer}/.well-known/oauth-authorization-server",
                insecure=insecure,
            )
            payload = response.json() if response.status == 200 else None
            problems = []
            if not isinstance(payload, dict):
                problems.append(f"status={response.status} body={response.text()}")
            else:
                if str(payload.get("issuer") or "").rstrip("/") != issuer:
                    problems.append(f"issuer={payload.get('issuer')!r} want {issuer!r}")
                token_endpoint = str(payload.get("token_endpoint") or "")
                if not token_endpoint.endswith("/oauth/token"):
                    problems.append(f"token_endpoint={token_endpoint!r}")
                if "client_credentials" not in string_list(payload.get("grant_types_supported")):
                    problems.append("grant_types_supported must include client_credentials")
                if "S256" not in string_list(payload.get("code_challenge_methods_supported")):
                    problems.append("code_challenge_methods_supported must include S256")
                if not string_list(payload.get("scopes_supported")):
                    problems.append("scopes_supported is empty")
            if problems:
                reporter.fail("authorization-server-metadata", "; ".join(problems))
            else:
                reporter.pass_("authorization-server-metadata")
        except ConnectionFailure as exc:
            reporter.fail("authorization-server-metadata", f"cannot reach {origin(issuer)}: {exc}")

    return reporter.finish()


if __name__ == "__main__":
    sys.exit(main())
