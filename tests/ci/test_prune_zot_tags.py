#!/usr/bin/env python3
from __future__ import annotations

import importlib.util
import sqlite3
import sys
import tempfile
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
SCRIPT = REPO_ROOT / "scripts" / "ci" / "prune-zot-tags.py"
_spec = importlib.util.spec_from_file_location("prune_zot_tags", SCRIPT)
_module = importlib.util.module_from_spec(_spec)
assert _spec and _spec.loader
sys.modules[_spec.name] = _module
_spec.loader.exec_module(_module)


class ParseDeploymentTagsTest(unittest.TestCase):
    def test_collects_agents_im_images_from_all_container_lists(self):
        deployments = {
            "items": [
                {
                    "spec": {
                        "template": {
                            "spec": {
                                "containers": [
                                    {"image": "127.0.0.1:30500/agents-im/web:aaaaaaaa"},
                                    {"image": "ghcr.io/wujunhui99/agents_im/wsfanout:proto2"},
                                ],
                                "initContainers": [
                                    {"image": "127.0.0.1:30500/agents-im/web:bbbbbbbb"},
                                ],
                            }
                        }
                    }
                }
            ]
        }
        self.assertEqual(
            _module.parse_deployment_tags(deployments),
            {"agents-im/web": {"aaaaaaaa", "bbbbbbbb"}},
        )

    def test_ignores_images_without_a_tag(self):
        deployments = {"items": [{"spec": {"template": {"spec": {
            "containers": [{"image": "127.0.0.1:30500/agents-im/web@sha256:abc"}]
        }}}}]}
        self.assertEqual(_module.parse_deployment_tags(deployments), {})


class SelectTagsToDeleteTest(unittest.TestCase):
    def test_keeps_referenced_tag_even_when_older_than_recent_window(self):
        infos = [
            _module.TagInfo("old", "2026-01-01T00:00:00Z"),
            _module.TagInfo("new1", "2027-01-01T00:00:00Z"),
            _module.TagInfo("new2", "2027-01-02T00:00:00Z"),
        ]
        delete = _module.select_tags_to_delete(infos, referenced={"old"}, keep_recent=1)
        self.assertEqual(delete, ["new1"])

    def test_keeps_n_most_recent_tags(self):
        infos = [
            _module.TagInfo("t1", "2026-01-01T00:00:00Z"),
            _module.TagInfo("t2", "2026-01-02T00:00:00Z"),
            _module.TagInfo("t3", "2026-01-03T00:00:00Z"),
            _module.TagInfo("t4", "2026-01-04T00:00:00Z"),
        ]
        self.assertEqual(
            _module.select_tags_to_delete(infos, referenced=set(), keep_recent=2),
            ["t1", "t2"],
        )

    def test_invalid_created_timestamp_is_oldest(self):
        infos = [
            _module.TagInfo("bad", "not-a-date"),
            _module.TagInfo("good", "2027-01-01T00:00:00Z"),
        ]
        self.assertEqual(
            _module.select_tags_to_delete(infos, referenced=set(), keep_recent=1),
            ["bad"],
        )


class ReadCredentialsTest(unittest.TestCase):
    def test_reads_username_and_password_for_repo(self):
        with tempfile.TemporaryDirectory() as tmp:
            db = Path(tmp) / "woodpecker.sqlite"
            connection = sqlite3.connect(db)
            connection.execute("create table secrets (id integer primary key, repo_id integer, name text, value text)")
            connection.executemany(
                "insert into secrets (repo_id, name, value) values (?, ?, ?)",
                [
                    (1, "zot_username", "ci-user"),
                    (1, "zot_password", "ci-pass"),
                    (2, "zot_username", "other"),
                ],
            )
            connection.commit()
            connection.close()
            self.assertEqual(_module.read_zot_credentials(str(db), 1), ("ci-user", "ci-pass"))

    def test_missing_credentials_fail_visibly(self):
        with tempfile.TemporaryDirectory() as tmp:
            db = Path(tmp) / "woodpecker.sqlite"
            connection = sqlite3.connect(db)
            connection.execute("create table secrets (id integer primary key, repo_id integer, name text, value text)")
            connection.commit()
            connection.close()
            with self.assertRaises(RuntimeError):
                _module.read_zot_credentials(str(db), 1)


if __name__ == "__main__":
    unittest.main()
