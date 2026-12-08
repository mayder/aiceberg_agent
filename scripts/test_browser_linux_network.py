#!/usr/bin/env python3
"""Regression coverage for the installed browser network check."""

import json
import runpy
import unittest
from pathlib import Path
from unittest.mock import patch


checks = runpy.run_path(
    str(Path(__file__).with_name("check-browser-linux-network.py")),
)
check_firewall = checks["verify_installed_ip_firewall"]
check_selinux = checks["verify_browser_selinux_policy"]
GROUP = "/system.slice/aiceberg-browser-probe.service"


class InstalledBrowserFirewallTest(unittest.TestCase):
    def test_verifies_systemd_filters_in_both_output_formats(self):
        for prefix in ("", "cgroup_inet_"):
            with self.subTest(prefix=prefix):
                programs = [{"name": f"sd_fw_{direction}", "attach_type": prefix + direction}
                            for direction in ("ingress", "egress")]
                with patch.object(Path, "read_text", return_value=f"0::{GROUP}\n"), \
                     patch("subprocess.check_output", return_value=json.dumps(programs)) as bpftool:
                    check_firewall(84, GROUP)
                    bpftool.assert_called_once_with(
                        ["bpftool", "-j", "cgroup", "show", f"/sys/fs/cgroup{GROUP}"],
                        text=True, timeout=5,
                    )

    def test_rejects_missing_or_unrelated_filters(self):
        for programs in ([], [{"name": "sd_fw_ingress", "attach_type": "ingress"},
                              {"name": "other_filter", "attach_type": "egress"}]):
            with self.subTest(programs=programs):
                with patch.object(Path, "read_text", return_value=f"0::{GROUP}\n"), \
                     patch("subprocess.check_output", return_value=json.dumps(programs)):
                    with self.assertRaisesRegex(RuntimeError, "filter is absent"):
                        check_firewall(84, GROUP)

    def test_rejects_runner_outside_the_service_cgroup(self):
        with patch.object(Path, "read_text", return_value="0::/system.slice/other.service\n"), \
             patch("subprocess.check_output") as bpftool:
            with self.assertRaisesRegex(RuntimeError, "outside the service cgroup"):
                check_firewall(84, GROUP)
            bpftool.assert_not_called()


class InstalledBrowserSELinuxTest(unittest.TestCase):
    transition = ("type_transition aiceberg_browser_probe_t aiceberg_browser_probe_chromium_t:process "
                  "aiceberg_browser_chromium_t;\n")

    def test_accepts_only_the_separate_enforcing_domain_with_restricted_permissions(self):
        with patch("subprocess.check_output", side_effect=["", "", self.transition, "", "", "", ""]):
            check_selinux()

    def test_rejects_chromium_access_to_the_runner_process(self):
        grant = "allow aiceberg_browser_chromium_t aiceberg_browser_probe_t:process ptrace;\n"
        with patch("subprocess.check_output", side_effect=["", "", self.transition, grant]):
            with self.assertRaisesRegex(RuntimeError, "trace the runner"):
                check_selinux()


if __name__ == "__main__":
    unittest.main()
