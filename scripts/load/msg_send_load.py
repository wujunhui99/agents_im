#!/usr/bin/env python3
"""SendMessage 写链路压测（issue #704 P1 批量推送 + SQL batch 的验收脚本）。

只依赖 Python 标准库：在运维机/CI 上直接跑，不需要 pip 安装。脚本走**对外
HTTP 接口**（POST /messages）发消息，因此对被测服务没有任何侵入，也不依赖
ws/kafka 之外的内部端口。

度量口径（与 docs/qa/msg-write-optimization.md 的表一致）：
  * msg/s：成功（HTTP 200 且 body.code == OK）的发送数 / 实际耗时；
  * P50/P95/P99：端到端 HTTP 延迟（含网关鉴权、RPC、落库与 ACK）；
  * 错误分布：HTTP 状态码 + body.code（429 限流、503 shedding 等分开统计）；
  * seq 连续性：压测前后各查一次 /conversations/seqs，要求
    `maxSeq 增量 == 成功条数`（同会话无空洞、无丢行）。同一次运行里所有发送都
    由同一账号发往同一会话，如果期间有别的写入者，这个校验会偏大，脚本会标注。

用法：
  # 群聊·单群 10 并发 10s
  MSGLOAD_BASE_URL=http://127.0.0.1:8080 \
  MSGLOAD_TOKEN=<sender A 的 Bearer token> \
  MSGLOAD_GROUP_ID=<group id> \
  MSGLOAD_CONCURRENCY=10 MSGLOAD_DURATION=10 \
  python3 scripts/load/msg_send_load.py

  # 单聊·同会话（需要 A、B 是好友）；会话 id 用于 seq 校验
  MSGLOAD_TOKEN=<A 的 token> MSGLOAD_RECEIVER_ID=<B 的 user id> \
  MSGLOAD_CONVERSATION_ID=single:<min_id>:<max_id> \
  MSGLOAD_CONCURRENCY=10 MSGLOAD_DURATION=10 \
  python3 scripts/load/msg_send_load.py

  # 多群：MSGLOAD_GROUP_IDS=g1,g2,...（每个 worker 按轮询挑一个群）
  MSGLOAD_GROUP_IDS=g1,g2,g3 MSGLOAD_CONCURRENCY=30 ...

token 获取（二选一）：
  curl -s -X POST $BASE/auth/login -H 'Content-Type: application/json' \
    -d '{"identifier":"<email 或账号>","password":"<密码>"}'
  或复用现成环境变量里的 TOKEN_A / TOKEN_B。

退出码：0 = 无失败；1 = 有失败（便于 CI 断言）；2 = 参数/环境错误。
"""

from __future__ import annotations

import argparse
import json
import os
import ssl
import statistics
import sys
import threading
import time
import urllib.parse
from collections import Counter
from dataclasses import dataclass, field
from http.client import HTTPConnection, HTTPSConnection
from typing import Optional


# ---------------------------------------------------------------- configuration


def env(name: str, default: str = "") -> str:
    return os.environ.get(name, default).strip()


@dataclass
class Config:
    base_url: str
    token: str
    chat_type: str
    group_ids: list[str]
    receiver_id: str
    conversation_id: str
    concurrency: int
    duration: float
    timeout: float
    content_size: int

    @property
    def send_path(self) -> str:
        parsed = urllib.parse.urlparse(self.base_url)
        path = parsed.path.rstrip("/")
        return f"{path}/messages" if path else "/messages"

    @property
    def seqs_path(self) -> str:
        parsed = urllib.parse.urlparse(self.base_url)
        path = parsed.path.rstrip("/")
        return f"{path}/conversations/seqs" if path else "/conversations/seqs"

    @property
    def scheme(self) -> str:
        return urllib.parse.urlparse(self.base_url).scheme or "http"

    @property
    def netloc(self) -> str:
        return urllib.parse.urlparse(self.base_url).netloc


def parse_config(argv: list[str]) -> Config:
    parser = argparse.ArgumentParser(description="messages SendMessage 写链路压测")
    parser.add_argument("--base-url", default=env("MSGLOAD_BASE_URL", "http://127.0.0.1:8080"))
    parser.add_argument("--token", default=env("MSGLOAD_TOKEN"))
    parser.add_argument("--chat-type", default=env("MSGLOAD_CHAT_TYPE", ""), choices=["", "single", "group"])
    parser.add_argument("--group-id", default=env("MSGLOAD_GROUP_ID"))
    parser.add_argument("--group-ids", default=env("MSGLOAD_GROUP_IDS"))
    parser.add_argument("--receiver-id", default=env("MSGLOAD_RECEIVER_ID"))
    parser.add_argument("--conversation-id", default=env("MSGLOAD_CONVERSATION_ID"))
    parser.add_argument("--concurrency", type=int, default=int(env("MSGLOAD_CONCURRENCY", "10")))
    parser.add_argument("--duration", type=float, default=float(env("MSGLOAD_DURATION", "10")))
    parser.add_argument("--timeout", type=float, default=float(env("MSGLOAD_TIMEOUT", "10")))
    parser.add_argument("--content-size", type=int, default=int(env("MSGLOAD_CONTENT_SIZE", "16")))
    args = parser.parse_args(argv)

    chat_type = args.chat_type
    group_ids = [item for item in (args.group_ids or args.group_id).split(",") if item.strip()]
    if chat_type == "":
        chat_type = "group" if group_ids else "single"

    if not args.token:
        print("error: MSGLOAD_TOKEN (or --token) is required", file=sys.stderr)
        raise SystemExit(2)
    if chat_type == "group" and not group_ids:
        print("error: group chat requires MSGLOAD_GROUP_ID or MSGLOAD_GROUP_IDS", file=sys.stderr)
        raise SystemExit(2)
    if chat_type == "single" and not args.receiver_id:
        print("error: single chat requires MSGLOAD_RECEIVER_ID", file=sys.stderr)
        raise SystemExit(2)
    if args.concurrency <= 0 or args.duration <= 0:
        print("error: concurrency and duration must be positive", file=sys.stderr)
        raise SystemExit(2)

    conversation_id = args.conversation_id
    if not conversation_id and chat_type == "group" and len(group_ids) == 1:
        conversation_id = f"group:{group_ids[0]}"

    return Config(
        base_url=args.base_url,
        token=args.token,
        chat_type=chat_type,
        group_ids=group_ids,
        receiver_id=args.receiver_id,
        conversation_id=conversation_id,
        concurrency=args.concurrency,
        duration=args.duration,
        timeout=args.timeout,
        content_size=max(1, args.content_size),
    )


# ---------------------------------------------------------------- http plumbing


def new_connection(cfg: Config, timeout: float):
    if cfg.scheme == "https":
        return HTTPSConnection(cfg.netloc, timeout=timeout, context=ssl.create_default_context())
    return HTTPConnection(cfg.netloc, timeout=timeout)


def http_json(cfg: Config, method: str, path: str, payload: Optional[dict], timeout: float) -> tuple[int, dict]:
    body = None
    headers = {"Authorization": f"Bearer {cfg.token}", "Accept": "application/json"}
    if payload is not None:
        body = json.dumps(payload).encode("utf-8")
        headers["Content-Type"] = "application/json"

    connection = new_connection(cfg, timeout)
    try:
        connection.request(method, path, body=body, headers=headers)
        response = connection.getresponse()
        raw = response.read()
        try:
            decoded = json.loads(raw) if raw else {}
        except json.JSONDecodeError:
            decoded = {"raw": raw[:200].decode("utf-8", "replace")}
        return response.status, decoded
    finally:
        connection.close()


# ---------------------------------------------------------------- load loop


@dataclass
class Stats:
    started_at: float = 0.0
    ended_at: float = 0.0
    successes: int = 0
    failures: int = 0
    latencies_ms: list[float] = field(default_factory=list)
    errors: Counter = field(default_factory=Counter)
    lock: threading.Lock = field(default_factory=threading.Lock)

    def record_success(self, latency_ms: float) -> None:
        with self.lock:
            self.successes += 1
            self.latencies_ms.append(latency_ms)

    def record_failure(self, label: str) -> None:
        with self.lock:
            self.failures += 1
            self.errors[label] += 1


def percentile(sorted_values: list[float], fraction: float) -> float:
    if not sorted_values:
        return 0.0
    if len(sorted_values) == 1:
        return sorted_values[0]
    position = (len(sorted_values) - 1) * fraction
    lower = int(position)
    upper = min(lower + 1, len(sorted_values) - 1)
    weight = position - lower
    return sorted_values[lower] * (1 - weight) + sorted_values[upper] * weight


def worker(cfg: Config, index: int, run_id: str, deadline: float, start: threading.Event, stats: Stats) -> None:
    sequence = 0
    content = "x" * cfg.content_size
    start.wait()
    while time.monotonic() < deadline:
        group_id = cfg.group_ids[(index + sequence) % len(cfg.group_ids)] if cfg.group_ids else ""
        payload = {
            "chatType": cfg.chat_type,
            "clientMsgId": f"load-{run_id}-{index}-{sequence}",
            "contentType": "text",
            "content": content,
        }
        if cfg.chat_type == "group":
            payload["groupId"] = group_id
        else:
            payload["receiverId"] = cfg.receiver_id

        sent_at = time.perf_counter()
        try:
            status, body = http_json(cfg, "POST", cfg.send_path, payload, cfg.timeout)
            latency_ms = (time.perf_counter() - sent_at) * 1000
            code = str(body.get("code", "unknown")) if isinstance(body, dict) else "unknown"
            if status == 200 and code in ("OK", ""):
                stats.record_success(latency_ms)
            else:
                stats.record_failure(f"http_{status}/{code}")
        except Exception as exc:  # noqa: BLE001 - the error taxonomy is the output
            stats.record_failure(type(exc).__name__)
        sequence += 1


# ---------------------------------------------------------------- seq check


def conversation_seq(cfg: Config) -> Optional[int]:
    if not cfg.conversation_id:
        return None
    query = urllib.parse.urlencode({"conversationIds": cfg.conversation_id})
    status, body = http_json(cfg, "GET", f"{cfg.seqs_path}?{query}", None, cfg.timeout)
    if status != 200 or not isinstance(body, dict):
        return None
    for state in (body.get("data") or {}).get("states") or []:
        if state.get("conversationId") == cfg.conversation_id:
            return int(state.get("maxSeq") or 0)
    return 0


# ---------------------------------------------------------------- main


def main(argv: list[str]) -> int:
    cfg = parse_config(argv)
    run_id = str(int(time.time() * 1000))
    print(
        f"target={cfg.base_url} chat={cfg.chat_type} concurrency={cfg.concurrency} "
        f"duration={cfg.duration}s groups={cfg.group_ids or '-'} conversation={cfg.conversation_id or '-'}"
    )

    baseline_seq = None
    try:
        baseline_seq = conversation_seq(cfg)
    except Exception as exc:  # noqa: BLE001
        print(f"warning: cannot read baseline maxSeq: {exc}", file=sys.stderr)

    stats = Stats()
    start = threading.Event()
    deadline = time.monotonic() + cfg.duration
    threads = [
        threading.Thread(target=worker, args=(cfg, i, run_id, deadline, start, stats), daemon=True)
        for i in range(cfg.concurrency)
    ]
    stats.started_at = time.monotonic()
    for thread in threads:
        thread.start()
    start.set()
    for thread in threads:
        thread.join()
    stats.ended_at = time.monotonic()
    elapsed = max(stats.ended_at - stats.started_at, 1e-9)

    latencies = sorted(stats.latencies_ms)
    total = stats.successes + stats.failures
    print("")
    print(f"requests={total} success={stats.successes} failed={stats.failures} elapsed={elapsed:.2f}s")
    print(f"msg/s={stats.successes / elapsed:.1f}")
    if latencies:
        print(
            "latency_ms: "
            f"P50={percentile(latencies, 0.50):.1f} P95={percentile(latencies, 0.95):.1f} "
            f"P99={percentile(latencies, 0.99):.1f} mean={statistics.fmean(latencies):.1f}"
        )
    else:
        print("latency_ms: n/a (no successful sends)")
    if stats.errors:
        print("errors: " + ", ".join(f"{label}={count}" for label, count in sorted(stats.errors.items())))

    exit_code = 0 if stats.failures == 0 else 1
    if cfg.conversation_id:
        try:
            final_seq = conversation_seq(cfg)
            if final_seq is None:
                print(f"seq check: conversation {cfg.conversation_id} not visible (skipped)")
            elif baseline_seq is not None:
                delta = final_seq - baseline_seq
                verdict = "OK" if delta == stats.successes else "MISMATCH"
                print(f"seq check: maxSeq {baseline_seq} -> {final_seq} (delta={delta}, successes={stats.successes}) {verdict}")
                if delta != stats.successes:
                    print(
                        "note: delta != successes when another writer shares this conversation, "
                        "or when sends were shed after commit",
                        file=sys.stderr,
                    )
                    exit_code = 1
            else:
                print(f"seq check: conversation {cfg.conversation_id} maxSeq={final_seq}")
        except Exception as exc:  # noqa: BLE001
            print(f"warning: seq check failed: {exc}", file=sys.stderr)

    print("")
    print(
        "| 场景 | 并发 | msg/s | P50 | P95 | P99 | 成功 | 失败 |\n"
        f"| --- | --- | --- | --- | --- | --- | --- | --- |\n"
        f"| {cfg.chat_type}·{len(cfg.group_ids) or 1} 会话 | {cfg.concurrency} | "
        f"{stats.successes / elapsed:.1f} | {percentile(latencies, 0.50):.0f}ms | "
        f"{percentile(latencies, 0.95):.0f}ms | {percentile(latencies, 0.99):.0f}ms | "
        f"{stats.successes} | {stats.failures} |"
    )
    return exit_code


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
