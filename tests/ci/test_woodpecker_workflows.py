#!/usr/bin/env python3
from __future__ import annotations

import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
WOODPECKER = REPO_ROOT / ".woodpecker"
REQUIRED_EXCLUDES = (
    '"**/*_test.go"',
    '"**/testdata/**"',
    '"**/*.test.ts"',
    '"**/*.test.tsx"',
    '"**/*.md"',
    '"**/__tests__/**"',
)


class WoodpeckerWorkflowGuardTest(unittest.TestCase):
    def test_service_build_deploy_workflows_are_main_only_and_exclude_non_runtime_paths(self):
        deploy_workflows = [
            path
            for path in sorted(WOODPECKER.glob("*.yaml"))
            if "deploy-prod" in path.read_text(encoding="utf-8")
        ]
        self.assertGreaterEqual(len(deploy_workflows), 15)
        for path in deploy_workflows:
            with self.subTest(workflow=path.name):
                head = path.read_text(encoding="utf-8").split("steps:", 1)[0]
                self.assertIn("branch: main", head)
                self.assertIn("exclude:", head)
                for pattern in REQUIRED_EXCLUDES:
                    self.assertIn(pattern, head)

    def test_pr_workflow_runs_on_main_pull_requests_with_path_gated_checks(self):
        text = (WOODPECKER / "pr-verify.yaml").read_text(encoding="utf-8")
        self.assertIn("event: pull_request", text)
        self.assertIn("branch: main", text)
        for step in (
            "pr-policy",
            "markdown-link-check",
            "go-tests",
            "web-verify",
            "console-web-verify",
            "mail-web-verify",
            "ci-tests",
            "verify-static",
        ):
            with self.subTest(step=step):
                self.assertIn(f"- name: {step}", text)
        self.assertIn("scripts/ci/pr-go-tests.py", text)
        self.assertIn("scripts/ci/pr-markdown-link-check.sh", text)
        self.assertIn("npm --prefix web run lint", text)
        self.assertIn("npm --prefix web run test:run", text)
        self.assertIn("npm --prefix web run build", text)
        self.assertIn("python3 -m unittest discover", text)
        self.assertIn("bash scripts/verify-static.sh", text)


if __name__ == "__main__":
    unittest.main()
