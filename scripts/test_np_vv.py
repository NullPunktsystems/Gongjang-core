#!/usr/bin/env python3
"""Regression torture tests for scripts/np-vv proving all 6 security/portability fixes."""

import importlib.machinery
import importlib.util
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode = True

NP_VV_PATH = Path(__file__).resolve().parent / "np-vv"


def load_np_vv():
    loader = importlib.machinery.SourceFileLoader("np_vv_mod", str(NP_VV_PATH))
    spec = importlib.util.spec_from_loader("np_vv_mod", loader)
    mod = importlib.util.module_from_spec(spec)
    loader.exec_module(mod)
    return mod


class TestNPVVHardening(unittest.TestCase):
    def setUp(self):
        self.mod = load_np_vv()

    def test_no_hardcoded_local_paths_in_script(self):
        src = NP_VV_PATH.read_text(encoding="utf-8")
        self.assertNotIn("/home/cinder", src)
        self.assertNotIn("/mnt/bigdrive", src)
        self.assertNotIn("transcript.jsonl", src)
        self.assertNotIn("collect_context_telemetry", src)

    def test_gate0_guards_itself_hooks_and_flake(self):
        for protected in (
            "scripts/np-vv",
            ".githooks/pre-commit",
            ".githooks/pre-push",
            "flake.nix",
            "pkg/license/license.go",
            "cmd/np-license-api/main.go",
        ):
            self.assertTrue(self.mod.is_license_critical(protected), f"must guard {protected}")

    def test_test_go_secrets_blocked_unless_inline_allow(self):
        # Construct synthetic token dynamically so this test file itself stays clean.
        fake_tok = "NP-PRO-" + "-".join(["A1B2", "C3D4", "E5F6", "1234", "5678", "9ABC"])
        hits = self.mod.scan_bytes_for_secrets("pkg/foo/bar_test.go", f'const tok = "{fake_tok}"\n'.encode())
        self.assertEqual(len(hits), 1)
        self.assertEqual(hits[0][2], "nullpunkt-pro-token")

        allowed = self.mod.scan_bytes_for_secrets(
            "pkg/foo/bar_test.go",
            f'const tok = "{fake_tok}" // gitleaks:allow synthetic\n'.encode(),
        )
        self.assertEqual(allowed, [])

    def test_staged_blob_scanned_even_after_working_tree_delete(self):
        """Proves Bug #2 is fixed: secret staged in index, then removed from disk, MUST still fail Gate 2."""
        gitleaks = self.mod.resolve_bin("gitleaks", "*-gitleaks-*", "VV_GITLEAKS_BIN", required=True)
        fake_tok = "NP-PRO-" + "-".join(["DEAD", "BEEF", "CAFE", "BABE", "0001", "0002"])
        with tempfile.TemporaryDirectory() as td:
            repo = Path(td)
            subprocess.run(["git", "init", "-q"], cwd=repo, check=True)
            f = repo / "leak_test.go"
            f.write_text(f'package leak\nconst s = "{fake_tok}"\n', encoding="utf-8")
            subprocess.run(["git", "add", "leak_test.go"], cwd=repo, check=True)
            # Now scrub working tree WITHOUT re-staging (classic hook bypass!).
            f.write_text("package leak\nconst s = \"clean\"\n", encoding="utf-8")

            log = self.mod.TeeLogger()
            with self.assertRaises(RuntimeError) as ctx:
                self.mod.gate2_secrets(repo, "pre-commit", gitleaks, log)
            self.assertNotIn("panic:", log.buf.getvalue())
            self.assertTrue(
                "gitleaks detected" in str(ctx.exception) or "Secret scanner blocked" in str(ctx.exception),
                f"unexpected error: {ctx.exception}",
            )
            # Re-staging the scrubbed file must now PASS cleanly (proves gitleaks TOML compiles cleanly).
            subprocess.run(["git", "add", "leak_test.go"], cwd=repo, check=True)
            clean_log = self.mod.TeeLogger()
            self.mod.gate2_secrets(repo, "pre-commit", gitleaks, clean_log)
            self.assertIn("PASS", clean_log.buf.getvalue())

    def test_desktop_guis_included_in_hygiene_profiles(self):
        self.assertIn("./cmd/aperture", self.mod.REPO_PROFILES["aperture"]["hygiene_pkgs"])
        self.assertIn("./cmd/trace", self.mod.REPO_PROFILES["trace"]["hygiene_pkgs"])
        self.assertIn("./cmd/np-license-api", self.mod.REPO_PROFILES["gongjang-core"]["hygiene_pkgs"])

    def test_non_interactive_pre_push_requires_head_bound_token(self):
        import io
        import unittest.mock
        log = self.mod.TeeLogger()
        old = os.environ.pop("NULLPUNKT_HUMAN_LICENSE_APPROVAL", None)
        try:
            with unittest.mock.patch("sys.stdin", io.StringIO("")):
                # Wrong/stale SHA must fail.
                os.environ["NULLPUNKT_HUMAN_LICENSE_APPROVAL"] = "0000000"
                self.assertFalse(self.mod.check_human_push_approval("abc1234", log))
                # Exact matching HEAD short SHA succeeds.
                os.environ["NULLPUNKT_HUMAN_LICENSE_APPROVAL"] = "abc1234"
                self.assertTrue(self.mod.check_human_push_approval("abc1234", log))
        finally:
            if old is None:
                os.environ.pop("NULLPUNKT_HUMAN_LICENSE_APPROVAL", None)
            else:
                os.environ["NULLPUNKT_HUMAN_LICENSE_APPROVAL"] = old


if __name__ == "__main__":
    unittest.main(verbosity=2)
