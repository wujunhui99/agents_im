#!/usr/bin/env python3
"""Run Go tests for packages affected by a pull request.

Uses Woodpecker's CI_PIPELINE_FILES (a JSON array of changed paths).
Falls back to the full Go test suite if the changed-file list is missing
(for example when more than 500 files changed) or when shared Go
dependencies changed. For local use, pass explicit paths as arguments.
"""
from __future__ import annotations

import json
import os
import subprocess
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]


def load_changed_files(raw: str | None) -> list[str] | None:
    if raw is None or not raw.strip():
        return None
    try:
        data = json.loads(raw)
    except json.JSONDecodeError:
        return None
    if not isinstance(data, list) or not all(isinstance(item, str) for item in data):
        return None
    return data


def normalize_paths(files: list[str]) -> list[str]:
    normalized: set[str] = set()
    for item in files:
        value = item.strip().replace("\\", "/")
        while value.startswith("./"):
            value = value[2:]
        if value:
            normalized.add(value)
    return sorted(normalized)


def select_test_packages(files: list[str]) -> list[str] | None:
    """Return package dirs to test, or None for the full suite."""
    normalized = normalize_paths(files)
    if not normalized:
        return []
    package_dirs: set[str] = set()
    for path in normalized:
        if path in ("go.mod", "go.sum") or path.startswith("pkg/") or path.startswith("ci/") or path == "Dockerfile":
            return None
        if not path.endswith(".go"):
            continue
        parent = Path(path).parent.as_posix()
        package_dirs.add("./" + parent if parent != "." else ".")
    existing: list[str] = []
    for package in sorted(package_dirs):
        directory = REPO_ROOT if package == "." else REPO_ROOT / package.removeprefix("./")
        if directory.is_dir() and any(directory.glob("*.go")):
            existing.append(package)
    return existing


def run_go_tests(packages: list[str] | None) -> int:
    command = ["go", "test"]
    if packages is None:
        command.append("./...")
        print("Running full Go test suite")
    elif not packages:
        print("No affected Go packages; skipping go test")
        return 0
    else:
        command.extend(packages)
        print("Running affected Go package tests:", " ".join(packages))
    return subprocess.run(command, cwd=REPO_ROOT, check=False).returncode


def main(argv: list[str]) -> int:
    files = load_changed_files(os.environ.get("CI_PIPELINE_FILES"))
    if files is None:
        if len(argv) > 1:
            files = argv[1:]
        else:
            print("CI_PIPELINE_FILES unavailable; running full Go test suite", flush=True)
            return run_go_tests(None)
    return run_go_tests(select_test_packages(files))


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
