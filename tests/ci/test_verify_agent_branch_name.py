#!/usr/bin/env python3
from __future__ import annotations

import os
import subprocess
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
SCRIPT = REPO_ROOT / "scripts" / "ci" / "verify-agent-branch-name.sh"


class VerifyAgentBranchNameTest(unittest.TestCase):
    def run_check(self, branch: str) -> subprocess.CompletedProcess[str]:
        env = {**os.environ, "AGENT_BRANCH_NAME": branch}
        return subprocess.run(
            ["bash", str(SCRIPT)],
            cwd=REPO_ROOT,
            env=env,
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            check=False,
        )

    def test_accepts_arbitrary_agent_id_slugs(self) -> None:
        for branch in (
            "feature/deepseek/issue-778-unrestricted-agent-id",
            "fix/gpt-5/issue-779-login",
            "chore/any-agent/issue-780-cleanup",
            "docs/any-agent/task-desc",
        ):
            with self.subTest(branch=branch):
                result = self.run_check(branch)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_rejects_invalid_branch_format(self) -> None:
        for branch in (
            "feature/issue-778-missing-agent",
            "feature/DeepSeek/issue-778-uppercase-agent",
            "feature/deep seek/issue-778-space-agent",
            "feature/deep_seek/issue-778-underscore-agent",
            "feature/deepseek/778-missing-issue-prefix",
            "feature/deepseek/issue-778-extra/segment",
        ):
            with self.subTest(branch=branch):
                result = self.run_check(branch)
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)


if __name__ == "__main__":
    unittest.main()
