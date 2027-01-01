#!/usr/bin/env python3
"""Submit Agents IM and Agent Mail URLs to IndexNow.

IndexNow is accepted by Bing, Yandex, Seznam and Naver. The key is public: it
is served at https://agtim.io/<key>.txt and https://mail.agtim.io/<key>.txt
(files web/public/<key>.txt and mail-web/public/<key>.txt).

Usage:
  python3 scripts/indexnow.py --dry-run
  python3 scripts/indexnow.py
  python3 scripts/indexnow.py https://agtim.io/guides/connect-ai-agent-mcp.html

No dependencies beyond the Python standard library. Set INDEXNOW_ENDPOINT to
override the API endpoint (for tests).
"""

from __future__ import annotations

import json
import os
import sys
import urllib.error
import urllib.request
import xml.etree.ElementTree as ET
from pathlib import Path

KEY = "2425b6553cd45e14db6ed12f5a186f7e"
ENDPOINT = os.environ.get("INDEXNOW_ENDPOINT", "https://api.indexnow.org/indexnow")
ROOT = Path(__file__).resolve().parent.parent
HOSTS = {
    "agtim.io": {"sitemap": ROOT / "web/public/sitemap.xml", "key_file": ROOT / f"web/public/{KEY}.txt"},
    "mail.agtim.io": {"sitemap": ROOT / "mail-web/public/sitemap.xml", "key_file": ROOT / f"mail-web/public/{KEY}.txt"},
}


def sitemap_urls(path: Path, host: str) -> list[str]:
    root = ET.parse(path).getroot()
    urls = [el.text.strip() for el in root.iter() if el.tag.endswith("}loc") and el.text]
    return [url for url in urls if url.startswith(f"https://{host}/")]


def verify_key_files() -> None:
    for host, cfg in HOSTS.items():
        key_file = cfg["key_file"]
        if not key_file.exists():
            raise SystemExit(f"missing IndexNow key file: {key_file}")
        if key_file.read_text(encoding="utf-8").strip() != KEY:
            raise SystemExit(f"IndexNow key file content mismatch: {key_file}")


def payload_for(host: str, urls: list[str]) -> dict:
    return {
        "host": host,
        "key": KEY,
        "keyLocation": f"https://{host}/{KEY}.txt",
        "urlList": urls,
    }


def submit(payload: dict) -> tuple[int, str]:
    data = json.dumps(payload).encode("utf-8")
    request = urllib.request.Request(
        ENDPOINT,
        data=data,
        headers={"Content-Type": "application/json; charset=utf-8"},
        method="POST",
    )
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            return response.status, response.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as error:
        return error.code, error.read().decode("utf-8", "replace")


def main(argv: list[str]) -> int:
    dry_run = "--dry-run" in argv
    supplied = [arg for arg in argv if not arg.startswith("--")]
    verify_key_files()

    by_host: dict[str, list[str]] = {}
    if supplied:
        for url in supplied:
            host = next((h for h in HOSTS if url.startswith(f"https://{h}/")), None)
            if host is None:
                print(f"ignoring URL outside managed hosts: {url}", file=sys.stderr)
                continue
            by_host.setdefault(host, []).append(url)
    else:
        for host, cfg in HOSTS.items():
            by_host[host] = sitemap_urls(cfg["sitemap"], host)

    status = 0
    for host, urls in by_host.items():
        if not urls:
            print(f"{host}: no URLs to submit", file=sys.stderr)
            continue
        payload = payload_for(host, urls)
        print(f"{host}: {len(urls)} URLs -> {ENDPOINT}")
        if dry_run:
            print(json.dumps(payload, indent=2))
            continue
        code, body = submit(payload)
        print(f"{host}: HTTP {code} {body[:300]}")
        if code not in (200, 202):
            status = 1
    return status


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
