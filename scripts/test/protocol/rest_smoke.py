#!/usr/bin/env python3
"""L3 REST protocol smoke against a running api-gateway.

Checks the public probe surface and the authenticated {code,message,data}
envelope. Unauthenticated behaviour is verified without credentials; the
authenticated calls SKIP (with a reason) when WEB_TOKEN is not set. A supplied
token that is rejected is a FAIL.

Environment: BASE_URL, WEB_TOKEN, TEST_INSECURE_TLS=1
"""

from __future__ import annotations

import sys

from common import ConnectionFailure, Reporter, env, origin, request


def envelope_code(response) -> str:
    payload = response.json()
    if isinstance(payload, dict):
        return str(payload.get("code") or "")
    return ""


def main() -> int:
    reporter = Reporter("rest")
    base = env("BASE_URL").rstrip("/")
    if not base:
        reporter.skip(
            "endpoint",
            "BASE_URL is not set — point it at a running api-gateway "
            "(e.g. http://127.0.0.1:8080 after `make backend-start`)",
        )
        return reporter.finish()
    if not base.startswith(("http://", "https://")):
        reporter.fail("endpoint", f"BASE_URL must be http(s), got {base!r}")
        return reporter.finish()

    token = env("WEB_TOKEN")
    insecure = env("TEST_INSECURE_TLS") == "1"

    try:
        response = request("GET", f"{base}/healthz", insecure=insecure)
    except ConnectionFailure as exc:
        reporter.fail("healthz", f"cannot reach {origin(base)}: {exc}")
        return reporter.finish()

    payload = response.json()
    health_status = payload.get("status") if isinstance(payload, dict) else None
    if isinstance(payload, dict) and isinstance(payload.get("data"), dict):
        health_status = payload["data"].get("status", health_status)
    if response.status == 200 and health_status == "ok":
        reporter.pass_("healthz")
    else:
        reporter.fail("healthz", f"status={response.status} body={response.text()}")

    try:
        response = request("GET", f"{base}/readyz", insecure=insecure)
        payload = response.json()
        if response.status == 200 and isinstance(payload, dict) and payload.get("status") == "ready":
            reporter.pass_("readyz")
        else:
            reporter.fail("readyz", f"status={response.status} body={response.text()}")
    except ConnectionFailure as exc:
        reporter.fail("readyz", f"cannot reach {origin(base)}: {exc}")

    try:
        response = request("GET", f"{base}/me", insecure=insecure)
        if response.status == 401 and envelope_code(response) == "UNAUTHENTICATED":
            reporter.pass_("me-requires-auth")
        else:
            reporter.fail(
                "me-requires-auth",
                f"GET /me without a token must be 401 UNAUTHENTICATED, got status={response.status} body={response.text()}",
            )
    except ConnectionFailure as exc:
        reporter.fail("me-requires-auth", f"cannot reach {origin(base)}: {exc}")

    try:
        response = request("GET", f"{base}/me", token="invalid.smoke.token", insecure=insecure)
        if response.status == 401:
            reporter.pass_("me-rejects-invalid-token")
        else:
            reporter.fail(
                "me-rejects-invalid-token",
                f"invalid bearer token must be 401, got status={response.status} body={response.text()}",
            )
    except ConnectionFailure as exc:
        reporter.fail("me-rejects-invalid-token", f"cannot reach {origin(base)}: {exc}")

    if not token:
        reporter.skip(
            "authenticated",
            "WEB_TOKEN is not set — authenticated REST calls (/me, /friends, /groups) were not exercised; "
            "obtain a QA user JWT from POST /auth/login/email-code + /auth/login/with-email-code and export WEB_TOKEN",
        )
        return reporter.finish()

    try:
        response = request("GET", f"{base}/me", token=token, insecure=insecure)
        payload = response.json() if response.status == 200 else None
        user_id = ""
        if isinstance(payload, dict) and isinstance(payload.get("data"), dict):
            user_id = str(payload["data"].get("user_id") or "")
        if response.status == 200 and envelope_code(response) == "OK" and user_id:
            reporter.pass_("me")
        else:
            reporter.fail("me", f"status={response.status} body={response.text()}")
    except ConnectionFailure as exc:
        reporter.fail("me", f"cannot reach {origin(base)}: {exc}")

    for path in ("/friends", "/groups"):
        try:
            response = request("GET", f"{base}{path}", token=token, insecure=insecure)
            if response.status == 200 and envelope_code(response) == "OK":
                reporter.pass_(path.lstrip("/"))
            else:
                reporter.fail(path.lstrip("/"), f"status={response.status} body={response.text()}")
        except ConnectionFailure as exc:
            reporter.fail(path.lstrip("/"), f"cannot reach {origin(base)}: {exc}")

    return reporter.finish()


if __name__ == "__main__":
    sys.exit(main())
