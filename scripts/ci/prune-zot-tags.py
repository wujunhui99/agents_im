#!/usr/bin/env python3
"""Prune old image tags from the CI Zot registry.

Retention policy:
* keep every tag referenced by a current Deployment in the target namespace;
* keep the most recently built N tags of every repository (default 5);
* delete all other tags through the OCI distribution API.

Zot is configured with storage.gc=true and reclaims blobs of deleted manifests
on its own GC schedule. Credentials are read from the existing Woodpecker
SQLite database at runtime and are never printed.
"""
from __future__ import annotations

import argparse
import base64
import json
import sqlite3
import subprocess
import sys
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Any, Iterable

DEFAULT_REGISTRY = "http://127.0.0.1:30500"
DEFAULT_REPO_PREFIX = "agents-im/"
DEFAULT_NAMESPACE = "agents-im"
DEFAULT_KEEP_RECENT = 5
DEFAULT_WOODPECKER_DB = "/opt/ci/woodpecker/woodpecker.sqlite"
DEFAULT_WOODPECKER_REPO_ID = 1
DEFAULT_KUBECONFIG = "/opt/ci/secrets/deployer-kubeconfig"
DEFAULT_KUBECTL_IMAGE = "docker.m.daocloud.io/alpine/k8s:1.31.4"
MANIFEST_ACCEPT = ", ".join(
    [
        "application/vnd.oci.image.manifest.v1+json",
        "application/vnd.docker.distribution.manifest.v2+json",
        "application/vnd.oci.image.index.v1+json",
        "application/vnd.docker.distribution.manifest.list.v2+json",
    ]
)
MIN_CREATED = datetime.min.replace(tzinfo=timezone.utc)


@dataclass(frozen=True)
class TagInfo:
    name: str
    created: str


class RegistryError(RuntimeError):
    pass


def parse_created(value: str) -> datetime:
    if not value:
        return MIN_CREATED
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError:
        return MIN_CREATED
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    return parsed


def _image_repo_and_tag(image: str) -> tuple[str, str] | None:
    reference = image.split("@", 1)[0]
    slash = reference.rfind("/")
    colon = reference.rfind(":")
    if colon <= slash:
        return None
    repo, tag = reference[:colon], reference[colon + 1 :]
    marker = repo.find("agents-im/")
    if marker == -1 or not tag:
        return None
    return repo[marker:], tag


def parse_deployment_tags(deployments: dict[str, Any]) -> dict[str, set[str]]:
    """Return {repository: {tag}} for agents-im images used by Deployments."""
    result: dict[str, set[str]] = {}
    for item in deployments.get("items") or []:
        spec = ((item.get("spec") or {}).get("template") or {}).get("spec") or {}
        containers: list[dict[str, Any]] = []
        for key in ("containers", "initContainers", "ephemeralContainers"):
            containers.extend(spec.get(key) or [])
        for container in containers:
            image = container.get("image") or ""
            parsed = _image_repo_and_tag(image)
            if parsed is None:
                continue
            repo, tag = parsed
            result.setdefault(repo, set()).add(tag)
    return result


def select_tags_to_delete(
    tag_infos: Iterable[TagInfo],
    *,
    referenced: set[str],
    keep_recent: int,
) -> list[str]:
    infos = list(tag_infos)
    protected = set(referenced)
    newest = sorted(infos, key=lambda info: (parse_created(info.created), info.name), reverse=True)
    protected.update(info.name for info in newest[: max(keep_recent, 0)])
    return sorted(info.name for info in infos if info.name not in protected)


def read_zot_credentials(db_path: str, repo_id: int) -> tuple[str, str]:
    connection = sqlite3.connect(f"file:{db_path}?mode=ro", uri=True)
    try:
        rows = connection.execute(
            "select name, value from secrets where repo_id = ? and name in ('zot_username', 'zot_password')",
            (repo_id,),
        ).fetchall()
    finally:
        connection.close()
    values = {name: value for name, value in rows}
    if not values.get("zot_username") or not values.get("zot_password"):
        raise RuntimeError(f"zot_username/zot_password secrets not found for repo {repo_id}")
    return values["zot_username"], values["zot_password"]


class RegistryClient:
    def __init__(self, registry: str, username: str, password: str, timeout: float = 30.0) -> None:
        self.registry = registry.rstrip("/")
        token = base64.b64encode(f"{username}:{password}".encode()).decode()
        self._authorization = f"Basic {token}"
        self.timeout = timeout
        self._created_by_config: dict[str, str] = {}

    def _request(
        self,
        path: str,
        *,
        method: str = "GET",
        accept: str | None = None,
        allow_not_found: bool = False,
    ) -> tuple[int, bytes, dict[str, str]]:
        headers = {"Authorization": self._authorization}
        if accept:
            headers["Accept"] = accept
        request = urllib.request.Request(self.registry + path, headers=headers, method=method)
        try:
            with urllib.request.urlopen(request, timeout=self.timeout) as response:
                return response.status, response.read(), dict(response.headers)
        except urllib.error.HTTPError as exc:
            if allow_not_found and exc.code == 404:
                return 404, b"", dict(exc.headers)
            raise RegistryError(f"{method} {path} returned HTTP {exc.code}") from exc
        except urllib.error.URLError as exc:
            raise RegistryError(f"{method} {path} failed: {exc.reason}") from exc

    def list_repositories(self) -> list[str]:
        status, body, _ = self._request("/v2/_catalog")
        if status != 200:
            raise RegistryError(f"catalog returned HTTP {status}")
        return list(json.loads(body).get("repositories") or [])

    def list_tags(self, repo: str) -> list[str]:
        status, body, _ = self._request(f"/v2/{urllib.parse.quote(repo, safe='/')}/tags/list")
        if status != 200:
            raise RegistryError(f"tags/list for {repo} returned HTTP {status}")
        return list(json.loads(body).get("tags") or [])

    def _manifest(self, repo: str, reference: str) -> dict[str, Any]:
        encoded_repo = urllib.parse.quote(repo, safe="/")
        status, body, _ = self._request(
            f"/v2/{encoded_repo}/manifests/{urllib.parse.quote(reference, safe=':')}",
            accept=MANIFEST_ACCEPT,
        )
        if status != 200:
            raise RegistryError(f"manifest {repo}:{reference} returned HTTP {status}")
        return json.loads(body)

    def tag_created(self, repo: str, tag: str) -> str:
        manifest = self._manifest(repo, tag)
        if "manifests" in manifest:
            children = manifest.get("manifests") or []
            if not children:
                return ""
            manifest = self._manifest(repo, children[0]["digest"])
        digest = (manifest.get("config") or {}).get("digest")
        if not digest:
            return str((manifest.get("annotations") or {}).get("org.opencontainers.image.created") or "")
        if digest not in self._created_by_config:
            encoded_repo = urllib.parse.quote(repo, safe="/")
            status, body, _ = self._request(f"/v2/{encoded_repo}/blobs/{digest}")
            if status != 200:
                raise RegistryError(f"config blob {repo}@{digest} returned HTTP {status}")
            self._created_by_config[digest] = str(json.loads(body).get("created") or "")
        return self._created_by_config[digest]

    def delete_tag(self, repo: str, tag: str) -> None:
        encoded_repo = urllib.parse.quote(repo, safe="/")
        status, _, _ = self._request(
            f"/v2/{encoded_repo}/manifests/{urllib.parse.quote(tag, safe='')}",
            method="DELETE",
            allow_not_found=True,
        )
        if status not in (200, 202, 404):
            raise RegistryError(f"delete {repo}:{tag} returned HTTP {status}")


def deployment_tags(kubeconfig: str, namespace: str, kubectl_image: str) -> dict[str, set[str]]:
    command = [
        "docker",
        "run",
        "--rm",
        "--entrypoint",
        "kubectl",
        "-v",
        f"{kubeconfig}:/kubeconfig:ro",
        "-e",
        "KUBECONFIG=/kubeconfig",
        kubectl_image,
        "-n",
        namespace,
        "get",
        "deploy",
        "-o",
        "json",
    ]
    completed = subprocess.run(command, capture_output=True, text=True, check=False, timeout=120)
    if completed.returncode != 0:
        raise RuntimeError(f"kubectl get deploy failed: {completed.stderr.strip()[:500]}")
    return parse_deployment_tags(json.loads(completed.stdout))


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--registry", default=DEFAULT_REGISTRY)
    parser.add_argument("--repo-prefix", default=DEFAULT_REPO_PREFIX)
    parser.add_argument("--namespace", default=DEFAULT_NAMESPACE)
    parser.add_argument("--keep-recent", type=int, default=DEFAULT_KEEP_RECENT)
    parser.add_argument("--woodpecker-db", default=DEFAULT_WOODPECKER_DB)
    parser.add_argument("--woodpecker-repo-id", type=int, default=DEFAULT_WOODPECKER_REPO_ID)
    parser.add_argument("--kubeconfig", default=DEFAULT_KUBECONFIG)
    parser.add_argument("--kubectl-image", default=DEFAULT_KUBECTL_IMAGE)
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--verbose", action="store_true")
    return parser


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    referenced = deployment_tags(args.kubeconfig, args.namespace, args.kubectl_image)
    username, password = read_zot_credentials(args.woodpecker_db, args.woodpecker_repo_id)
    client = RegistryClient(args.registry, username, password)
    errors: list[str] = []
    deleted_total = 0
    for repo in sorted(client.list_repositories()):
        if not repo.startswith(args.repo_prefix):
            continue
        try:
            tags = client.list_tags(repo)
            infos = [TagInfo(tag, client.tag_created(repo, tag)) for tag in tags]
        except (RegistryError, ValueError) as exc:
            errors.append(f"{repo}: {exc}")
            print(f"{repo}: ERROR {exc}", file=sys.stderr, flush=True)
            continue
        keep_current = referenced.get(repo, set())
        delete = select_tags_to_delete(infos, referenced=keep_current, keep_recent=args.keep_recent)
        stale_current = sorted(keep_current - set(tags))
        print(
            f"{repo}: tags={len(tags)} keep={len(tags) - len(delete)} delete={len(delete)}"
            + (f" deployment_tags_missing={stale_current}" if stale_current else ""),
            flush=True,
        )
        if args.verbose:
            for tag in delete:
                print(f"  {'would delete' if args.dry_run else 'delete'} {tag}", flush=True)
        if args.dry_run:
            continue
        for tag in delete:
            try:
                client.delete_tag(repo, tag)
                deleted_total += 1
            except RegistryError as exc:
                errors.append(f"{repo}@{tag}: {exc}")
                print(f"  ERROR deleting {repo}@{tag}: {exc}", file=sys.stderr, flush=True)
    print(f"done: deleted={deleted_total} dry_run={args.dry_run} errors={len(errors)}", flush=True)
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
