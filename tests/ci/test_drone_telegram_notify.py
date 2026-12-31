#!/usr/bin/env python3
from __future__ import annotations

import os
import subprocess
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
NOTIFY_SCRIPT = REPO_ROOT / "scripts" / "ci" / "drone-telegram-notify.py"


class DroneTelegramNotifyAttributionTest(unittest.TestCase):
    def run_notify(self, **overrides: str) -> subprocess.CompletedProcess[str]:
        env = {
            **os.environ,
            "DRONE_TELEGRAM_DRY_RUN": "1",
            "DRONE_BUILD_STATUS": "failure",
            "DRONE_REPO": "wujunhui99/agents_im",
            "DRONE_BUILD_EVENT": "pull_request",
            "DRONE_STAGE_NAME": "verification",
            "DRONE_SOURCE_BRANCH": "fix/hermes/issue-123-attribution-check",
            "DRONE_TARGET_BRANCH": "develop",
            "DRONE_COMMIT_BRANCH": "",
            "DRONE_COMMIT_SHA": "0123456789abcdef",
            "DRONE_COMMIT_AUTHOR": "Hermes (AI Agent)",
            "DRONE_COMMIT_AUTHOR_EMAIL": "hermes@agents.noreply.local",
            "DRONE_COMMIT_MESSAGE": (
                "fix(ci)[hermes]: check agent attribution\n\n"
                "Issue: #123\nAgent: hermes\nHuman-Owner: junhui\n"
            ),
            "DRONE_BUILD_STARTED": "0",
        }
        env.update(overrides)
        return subprocess.run(
            ["python3", str(NOTIFY_SCRIPT), "failure"],
            cwd=REPO_ROOT,
            env=env,
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            check=False,
        )

    def test_pr_notification_uses_development_branch_agent(self) -> None:
        result = self.run_notify(
            DRONE_SOURCE_BRANCH="fix/hermes/issue-123-attribution-check",
            DRONE_COMMIT_AUTHOR="Hermes (AI Agent)",
            DRONE_COMMIT_AUTHOR_EMAIL="hermes@agents.noreply.local",
            DRONE_COMMIT_MESSAGE=(
                "fix(ci)[hermes]: check agent attribution\n\n"
                "Issue: #123\nAgent: hermes\nHuman-Owner: junhui\n"
            ),
        )

        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("Agent: hermes @ws_ubuntu_hermes_bot", result.stdout)
        self.assertIn("Attribution: branch", result.stdout)
        self.assertNotIn("Attribution mismatch", result.stdout)

    def test_main_push_notification_routes_to_merged_feature_agent(self) -> None:
        result = self.run_notify(
            DRONE_BUILD_EVENT="push",
            DRONE_SOURCE_BRANCH="",
            DRONE_TARGET_BRANCH="",
            DRONE_COMMIT_BRANCH="main",
            DRONE_COMMIT_AUTHOR="wujunhui99",
            DRONE_COMMIT_AUTHOR_EMAIL="53573423+wujunhui99@users.noreply.github.com",
            DRONE_COMMIT_MESSAGE=(
                "feat(agent)[hermes]: add agent runtime feature (#123)\n\n"
                "Issue: #123\nAgent: hermes\nHuman-Owner: junhui\n"
            ),
        )

        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("Agent: hermes @ws_ubuntu_hermes_bot", result.stdout)
        self.assertIn("Attribution: commit subject", result.stdout)
        self.assertNotIn("Attribution mismatch", result.stdout)

    def test_main_merge_commit_notification_uses_source_branch_agent(self) -> None:
        result = self.run_notify(
            DRONE_BUILD_EVENT="push",
            DRONE_SOURCE_BRANCH="",
            DRONE_TARGET_BRANCH="",
            DRONE_COMMIT_BRANCH="main",
            DRONE_COMMIT_AUTHOR="wujunhui99",
            DRONE_COMMIT_AUTHOR_EMAIL="53573423+wujunhui99@users.noreply.github.com",
            DRONE_COMMIT_MESSAGE=(
                "Merge pull request #281 from wujunhui99/fix/helios/issue-280-login-refresh\n\n"
                "fix(auth): repair login refresh token handling\n"
            ),
        )

        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("Agent: helios @ws_ubuntu_claw_bot", result.stdout)
        self.assertIn("Attribution: merged source branch", result.stdout)
        self.assertNotIn("Attribution mismatch", result.stdout)

    def test_arbitrary_agent_id_is_attributed_without_known_mention(self) -> None:
        result = self.run_notify(
            DRONE_SOURCE_BRANCH="chore/deepseek/issue-778-unrestricted-agent-id",
            DRONE_COMMIT_AUTHOR="DeepSeek (AI Agent)",
            DRONE_COMMIT_AUTHOR_EMAIL="deepseek@agents.noreply.local",
            DRONE_COMMIT_MESSAGE=(
                "chore(ci)[deepseek]: allow any agent id\n\n"
                "Issue: #778\nAgent: deepseek\nHuman-Owner: junhui\n"
            ),
        )

        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r"(?m)^Agent: deepseek\s*$")
        self.assertIn("Attribution: branch", result.stdout)
        self.assertNotIn("Attribution mismatch", result.stdout)
        self.assertNotIn("No agent found", result.stdout)

    def test_devops_push_notification_routes_to_eino_owner(self) -> None:
        result = self.run_notify(
            DRONE_BUILD_EVENT="push",
            DRONE_SOURCE_BRANCH="",
            DRONE_TARGET_BRANCH="",
            DRONE_COMMIT_BRANCH="devops",
            DRONE_COMMIT_AUTHOR="Achilles (AI Agent)",
            DRONE_COMMIT_AUTHOR_EMAIL="achilles@agents.noreply.local",
            DRONE_COMMIT_MESSAGE=(
                "ci(trace)[achilles]: adjust observability config\n\n"
                "Issue: #124\nAgent: achilles\nHuman-Owner: junhui\n"
            ),
        )

        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("Agent: eino @eino_hermes_bot", result.stdout)
        self.assertIn("Attribution: devops owner", result.stdout)
        self.assertNotIn("Attribution mismatch", result.stdout)

    def test_unreachable_telegram_is_best_effort_and_does_not_fail_build(self) -> None:
        # Point the API at a closed local port so the send always fails fast,
        # then assert the script retries and still exits 0 (best-effort) — a
        # flaky Telegram egress must not red-fail a healthy pipeline (#659).
        result = self.run_notify(
            DRONE_TELEGRAM_DRY_RUN="0",
            TELEGRAM_BOT_TOKEN="dummy-token",
            TELEGRAM_CHAT_ID="123456",
            TELEGRAM_API_BASE="http://127.0.0.1:1",
            TELEGRAM_MAX_ATTEMPTS="2",
            TELEGRAM_RETRY_BACKOFF_SECONDS="0",
        )

        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("attempt 1/2 failed", result.stderr)
        self.assertIn("attempt 2/2 failed", result.stderr)
        self.assertIn("best-effort", result.stderr)


if __name__ == "__main__":
    unittest.main()
