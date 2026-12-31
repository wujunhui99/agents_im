#!/usr/bin/env python3
from __future__ import annotations

import importlib.util
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
SCRIPT = REPO_ROOT / "scripts" / "ci" / "pr-go-tests.py"
_spec = importlib.util.spec_from_file_location("pr_go_tests", SCRIPT)
_module = importlib.util.module_from_spec(_spec)
assert _spec and _spec.loader
_spec.loader.exec_module(_module)


def select(files):
    return _module.select_test_packages(files)


class PrGoTestsSelectionTest(unittest.TestCase):
    def test_changed_go_file_runs_only_its_package(self):
        self.assertEqual(
            select(["service/api-gateway/internal/http/user/logic/user/my_agents_logic_test.go"]),
            ["./service/api-gateway/internal/http/user/logic/user"],
        )

    def test_multiple_changed_packages_are_deduplicated(self):
        files = [
            "service/mcp-gateway/internal/gateway/gateway.go",
            "service/mcp-gateway/internal/gateway/tools_contract_test.go",
            "service/mcp-gateway/internal/gateway/gateway.go",
        ]
        self.assertEqual(select(files), ["./service/mcp-gateway/internal/gateway"])

    def test_shared_go_changes_run_full_suite(self):
        for files in (
            ["pkg/gateway/contract.go"],
            ["go.mod"],
            ["go.sum"],
            ["Dockerfile"],
        ):
            with self.subTest(files=files):
                self.assertIsNone(select(files))

    def test_docs_only_or_empty_changes_skip_go_tests(self):
        for files in (["docs/guide.md"], [".agents/skills/fix-api/SKILL.md"], [], ["web/src/App.tsx"]):
            with self.subTest(files=files):
                self.assertEqual(select(files), [])

    def test_deleted_or_missing_package_is_ignored(self):
        self.assertEqual(select(["service/does-not-exist/x.go"]), [])

    def test_invalid_pipeline_files_fall_back_to_full_suite(self):
        for raw in (None, "", "not-json", "{}", "[1, 2]"):
            with self.subTest(raw=raw):
                self.assertIsNone(_module.load_changed_files(raw))


if __name__ == "__main__":
    unittest.main()
