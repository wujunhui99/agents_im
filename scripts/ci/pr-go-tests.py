#!/usr/bin/env python3
"""Run Go tests for packages affected by a pull request.

Uses Woodpecker's CI_PIPELINE_FILES (a JSON array of changed paths).
Changed source packages are expanded through the Go import graph to include
repository packages whose tests depend on them. Falls back to the full Go test
suite if the changed-file list is missing (for example when more than 500 files
changed), when shared build inputs changed, or when the package graph cannot be
loaded. For local use, pass explicit paths as arguments.
"""
from __future__ import annotations

import json
import os
import subprocess
import sys
from pathlib import Path
from typing import NamedTuple

REPO_ROOT = Path(__file__).resolve().parents[2]
FULL_SUITE_FILES = frozenset({"go.mod", "go.sum", "Dockerfile"})
FULL_SUITE_PREFIXES = ("ci/",)


class GoPackage(NamedTuple):
    import_path: str
    directory: str
    deps: frozenset[str]
    test_imports: frozenset[str]


PackageGraph = dict[str, GoPackage]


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


def parse_package_graph(raw: str) -> PackageGraph:
    """Parse a stream of `go list -json` package objects, keyed by directory."""
    graph: PackageGraph = {}
    decoder = json.JSONDecoder()
    index = 0
    while index < len(raw):
        while index < len(raw) and raw[index].isspace():
            index += 1
        if index >= len(raw):
            break
        item, index = decoder.raw_decode(raw, index)
        directory = item.get("Dir")
        import_path = item.get("ImportPath")
        if not directory or not import_path:
            continue
        directory = os.path.realpath(directory)
        graph[directory] = GoPackage(
            import_path=import_path,
            directory=directory,
            deps=frozenset(item.get("Deps") or ()),
            test_imports=frozenset(item.get("TestImports") or ())
            | frozenset(item.get("XTestImports") or ()),
        )
    return graph


def load_package_graph() -> PackageGraph | None:
    """Return the repository import graph, or None when it cannot be loaded."""
    try:
        result = subprocess.run(
            ["go", "list", "-deps", "-json", "./..."],
            cwd=REPO_ROOT,
            capture_output=True,
            text=True,
            check=False,
            timeout=300,
        )
    except (OSError, subprocess.TimeoutExpired) as exc:
        print(f"Unable to run go list for package graph: {exc}", file=sys.stderr, flush=True)
        return None
    if result.returncode != 0:
        if result.stderr.strip():
            print(result.stderr.strip(), file=sys.stderr, flush=True)
        return None
    try:
        return parse_package_graph(result.stdout)
    except json.JSONDecodeError as exc:
        print(f"Unable to parse go list package graph: {exc}", file=sys.stderr, flush=True)
        return None


def _is_repo_package(directory: str) -> bool:
    try:
        Path(directory).relative_to(REPO_ROOT)
    except ValueError:
        return False
    return True


def _relative_package_dir(directory: str) -> str | None:
    try:
        relative = Path(directory).relative_to(REPO_ROOT).as_posix()
    except ValueError:
        return None
    return "." if relative == "." else "./" + relative


def select_test_packages(
    files: list[str],
    *,
    graph: PackageGraph | None = None,
) -> list[str] | None:
    """Return package dirs to test, or None for the full suite."""
    normalized = normalize_paths(files)
    if not normalized:
        return []
    for path in normalized:
        if path in FULL_SUITE_FILES or path.startswith(FULL_SUITE_PREFIXES):
            return None
    go_files = [path for path in normalized if path.endswith(".go")]
    if not go_files:
        return []
    source_files = [path for path in go_files if not path.endswith("_test.go")]
    if not source_files:
        package_dirs: set[str] = set()
        for path in go_files:
            parent = Path(path).parent.as_posix()
            package_dirs.add("./" + parent if parent != "." else ".")
        existing: list[str] = []
        for package in sorted(package_dirs):
            directory = REPO_ROOT if package == "." else REPO_ROOT / package.removeprefix("./")
            if directory.is_dir() and any(directory.glob("*.go")):
                existing.append(package)
        return existing

    if graph is None:
        graph = load_package_graph()
        if graph is None:
            return None

    changed_imports: set[str] = set()
    source_imports: set[str] = set()
    for path in go_files:
        file_path = REPO_ROOT / path
        package = graph.get(os.path.realpath(file_path.parent))
        if package is None:
            # A deleted package or a package omitted by this platform's build
            # constraints could break current or dependent package tests. We
            # cannot prove otherwise from the current graph, so run everything.
            return None
        changed_imports.add(package.import_path)
        if not path.endswith("_test.go"):
            source_imports.add(package.import_path)

    affected = set(changed_imports)
    for package in graph.values():
        if not _is_repo_package(package.directory):
            continue
        if package.deps & source_imports or package.test_imports & source_imports:
            affected.add(package.import_path)

    by_import = {package.import_path: package for package in graph.values()}
    selected: set[str] = set()
    for import_path in affected:
        package = by_import.get(import_path)
        if package is None:
            continue
        relative = _relative_package_dir(package.directory)
        if relative is not None:
            selected.add(relative)
    return sorted(selected)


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
        print(f"Running {len(packages)} affected Go package(s):", " ".join(packages), flush=True)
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
