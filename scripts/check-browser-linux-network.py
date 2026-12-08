#!/usr/bin/env python3
"""Check the browser unit and qualify its IP rules against local HTTP fixtures."""

import argparse
import ipaddress
import json
import socket
import subprocess
import sys
import threading
from contextlib import ExitStack, contextmanager
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path


BROWSER_UNIT = "aiceberg-browser-probe.service"
BROWSER_EXECUTABLE = Path("/usr/local/bin/aiceberg-browser-probe")
BROWSER_SELINUX_DOMAIN = "aiceberg_browser_probe_t"
CHROMIUM_SELINUX_DOMAIN = "aiceberg_browser_chromium_t"
CHROMIUM_EXEC_TYPE = "aiceberg_browser_probe_chromium_t"
SELINUX_FS = Path("/sys/fs/selinux")
CGROUP_FS = Path("/sys/fs/cgroup")


class FixturePage(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"browser-network-fixture")

    def log_message(self, *_args):
        pass


class IPv6Fixture(HTTPServer):
    address_family = socket.AF_INET6


@contextmanager
def fixture(host):
    server_type = IPv6Fixture if host.version == 6 else HTTPServer
    address = f"[{host}]" if host.version == 6 else str(host)
    with server_type((str(host), 0), FixturePage) as server:
        thread = threading.Thread(target=server.serve_forever)
        thread.start()
        try:
            yield f"http://{address}:{server.server_port}/"
        finally:
            server.shutdown()
            thread.join()


def unit_assignments(unit_text):
    section = ""
    for raw in unit_text.splitlines():
        line = raw.strip()
        if not line or line.startswith(("#", ";")):
            continue
        if line.endswith("\\"):
            raise RuntimeError("unsupported line continuation in the browser unit")
        if line.startswith("[") and line.endswith("]"):
            section = line
            continue
        name, marker, value = line.partition("=")
        if marker:
            yield section, name.strip(), value.strip()


def browser_network_policy(assignments, approved=None):
    expected = {"IPAddressDeny": "any", "IPAddressAllow": "localhost"}
    rules = {}
    allow = []
    for section, name, value in assignments:
        if name in expected:
            if section != "[Service]" or not value:
                raise RuntimeError(f"unexpected assignment of {name} in the browser unit")
            if approved is not None and name == "IPAddressAllow":
                allow.extend(value.split())
                continue
            if name in rules:
                raise RuntimeError(f"unexpected assignment of {name} in the browser unit")
            rules[name] = value
    if approved is not None:
        verify_allowed_hosts(rules, allow, approved)
        return None
    if rules != expected:
        raise RuntimeError("unexpected default IP policy in the browser unit")
    return rules


def verify_service_confinement(assignments):
    expected = {
        "User": ["aiceberg_browser"],
        "Group": ["aiceberg_browser"],
        "UMask": ["0077"],
        "RuntimeDirectory": ["aiceberg-browser-probe"],
        "RuntimeDirectoryMode": ["0750"],
        "StateDirectory": ["aiceberg-browser-probe"],
        "StateDirectoryMode": ["0700"],
        "TasksMax": ["384"],
        "CPUQuota": ["100%"],
        "MemoryMax": ["1536M"],
        "PrivateTmp": ["true"],
        "ProtectSystem": ["strict"],
        "ProtectHome": ["true"],
        "ReadOnlyPaths": ["/var/lib/aiceberg-browser-probe/recipes"],
        "ExecStart": [
            f"{BROWSER_EXECUTABLE} -socket /run/aiceberg-browser-probe/runner.sock "
            "-recipes /var/lib/aiceberg-browser-probe/recipes -chromium ${AICEBERG_BROWSER_CHROMIUM} -jitless",
        ],
        "EnvironmentFile": ["-/etc/aiceberg/browser-probe.env"],
        "Environment": [
            "AICEBERG_BROWSER_CHROMIUM=/usr/bin/chromium",
        ],
        "UnsetEnvironment": [],
    }
    actual = {name: [] for name in expected}
    for section, name, value in assignments:
        if name in actual:
            if section != "[Service]":
                raise RuntimeError(f"unexpected section for {name} in the browser unit")
            actual[name].append(value)
    for name, values in expected.items():
        if actual[name] != values:
            raise RuntimeError(f"unexpected {name} in the browser unit")


def verify_allowed_hosts(rules, allow, approved):
    loopbacks = {ipaddress.ip_network("127.0.0.0/8"), ipaddress.ip_network("::1/128")}
    expected = loopbacks | {ipaddress.ip_network(str(host)) for host in approved}
    actual = set()
    try:
        for value in allow:
            actual.update(loopbacks if value == "localhost" else {ipaddress.ip_network(value)})
    except ValueError:
        raise RuntimeError("browser unit uses an invalid or unsupported IP allow rule") from None
    if rules != {"IPAddressDeny": "any"} or actual != expected:
        raise RuntimeError("browser unit IP policy differs from the approved addresses")


def probe(url, policy=None):
    curl = ["curl", "--noproxy", "*", "--max-time", "2", "--fail", "--silent", "--show-error", url]
    command = curl
    if policy is not None:
        command = [
            "systemd-run", "--quiet", "--wait", "--collect", "--pipe",
            "--property=DynamicUser=yes",
            *(f"--property={name}={value}" for name, value in policy.items()),
            *curl,
        ]
    return subprocess.run(command, check=False, capture_output=True, timeout=10)


def require_blocked(url, policy):
    blocked = probe(url, policy)
    if blocked.returncode not in (1, 7, 28) or b"curl:" not in blocked.stderr:
        raise RuntimeError("the unit policy did not block the unlisted connection")


def verify_policy(host, unit_path, unlisted):
    policy = browser_network_policy(unit_assignments(unit_path.read_text()))
    local = ipaddress.ip_address("::1" if host.version == 6 else "127.0.0.1")
    with ExitStack() as fixtures:
        loopback = fixtures.enter_context(fixture(local))
        destination = fixtures.enter_context(fixture(host))
        excluded = fixtures.enter_context(fixture(unlisted)) if unlisted else None
        if probe(destination).returncode != 0:
            raise RuntimeError("the non-loopback fixture is unreachable before applying the policy")
        if excluded and probe(excluded).returncode != 0:
            raise RuntimeError("the unlisted fixture is unreachable before applying the policy")
        if probe(loopback, policy).returncode != 0:
            raise RuntimeError("the default policy blocked the loopback fixture")
        require_blocked(destination, policy)
        # systemd-run parses CIDRs in lists, and handles "localhost" as a
        # shorthand only when it is the entire property value.
        allowed = {**policy, "IPAddressAllow": f"127.0.0.0/8 ::1/128 {host}/{host.max_prefixlen}"}
        for url in (destination, loopback):
            result = probe(url, allowed)
            if result.returncode != 0:
                raise RuntimeError("the amended policy blocked an approved address")
        if excluded:
            require_blocked(excluded, allowed)


def verify_installed_unit(approved):
    unit_text = subprocess.check_output(["systemctl", "cat", "--no-pager", BROWSER_UNIT], text=True, timeout=5)
    assignments = list(unit_assignments(unit_text))
    verify_service_confinement(assignments)
    browser_network_policy(assignments, approved)
    pid, group = installed_runner_state(approved)
    executable = Path(f"/proc/{pid}/exe")
    verify_runner_executable(executable)
    if (SELINUX_FS / "enforce").read_text().strip() != "1":
        raise RuntimeError("SELinux is not enforcing")
    label = Path(f"/proc/{pid}/attr/current").read_text().strip("\x00\n")
    fields = label.split(":", 3)
    if len(fields) != 4 or fields[2] != BROWSER_SELINUX_DOMAIN:
        raise RuntimeError("browser runner is outside its dedicated SELinux domain")
    verify_browser_selinux_policy()
    verify_installed_ip_firewall(pid, group)
    if installed_runner_state(approved) != (pid, group) or (SELINUX_FS / "enforce").read_text().strip() != "1":
        raise RuntimeError("browser service or SELinux mode changed during verification")
    verify_runner_executable(executable)


def verify_runner_executable(running):
    if not running.samefile(BROWSER_EXECUTABLE):
        raise RuntimeError("running browser executable differs from the installed executable")


def verify_browser_selinux_policy():
    policy = str(SELINUX_FS / "policy")
    for domain in (BROWSER_SELINUX_DOMAIN, CHROMIUM_SELINUX_DOMAIN):
        permissive = subprocess.check_output(
            ["seinfo", "--flat", f"--permissive={domain}", policy], text=True, timeout=10,
        )
        if permissive.strip():
            raise RuntimeError(f"the installed SELinux domain {domain} is permissive")

    transition = subprocess.check_output(
        ["sesearch", "--type_trans", "-s", BROWSER_SELINUX_DOMAIN, "-t", CHROMIUM_EXEC_TYPE,
         "-c", "process", policy], text=True, timeout=10,
    )
    expected = f"type_transition {BROWSER_SELINUX_DOMAIN} {CHROMIUM_EXEC_TYPE}:process {CHROMIUM_SELINUX_DOMAIN};"
    if expected not in transition.splitlines():
        raise RuntimeError("Chromium does not transition into its dedicated SELinux domain")

    forbidden = (
        (CHROMIUM_SELINUX_DOMAIN, ["-t", BROWSER_SELINUX_DOMAIN, "-c", "process", "-p", "ptrace"], "trace the runner"),
        (CHROMIUM_SELINUX_DOMAIN, ["-c", "tcp_socket", "-p", "name_connect"], "initiate a TCP connection"),
        (CHROMIUM_SELINUX_DOMAIN, ["-t", "aiceberg_browser_probe_recipe_t", "-c", "file", "-p", "read"], "read recipes"),
        (BROWSER_SELINUX_DOMAIN, ["-t", BROWSER_SELINUX_DOMAIN, "-c", "cap_userns", "-p", "sys_admin"],
         "administer its user namespace"),
    )
    for domain, selector, action in forbidden:
        grants = subprocess.check_output(
            ["sesearch", "-A", "-s", domain, *selector, policy], text=True, timeout=10,
        )
        if grants.strip():
            raise RuntimeError(f"the installed SELinux domain {domain} can {action}")


def verify_installed_ip_firewall(pid, group):
    if not group.startswith("/") or ".." in Path(group).parts or Path(group).name != BROWSER_UNIT:
        raise RuntimeError("browser unit did not report a valid service cgroup")
    if f"0::{group}" not in Path(f"/proc/{pid}/cgroup").read_text().splitlines():
        raise RuntimeError("running browser process is outside the service cgroup")
    output = subprocess.check_output(
        ["bpftool", "-j", "cgroup", "show", str(CGROUP_FS / group.lstrip("/"))],
        text=True, timeout=5,
    )
    try:
        programs = json.loads(output)
    except ValueError:
        raise RuntimeError("could not inspect browser cgroup network filters") from None
    if not isinstance(programs, list) or not all(isinstance(program, dict) for program in programs):
        raise RuntimeError("could not inspect browser cgroup network filters")
    for direction in ("ingress", "egress"):
        accepted_types = (direction, f"cgroup_inet_{direction}")
        if not any(program.get("attach_type") in accepted_types and program.get("name") == f"sd_fw_{direction}"
                   for program in programs):
            raise RuntimeError(f"systemd browser {direction} filter is absent from its cgroup")


def installed_runner_state(approved):
    output = subprocess.check_output(
        ["systemctl", "show", "-p", "ActiveState", "-p", "NeedDaemonReload", "-p", "MainPID",
         "-p", "ControlGroup", "-p", "IPAddressAllow", "-p", "IPAddressDeny", BROWSER_UNIT],
        text=True, timeout=5,
    )
    state = dict(line.split("=", 1) for line in output.splitlines() if "=" in line)
    pid = state.get("MainPID", "")
    if state.get("ActiveState") != "active" or state.get("NeedDaemonReload") != "no" or not pid.isdecimal() or int(pid) < 2:
        raise RuntimeError("browser unit is inactive, has no runner PID, or has unloaded configuration changes")
    deny = state.get("IPAddressDeny", "").split()
    if deny != ["any"] and set(deny) != {"0.0.0.0/0", "::/0"}:
        raise RuntimeError("loaded browser unit does not deny by default for IPv4 and IPv6")
    verify_allowed_hosts({"IPAddressDeny": "any"}, state.get("IPAddressAllow", "").split(), approved)
    return int(pid), state.get("ControlGroup", "")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--fixture-ip", type=ipaddress.ip_address)
    mode.add_argument("--check-unit-only", action="store_true", help="check the unit without starting services")
    mode.add_argument("--check-installed", action="store_true", help="check the running browser unit and its enforcing domain")
    parser.add_argument("--unlisted-ip", type=ipaddress.ip_address,
                        help="second lab address that must remain blocked after approval of --fixture-ip")
    parser.add_argument("--allow-ip", action="append", type=ipaddress.ip_address,
                        help="approved destination for a unit check, repeat for each IP in its drop-ins")
    parser.add_argument(
        "--service", type=Path, help="unit file for --check-unit-only or --fixture-ip",
    )
    args = parser.parse_args()
    if args.unlisted_ip and (not args.fixture_ip or args.unlisted_ip == args.fixture_ip or
                             args.unlisted_ip.version != args.fixture_ip.version):
        parser.error("--unlisted-ip requires a distinct --fixture-ip of the same IP family")
    if args.allow_ip and args.fixture_ip:
        parser.error("--allow-ip requires --check-unit-only or --check-installed")
    if args.allow_ip and any(host.is_unspecified or host.is_multicast or getattr(host, "scope_id", None)
                             for host in args.allow_ip):
        parser.error("--allow-ip requires a concrete unicast address")
    if args.check_installed:
        if args.service is not None:
            parser.error("--check-installed reads the unit from systemd")
        verify_installed_unit(args.allow_ip)
        print("Running browser unit: executable, approved IP configuration, attached systemd IP filters and enforcing SELinux domain verified")
        return
    service = args.service or Path(__file__).parent / "linux" / BROWSER_UNIT
    if args.check_unit_only:
        assignments = list(unit_assignments(service.read_text()))
        verify_service_confinement(assignments)
        browser_network_policy(assignments, args.allow_ip)
        print("Linux browser unit file: service user, directories, resource limits and environment declarations verified")
        print("Linux browser unit file: approved IP rules verified" if args.allow_ip
              else "Linux browser unit file: loopback-only default rules verified")
        return
    host = args.fixture_ip
    for address in (host, args.unlisted_ip):
        if address and (address.is_loopback or not address.is_private or address.is_link_local or
                        address.is_unspecified or address.is_multicast or getattr(address, "scope_id", None)):
            parser.error("fixture addresses must be assigned to the private Linux lab, outside loopback")
    verify_policy(host, service, args.unlisted_ip)
    print(f"Linux browser unit IPv{host.version}: loopback allowed, unlisted IP blocked, approved host allowed")
    if args.unlisted_ip:
        print("Linux browser unit: second reachable fixture remains blocked after allowing the approved host")


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, OSError, subprocess.SubprocessError) as error:
        print(error, file=sys.stderr)
        sys.exit(1)
