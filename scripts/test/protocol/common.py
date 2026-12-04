"""Shared helpers for the L3 protocol smoke checks.

Stdlib only: the harness must run on a clean CI image and on a laptop without
extra Python packages. Import from the sibling scripts:

    from common import ConnectionFailure, Reporter, env, header, origin, request
"""

from __future__ import annotations

import json
import os
import ssl
import urllib.error
import urllib.parse
import urllib.request


class ConnectionFailure(RuntimeError):
    """The endpoint could not be reached at all (DNS/refused/TLS/timeout)."""


class Response:
    def __init__(self, status: int, headers: dict[str, str], body: bytes):
        self.status = status
        self.headers = headers
        self.body = body

    def text(self, limit: int = 400) -> str:
        text = self.body.decode("utf-8", errors="replace")
        return text if len(text) <= limit else text[:limit] + "…"

    def json(self):
        try:
            return json.loads(self.body.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            return None


def env(name: str) -> str:
    return os.environ.get(name, "").strip()


def origin(url: str) -> str:
    """Return scheme://host[:port] so logs never include query strings/tokens."""
    parsed = urllib.parse.urlsplit(url)
    return f"{parsed.scheme}://{parsed.netloc}"


def header(response: Response, name: str) -> str:
    for key, value in response.headers.items():
        if key.lower() == name.lower():
            return value
    return ""


def request(
    method: str,
    url: str,
    *,
    token: str = "",
    body=None,
    headers: dict[str, str] | None = None,
    timeout: float = 15.0,
    insecure: bool = False,
) -> Response:
    request_headers = {
        "Accept": "application/json",
        "User-Agent": "agents-im-layered-tests/1.0",
    }
    if headers:
        request_headers.update(headers)
    if token:
        request_headers["Authorization"] = f"Bearer {token}"

    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        request_headers.setdefault("Content-Type", "application/json")

    req = urllib.request.Request(url, data=data, headers=request_headers, method=method)
    context = ssl._create_unverified_context() if insecure else None
    try:
        with urllib.request.urlopen(req, timeout=timeout, context=context) as response:
            return Response(response.status, dict(response.headers), response.read())
    except urllib.error.HTTPError as exc:
        return Response(exc.code, dict(exc.headers), exc.read())
    except urllib.error.URLError as exc:
        raise ConnectionFailure(str(exc.reason)) from exc
    except TimeoutError as exc:
        raise ConnectionFailure("request timed out") from exc


class Reporter:
    """Prints the CHECK grammar understood by scripts/test/run.sh."""

    def __init__(self, name: str):
        self.name = name
        self.passes = 0
        self.fails = 0

    def pass_(self, check: str) -> None:
        self.passes += 1
        print(f"CHECK PASS {self.name}.{check}")

    def fail(self, check: str, detail: str) -> None:
        self.fails += 1
        print(f"CHECK FAIL {self.name}.{check} — {detail}")

    def skip(self, check: str, reason: str) -> None:
        print(f"CHECK SKIP {self.name}.{check}")
        print(f"SKIP: {reason}")

    def finish(self) -> int:
        if self.fails:
            return 1
        if not self.passes:
            return 77
        return 0
