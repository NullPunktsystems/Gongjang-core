#!/usr/bin/env python3
"""Self-contained unittest suite for Gate-0 branch-aware pre-push and np-pr."""

from __future__ import annotations

import importlib.machinery
import importlib.util
import json
import os
import stat
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPTS_DIR = Path(__file__).resolve().parent
REPO_ROOT = SCRIPTS_DIR.parent
NP_VV = SCRIPTS_DIR / "np-vv"
NP_PR = SCRIPTS_DIR / "np-pr"
ZERO_SHA = "0" * 40


def run_git(args: list[str], cwd: Path) -> str:
    p = subprocess.run(["git", *args], cwd=str(cwd), capture_output=True, text=True, check=True)
    return p.stdout.strip()


class Gate0PRWorkflowTests(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory(prefix="np-vv-pr-test-")
        self.tmp = Path(self._tmp.name)
        self.origin = self.tmp / "origin.git"
        self.repo = self.tmp / "gongjang-core"
        self.vv_runs = self.tmp / "vv-runs"
        self.vv_runs.mkdir()

        subprocess.run(["git", "init", "--bare", "-b", "main", str(self.origin)], capture_output=True, check=True)
        subprocess.run(["git", "init", "-b", "main", str(self.repo)], capture_output=True, check=True)
        run_git(["config", "user.email", "ci@example.invalid"], self.repo)
        run_git(["config", "user.name", "CI Bot"], self.repo)
        run_git(["remote", "add", "origin", str(self.origin)], self.repo)

        (self.repo / "go.mod").write_text("module github.com/NullPunktsystems/Gongjang-core\n\ngo 1.24\n", encoding="utf-8")
        (self.repo / "pkg" / "license").mkdir(parents=True)
        (self.repo / "pkg" / "license" / "gate.go").write_text("package license\n", encoding="utf-8")
        run_git(["add", "."], self.repo)
        run_git(["commit", "-m", "initial commit"], self.repo)
        run_git(["push", "-u", "origin", "main"], self.repo)
        self.base_sha = run_git(["rev-parse", "HEAD"], self.repo)

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def _commit_license_change(self, content: str, msg: str) -> str:
        (self.repo / "pkg" / "license" / "gate.go").write_text(content, encoding="utf-8")
        run_git(["add", "pkg/license/gate.go"], self.repo)
        run_git(["commit", "-m", msg], self.repo)
        return run_git(["rev-parse", "HEAD"], self.repo)

    def _write_stamp(self, head_sha: str) -> None:
        tree_sha = run_git(["rev-parse", f"{head_sha}^{{tree}}"], self.repo)
        sp = self.repo / ".git" / "np-vv-stamps" / f"{head_sha}.json"
        sp.parent.mkdir(parents=True, exist_ok=True)
        sp.write_text(
            json.dumps({
                "repo": "gongjang-core",
                "head_sha": head_sha,
                "tree_sha": tree_sha,
                "upstream_sha": self.base_sha,
                "verified_at_utc": "2026-01-01T00:00:00Z",
                "wall_ms": 123,
                "status": "PASS",
            }),
            encoding="utf-8",
        )

    def _run_pre_push(self, stdin_lines: str) -> subprocess.CompletedProcess[str]:
        env = dict(os.environ)
        env["NP_SKIP_ARCHIVE_SYNC"] = "1"
        env["NP_VV_RUNS_DIR"] = str(self.vv_runs)
        env.pop("NULLPUNKT_HUMAN_LICENSE_APPROVAL", None)
        env.pop("NULLPUNKT_LICENSE_PUSH_REASON", None)
        env.pop("NULLPUNKT_LICENSE_REASON", None)
        env.pop("NP_VV_RUN_ON_PUSH", None)
        return subprocess.run(
            [sys.executable, str(NP_VV), "pre-push"],
            cwd=str(self.repo),
            input=stdin_lines,
            capture_output=True,
            text=True,
            env=env,
            start_new_session=True,
        )

    def test_main_push_non_tty_blocked(self) -> None:
        head = self._commit_license_change(
            "package license\n// change 1\n",
            "feat(license): update gate\n\nLicense-Change-Reason: Update license enforcement gate for automated unit test verification",
        )
        self._write_stamp(head)
        res = self._run_pre_push(f"refs/heads/main {head} refs/heads/main {self.base_sha}\n")
        self.assertNotEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertIn("BLOCKED_NO_HEAD_BOUND_HUMAN_APPROVAL", res.stderr)

    def test_tag_push_non_tty_blocked(self) -> None:
        head = self._commit_license_change(
            "package license\n// tag change\n",
            "feat(license): release tag\n\nLicense-Change-Reason: Tag release build containing license module updates for verification",
        )
        self._write_stamp(head)
        res = self._run_pre_push(f"refs/tags/v1.25.0 {head} refs/tags/v1.25.0 {ZERO_SHA}\n")
        self.assertNotEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertIn("BLOCKED_NO_HEAD_BOUND_HUMAN_APPROVAL", res.stderr)

    def test_mixed_pr_and_main_push_blocked(self) -> None:
        head = self._commit_license_change(
            "package license\n// mixed push\n",
            "feat(license): mixed push\n\nLicense-Change-Reason: Verify mixed push touching protected main ref stays fail-closed",
        )
        self._write_stamp(head)
        stdin_data = (
            f"refs/heads/pr/test-gate0 {head} refs/heads/pr/test-gate0 {ZERO_SHA}\n"
            f"refs/heads/main {head} refs/heads/main {self.base_sha}\n"
        )
        res = self._run_pre_push(stdin_data)
        self.assertNotEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertIn("BLOCKED_NO_HEAD_BOUND_HUMAN_APPROVAL", res.stderr)

    def test_pr_and_release_branch_push_allowed_and_audited(self) -> None:
        head = self._commit_license_change(
            "package license\n// pr branch\n",
            "feat(license): pr branch change\n\nLicense-Change-Reason: Validate non-interactive PR branch Gate-0 approval with valid trailer",
        )
        self._write_stamp(head)
        for ref in ("refs/heads/pr/test-gate0", "refs/heads/release/v1.25.0"):
            res = self._run_pre_push(f"{ref} {head} {ref} {ZERO_SHA}\n")
            self.assertEqual(res.returncode, 0, f"failed for {ref}:\n{res.stdout}\n{res.stderr}")
            self.assertIn("APPROVED_PR_BRANCH", res.stdout)
        audit_text = (self.vv_runs / "license-audit.md").read_text(encoding="utf-8")
        self.assertIn("APPROVED_PR_BRANCH", audit_text)
        self.assertIn("refs/heads/pr/test-gate0", audit_text)
        self.assertIn("refs/heads/release/v1.25.0", audit_text)

    def test_pr_branch_blocked_if_any_commit_missing_or_placeholder_reason(self) -> None:
        # Commit 1 has a valid reason; Commit 2 has a placeholder reason.
        self._commit_license_change(
            "package license\n// commit 1\n",
            "feat(license): valid commit\n\nLicense-Change-Reason: Legitimate first commit with full explanation for audit trail",
        )
        head_placeholder = self._commit_license_change(
            "package license\n// commit 2\n",
            "feat(license): placeholder trailer\n\nLicense-Change-Reason: wip",
        )
        self._write_stamp(head_placeholder)
        res1 = self._run_pre_push(f"refs/heads/pr/test-gate0 {head_placeholder} refs/heads/pr/test-gate0 {ZERO_SHA}\n")
        self.assertNotEqual(res1.returncode, 0, res1.stdout + res1.stderr)
        self.assertIn("BLOCKED_PR_MISSING_COMMIT_REASON", res1.stderr)

        # Commit 3 has no trailer at all.
        head_missing = self._commit_license_change(
            "package license\n// commit 3\n",
            "feat(license): missing trailer completely",
        )
        self._write_stamp(head_missing)
        res2 = self._run_pre_push(f"refs/heads/pr/test-gate0 {head_missing} refs/heads/pr/test-gate0 {ZERO_SHA}\n")
        self.assertNotEqual(res2.returncode, 0, res2.stdout + res2.stderr)
        self.assertIn("BLOCKED_PR_MISSING_COMMIT_REASON", res2.stderr)

    def test_non_gate0_direct_main_push_blocked_but_pr_tag_and_delete_allowed(self) -> None:
        (self.repo / "README.md").write_text("# non-gate0 change\n", encoding="utf-8")
        run_git(["add", "README.md"], self.repo)
        run_git(["commit", "-m", "docs: non-gate0 update"], self.repo)
        head = run_git(["rev-parse", "HEAD"], self.repo)
        self._write_stamp(head)

        res_main = self._run_pre_push(f"refs/heads/main {head} refs/heads/main {self.base_sha}\n")
        self.assertNotEqual(res_main.returncode, 0, res_main.stdout + res_main.stderr)
        self.assertIn("BLOCKED_DIRECT_MAIN_PUSH", res_main.stderr)

        res_pr = self._run_pre_push(f"refs/heads/pr/docs-update {head} refs/heads/pr/docs-update {ZERO_SHA}\n")
        self.assertEqual(res_pr.returncode, 0, res_pr.stdout + res_pr.stderr)

        res_del = self._run_pre_push(f"(delete) {ZERO_SHA} refs/heads/feat/old {self.base_sha}\n")
        self.assertEqual(res_del.returncode, 0, res_del.stdout + res_del.stderr)

        run_git(["reset", "--hard", self.base_sha], self.repo)
        res_tag = self._run_pre_push(f"refs/tags/v1.25.0 {self.base_sha} refs/tags/v1.25.0 {ZERO_SHA}\n")
        self.assertEqual(res_tag.returncode, 0, res_tag.stdout + res_tag.stderr)

    def test_static_guards_and_self_protection(self) -> None:
        vv_lines = len(NP_VV.read_text(encoding="utf-8").splitlines())
        pr_lines = len(NP_PR.read_text(encoding="utf-8").splitlines())
        self.assertLessEqual(vv_lines, 1000, f"scripts/np-vv has {vv_lines} lines (>1000)")
        self.assertLessEqual(pr_lines, 400, f"scripts/np-pr has {pr_lines} lines (>400)")
        self.assertTrue(bool(NP_PR.stat().st_mode & stat.S_IXUSR), "scripts/np-pr must be executable")

        forbidden_paths = ["/" + "home/" + "cinder", "/" + "mnt/" + "bigdrive"]
        for path in (NP_VV, NP_PR, Path(__file__).resolve()):
            text = path.read_text(encoding="utf-8")
            for bad in forbidden_paths:
                self.assertNotIn(bad, text, f"hardcoded path {bad!r} found in {path.name}")

        pr_text = NP_PR.read_text(encoding="utf-8")
        self.assertNotIn("gh " + "pr " + "merge", pr_text, "scripts/np-pr must never invoke merge")

        loader = importlib.machinery.SourceFileLoader("np_vv_guard_test", str(NP_VV))
        spec = importlib.util.spec_from_loader(loader.name, loader)
        assert spec and spec.loader
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        self.assertTrue(mod.is_license_critical("scripts/np-pr"), "scripts/np-pr must be Gate-0 protected")

    def test_pr_help_delegation_direct_and_thin_launcher(self) -> None:
        res = subprocess.run([sys.executable, str(NP_VV), "pr", "--help"], capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn("np-vv pr", res.stdout)
        self.assertIn("--branch", res.stdout)

        # Find sibling Aperture thin launcher dynamically (works in normal checkouts and worktrees).
        thin_launcher: Path | None = None
        for entry in sorted(REPO_ROOT.parent.iterdir()):
            if entry.is_dir() and "aperture" in entry.name.lower():
                cand = entry / "scripts" / "np-vv"
                if cand.is_file():
                    thin_launcher = cand
                    break

        env = {**os.environ, "NP_CORE_DIR": str(REPO_ROOT)}
        if thin_launcher is not None:
            res_ap = subprocess.run([sys.executable, str(thin_launcher), "pr", "--help"], capture_output=True, text=True, env=env)
            self.assertEqual(res_ap.returncode, 0, res_ap.stderr)
            self.assertIn("np-vv pr", res_ap.stdout)
            self.assertIn("--branch", res_ap.stdout)


if __name__ == "__main__":
    unittest.main()
