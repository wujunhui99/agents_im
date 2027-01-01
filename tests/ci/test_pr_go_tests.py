#!/usr/bin/env python3
from __future__ import annotations

import importlib.util
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest import mock

REPO_ROOT = Path(__file__).resolve().parents[2]
SCRIPT = REPO_ROOT / "scripts" / "ci" / "pr-go-tests.py"
_spec = importlib.util.spec_from_file_location("pr_go_tests", SCRIPT)
_module = importlib.util.module_from_spec(_spec)
assert _spec and _spec.loader
_spec.loader.exec_module(_module)


MODULE_PREFIX = "github.com/wujunhui99/agents_im/"


def select(files, **kwargs):
    return _module.select_test_packages(files, **kwargs)


def make_package(relative, deps=(), test_imports=()):
    return _module.GoPackage(
        import_path=MODULE_PREFIX + relative,
        directory=os.path.realpath(REPO_ROOT / relative),
        deps=frozenset(MODULE_PREFIX + item for item in deps),
        test_imports=frozenset(MODULE_PREFIX + item for item in test_imports),
    )


def make_graph(*packages):
    return {package.directory: package for package in packages}


class PrGoTestsSelectionTest(unittest.TestCase):
    def test_changed_go_file_runs_only_its_package(self):
        self.assertEqual(
            select(["service/api-gateway/internal/ready/ready_test.go"]),
            ["./service/api-gateway/internal/ready"],
        )

    def test_multiple_changed_packages_are_deduplicated(self):
        files = [
            "service/mcp-gateway/internal/gateway/gateway_test.go",
            "service/mcp-gateway/internal/gateway/tools_contract_test.go",
            "service/mcp-gateway/internal/gateway/gateway_test.go",
        ]
        self.assertEqual(select(files), ["./service/mcp-gateway/internal/gateway"])

    def test_shared_go_changes_run_full_suite(self):
        for files in (
            ["go.mod"],
            ["go.sum"],
            ["Dockerfile"],
            ["ci/pr-go-tests.Dockerfile"],
        ):
            with self.subTest(files=files):
                self.assertIsNone(select(files))

    def test_pkg_change_is_scoped_by_dependency_graph(self):
        graph = make_graph(
            make_package("pkg/auth/token"),
            make_package("pkg/gateway/auth", deps=("pkg/auth/token",)),
            make_package("service/demo/consumer", test_imports=("pkg/auth/token",)),
            make_package("service/demo/unrelated"),
        )
        self.assertEqual(
            select(["pkg/auth/token/token.go"], graph=graph),
            ["./pkg/auth/token", "./pkg/gateway/auth", "./service/demo/consumer"],
        )

    def test_changed_source_package_runs_its_own_tests_and_dependents(self):
        graph = make_graph(
            make_package("service/mailbox"),
            make_package("service/mailbox/internal/service"),
            make_package("service/mailbox/internal/httpapi", deps=("service/mailbox/internal/service",)),
            make_package("service/unrelated"),
        )
        self.assertEqual(
            select(
                ["service/mailbox/internal/service/service.go", "service/mailbox/main_test.go"],
                graph=graph,
            ),
            [
                "./service/mailbox",
                "./service/mailbox/internal/httpapi",
                "./service/mailbox/internal/service",
            ],
        )

    def test_test_only_change_does_not_load_package_graph(self):
        with mock.patch.object(_module, "load_package_graph", side_effect=AssertionError("unexpected go list")):
            self.assertEqual(
                select(["service/api-gateway/internal/ready/ready_test.go"]),
                ["./service/api-gateway/internal/ready"],
            )

    def test_graph_load_failure_falls_back_to_full_suite(self):
        with mock.patch.object(_module, "load_package_graph", return_value=None):
            self.assertIsNone(select(["pkg/auth/token/token.go"]))

    def test_existing_source_file_missing_from_graph_falls_back_to_full_suite(self):
        self.assertIsNone(select(["pkg/auth/token/token.go"], graph={}))

    def test_docs_only_or_empty_changes_skip_go_tests(self):
        for files in (["docs/guide.md"], [".agents/skills/fix-api/SKILL.md"], [], ["web/src/App.tsx"]):
            with self.subTest(files=files):
                self.assertEqual(select(files), [])

    def test_deleted_or_missing_package_falls_back_to_full_suite(self):
        self.assertIsNone(select(["service/does-not-exist/x.go"], graph={}))

    def test_parse_package_graph_stream(self):
        with tempfile.TemporaryDirectory() as tmp:
            first = Path(tmp) / "first"
            second = Path(tmp) / "second"
            raw = "\n".join(
                [
                    json.dumps(
                        {
                            "Dir": str(first),
                            "ImportPath": "example.com/first",
                            "Deps": ["example.com/second"],
                            "TestImports": ["example.com/test-only"],
                            "XTestImports": ["example.com/external-test"],
                        }
                    ),
                    json.dumps(
                        {
                            "Dir": str(second),
                            "ImportPath": "example.com/second",
                        }
                    ),
                ]
            )
            graph = _module.parse_package_graph(raw)
            self.assertEqual(set(graph), {os.path.realpath(first), os.path.realpath(second)})
            parsed = graph[os.path.realpath(first)]
            self.assertEqual(parsed.import_path, "example.com/first")
            self.assertEqual(parsed.deps, frozenset({"example.com/second"}))
            self.assertEqual(
                parsed.test_imports,
                frozenset({"example.com/test-only", "example.com/external-test"}),
            )

    def test_invalid_pipeline_files_fall_back_to_full_suite(self):
        for raw in (None, "", "not-json", "{}", "[1, 2]"):
            with self.subTest(raw=raw):
                self.assertIsNone(_module.load_changed_files(raw))


if __name__ == "__main__":
    unittest.main()
