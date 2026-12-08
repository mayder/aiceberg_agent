#!/usr/bin/env python3
"""Exercise Linux update restart and rollback without touching services."""

import hashlib
import io
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parent / "linux/aiceberg-agent-apply-update.sh"


class LinuxUpdaterTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="aiceberg-linux-updater-test-")
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.target = self.root / "aiceberg_agent"
        self.calls = self.root / "calls"
        self.pidfile = self.root / "agent.pid"
        self.archive = self.root / "candidate.tar.gz"
        self.env = dict(os.environ, AICEBERG_UPDATE_BIN_DST=str(self.target),
                        AICEBERG_AGENT_PID_FILE=str(self.pidfile),
                        AICEBERG_AGENT_STDOUT_LOG=str(self.root / "stdout.log"),
                        AICEBERG_UPDATE_FILE=str(self.archive), TMPDIR=str(self.root),
                        RECORDED_RESTARTS=str(self.calls))

    def shell(self, command):
        return subprocess.run(["/bin/bash", "-c", 'source "$1"\n' + command, "fixture", SCRIPT],
                              env=self.env, text=True, capture_output=True, timeout=10)

    def test_supplied_checksum_must_be_valid_and_match_package(self):
        contents = b"candidate-package"
        self.archive.write_bytes(contents)
        digest = hashlib.sha256(contents).hexdigest()
        for supplied, expected, diagnostic in (
            ("", 0, ""),
            (digest, 0, ""),
            ("SHA256:" + digest.upper(), 0, ""),
            ("invalid-fixture-digest", 1, "formato inválido"),
            ("0" * 64, 1, "não corresponde"),
        ):
            with self.subTest(digest=supplied):
                self.env["AICEBERG_UPDATE_SHA256"] = supplied
                result = self.shell("verify_update_digest")
                self.assertEqual(expected, result.returncode, result.stderr)
                self.assertIn(diagnostic, result.stdout)
                if supplied == "invalid-fixture-digest":
                    self.assertNotIn(supplied, result.stdout)

    def test_failed_custom_restart_rolls_back_using_only_configured_command(self):
        self.target.write_text("old-binary")
        worker = self.root / "aiceberg-jmx-probe.jar"
        worker.write_bytes(b"previous-verified-worker")
        with tarfile.open(self.archive, "w:gz") as package:
            for name, contents in (("aiceberg_agent", b"new-binary"),
                                   (worker.name, b"candidate-worker")):
                member = tarfile.TarInfo(f"aiceberg-agent-linux-amd64/{name}")
                member.size = len(contents)
                package.addfile(member, io.BytesIO(contents))
        self.env["TEST_TARGET"] = str(self.target)
        self.env["AICEBERG_UPDATE_RESTART_COMMAND"] = (
            'value=$(cat "$TEST_TARGET"); printf "%s\\n" "$value" >>"$RECORDED_RESTARTS"; '
            '[ "$value" = old-binary ]'
        )
        result = self.shell('''
wait_agent_running() { return 0; }
systemctl() { echo systemctl >>"$RECORDED_RESTARTS"; }
service() { echo service >>"$RECORDED_RESTARTS"; }
restart_manual() { echo manual >>"$RECORDED_RESTARTS"; }
apply_update
''')
        self.assertEqual(1, result.returncode, result.stderr)
        self.assertEqual("old-binary", self.target.read_text())
        self.assertEqual(b"previous-verified-worker", worker.read_bytes())
        self.assertEqual(["new-binary", "old-binary"], self.calls.read_text().splitlines())
        self.assertIn("rollback confirmado", result.stdout)

    @unittest.skipUnless(sys.platform.startswith("linux"), "requires Linux /proc")
    def test_previous_process_is_not_ready_after_atomic_replacement(self):
        sleep = shutil.which("sleep")
        self.assertIsNotNone(sleep)
        shutil.copy2(sleep, self.target)
        previous = subprocess.Popen([self.target, "30"])
        self.addCleanup(self.stop, previous)
        self.pidfile.write_text(str(previous.pid))
        self.assertEqual(0, self.shell("known_agent_running").returncode)

        replacement = self.root / "replacement"
        shutil.copy2(sleep, replacement)
        replacement.replace(self.target)
        self.assertEqual(1, self.shell("known_agent_running").returncode)
        self.assertEqual(0, self.shell(f'is_manual_agent {previous.pid} "$BIN_DST"').returncode)

        current = subprocess.Popen([self.target, "30"])
        self.addCleanup(self.stop, current)
        self.pidfile.write_text(str(current.pid))
        self.assertEqual(0, self.shell("known_agent_running").returncode)

    @unittest.skipUnless(sys.platform.startswith("linux"), "requires Linux /proc")
    def test_manual_restart_ignores_unrelated_pid(self):
        sleep = shutil.which("sleep")
        self.assertIsNotNone(sleep)
        shutil.copy2(sleep, self.target)
        other_process = subprocess.Popen([sleep, "30"])
        self.addCleanup(self.stop, other_process)
        self.pidfile.write_text(str(other_process.pid))

        result = self.shell('''
wait_agent_running() { return 0; }
nohup() { :; }
kill() {
  if [[ "$1" == -0 ]]; then builtin kill "$@"; return; fi
  printf '%s\\n' "$*" >>"$RECORDED_RESTARTS"
}
sleep() { :; }
restart_manual
''')
        self.assertEqual(0, result.returncode, result.stderr)
        self.assertIsNone(other_process.poll())
        self.assertFalse(self.calls.exists(), "restart signaled an unrelated process")

    @staticmethod
    def stop(process):
        process.terminate()
        process.wait(timeout=5)


if __name__ == "__main__":
    unittest.main()
