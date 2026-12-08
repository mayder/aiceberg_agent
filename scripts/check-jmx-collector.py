#!/usr/bin/env python3
"""Check the JMX worker locally or exercise it against an isolated TLS fixture."""

from contextlib import ExitStack, contextmanager
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import select
import shutil
import socket
import stat
import struct
import subprocess
import tempfile


FIXTURE_SECRET = "fixture-jmx-password"
STORE_SECRET = "fixture-store-password"
FIXTURE_DNS_NAME = "jmx-fixture.invalid"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--worker-jar", type=Path, help="Test a JAR and its .sha256 extracted from a verified installer")
    parser.add_argument("--runtime-only", action="store_true", help="Check startup with a JRE and without a JMX target")
    parser.add_argument("--java", type=Path, help="Absolute Java executable used by the HUB in runtime-only mode")
    parser.add_argument("--expected-sha256", help="Digest configured in the HUB, after verifying the installer signature")
    args = parser.parse_args()
    if args.runtime_only and (args.worker_jar is None or args.java is None or not args.java.is_absolute()):
        parser.error("--runtime-only requires --worker-jar and an absolute --java path")
    if args.java is not None and not args.runtime_only:
        parser.error("--java requires --runtime-only")
    if args.runtime_only and not re.fullmatch(r"[0-9a-fA-F]{64}", args.expected_sha256 or ""):
        parser.error("--runtime-only requires --expected-sha256 from the verified installer")
    if args.expected_sha256 is not None and not args.runtime_only:
        parser.error("--expected-sha256 requires --runtime-only")
    source = Path(__file__).resolve().parent.parent
    with tempfile.TemporaryDirectory(prefix="aiceberg-jmx-probe-") as directory:
        root = Path(directory).resolve()
        worker = root / "aiceberg-jmx-probe.jar"
        if args.worker_jar is not None:
            try:
                copy_verified_worker(args.worker_jar, worker, private=args.runtime_only, expected=args.expected_sha256)
            except (OSError, RuntimeError) as error:
                raise SystemExit(f"FAIL: {error}") from None
        else:
            run("bash", source / "scripts/build-jmx-probe.sh", worker)
        if args.runtime_only:
            verify_runtime_startup(args.java, worker)
            print("PASS: verified JMX worker starts with the configured Java and rejects empty input.")
            return
        classes = root / "classes"
        classes.mkdir()
        fixture_source = root / "JmxFixture.java"
        fixture_source.write_text("""
public class JmxFixture {
    public static void main(String[] args) throws Exception {
        System.out.println("ready");
        Thread.sleep(120000);
    }
}
""")
        run(jdk_tool("javac"), "--release", "17", "-d", classes, fixture_source)
        provision_certificates(root)
        (root / "jmxremote.access").write_text("fixture-observer readonly\n")
        password = root / "jmxremote.password"
        password.touch(mode=0o600)
        password.write_text(f"fixture-observer {FIXTURE_SECRET}\n")
        with managed_fixture(root, classes) as (registry_port, server_port):
            verify_fixture(worker, root, registry_port, server_port)
            verify_agent(source, root, worker, registry_port, server_port)
        with managed_fixture(root, classes, advertised_host=FIXTURE_DNS_NAME) as (registry_port, server_port):
            verify_unapproved_hostname(worker, root, registry_port, server_port)
        with managed_fixture(root, classes, "wrong-host.p12") as (registry_port, server_port):
            status, result = request(worker, registry_port, server_port, FIXTURE_SECRET, root / "ca.pem")
            if status == 0 or result != {"status": "fail", "code": "tls_failed"}:
                raise RuntimeError(f"Wrong certificate hostname was accepted: {result}")
        with socket.socket() as silent:
            silent.bind(("127.0.0.1", 0))
            silent.listen(1)
            port = silent.getsockname()[1]
            status, result = request(worker, port, port, FIXTURE_SECRET, root / "ca.pem", budget=1000)
            if status == 0 or result != {"status": "fail", "code": "timeout"}:
                raise RuntimeError(f"Open socket exceeded the JMX probe budget: {result}")
    print("PASS: TLS hostname validation and bounded handshake.")
    print("JDK fixture stopped and removed.", flush=True)


def verify_runtime_startup(java, worker):
    try:
        version = subprocess.run([java, "-version"], capture_output=True, timeout=2, env={}, cwd=worker.parent)
    except (OSError, subprocess.TimeoutExpired):
        raise SystemExit("FAIL: could not verify the configured JMX Java version") from None
    major = re.search(rb'(?m)^(?:openjdk|java) version "([0-9]+)(?:[."+\-])', version.stderr)
    if version.returncode != 0 or not major or int(major.group(1)) < 17:
        raise SystemExit("FAIL: the configured JMX Java must report version 17 or newer")
    try:
        result = subprocess.run(
            [java, "-Xmx32m", "-XX:ActiveProcessorCount=1", "-XX:-UsePerfData", "-jar", worker],
            input=b"", capture_output=True, timeout=5, env={}, cwd=worker.parent,
        )
    except (OSError, subprocess.TimeoutExpired):
        raise SystemExit("FAIL: could not start the verified JMX worker with the configured Java") from None
    if (result.returncode != 1 or result.stderr
            or result.stdout.strip() != b'{"status":"fail","code":"invalid_profile"}'):
        raise SystemExit("FAIL: verified JMX worker did not return the expected startup receipt")


def read_worker_file(path, limit, private=False):
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
    with os.fdopen(os.open(path, flags), "rb") as handle:
        info = os.fstat(handle.fileno())
        if not stat.S_ISREG(info.st_mode) or (private and
                (info.st_uid != os.geteuid() or info.st_mode & 0o077)):
            raise RuntimeError("JMX worker files must be regular; the installed JAR must be private to the HUB user")
        return handle.read(limit + 1)


def copy_verified_worker(source, destination, *, private=False, expected=None):
    sidecar = source.with_name(source.name + ".sha256")
    raw_checksum = read_worker_file(sidecar, 512)
    fields = raw_checksum.split()
    if (len(raw_checksum) > 512 or len(fields) != 2 or not re.fullmatch(rb"[0-9a-f]{64}", fields[0])
            or fields[1] != os.fsencode(source.name)):
        raise RuntimeError("Invalid JMX worker checksum file")
    limit = 256 << 10
    payload = read_worker_file(source, limit, private)
    digest = hashlib.sha256(payload).hexdigest()
    if not 0 < len(payload) <= limit or digest.encode("ascii") != fields[0]:
        raise RuntimeError("JMX worker differs from the installer checksum")
    if expected is not None and digest != expected.lower():
        raise RuntimeError("JMX worker differs from the digest configured in the HUB")
    destination.touch(mode=0o600, exist_ok=False)
    destination.write_bytes(payload)


def reserve_ports():
    with ExitStack() as sockets:
        listeners = [sockets.enter_context(socket.socket()) for _ in range(2)]
        for listener in listeners:
            listener.bind(("127.0.0.1", 0))
        return tuple(listener.getsockname()[1] for listener in listeners)


def jdk_tool(name):
    if java_home := os.environ.get("JAVA_HOME"):
        return str(Path(java_home) / "bin" / name)
    path = shutil.which(name)
    if not path:
        raise RuntimeError(f"{name} is unavailable. Configure JDK 17+ in JAVA_HOME or PATH.")
    return path


def provision_certificates(root):
    run("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
        "-subj", "/CN=JMX fixture root", "-addext", "basicConstraints=critical,CA:TRUE",
        "-keyout", root / "ca.key", "-out", root / "ca.pem")
    run("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
        "-subj", "/CN=Untrusted fixture root", "-addext", "basicConstraints=critical,CA:TRUE",
        "-keyout", root / "other-ca.key", "-out", root / "other-ca.pem")
    issue_certificate(root, "server", "127.0.0.1")
    issue_certificate(root, "wrong-host", "127.0.0.2")


def issue_certificate(root, name, ip):
    run("openssl", "req", "-new", "-newkey", "rsa:2048", "-nodes",
        "-subj", "/CN=" + ip, "-keyout", root / (name + ".key"), "-out", root / (name + ".csr"))
    extension = root / (name + ".ext")
    extension.write_text(f"basicConstraints=critical,CA:FALSE\nsubjectAltName=IP:{ip}\nextendedKeyUsage=serverAuth\n")
    run("openssl", "x509", "-req", "-days", "1", "-in", root / (name + ".csr"), "-extfile", extension,
        "-CA", root / "ca.pem", "-CAkey", root / "ca.key", "-CAcreateserial", "-out", root / (name + ".pem"))
    run("openssl", "pkcs12", "-export", "-in", root / (name + ".pem"), "-inkey", root / (name + ".key"),
        "-certfile", root / "ca.pem", "-passout", "pass:" + STORE_SECRET, "-out", root / (name + ".p12"))


@contextmanager
def managed_fixture(root, classes, keystore="server.p12", advertised_host="127.0.0.1"):
    registry, server = reserve_ports()
    with start_fixture(root, classes, registry, server, keystore, advertised_host) as fixture:
        try:
            wait_ready(fixture)
            yield registry, server
        finally:
            fixture.terminate()
            try:
                fixture.wait(5)
            except subprocess.TimeoutExpired:
                fixture.kill()
                fixture.wait()


def start_fixture(root, classes, registry_port, server_port, keystore, advertised_host):
    return subprocess.Popen([
        jdk_tool("java"), "-Xmx64m", "-cp", classes,
        f"-Dcom.sun.management.jmxremote.port={registry_port}",
        f"-Dcom.sun.management.jmxremote.rmi.port={server_port}",
        "-Dcom.sun.management.jmxremote.host=127.0.0.1",
        f"-Djava.rmi.server.hostname={advertised_host}",
        "-Dcom.sun.management.jmxremote.ssl=true",
        "-Dcom.sun.management.jmxremote.registry.ssl=true",
        "-Dcom.sun.management.jmxremote.authenticate=true",
        f"-Dcom.sun.management.jmxremote.access.file={root / 'jmxremote.access'}",
        f"-Dcom.sun.management.jmxremote.password.file={root / 'jmxremote.password'}",
        f"-Djavax.net.ssl.keyStore={root / keystore}",
        "-Djavax.net.ssl.keyStoreType=PKCS12", f"-Djavax.net.ssl.keyStorePassword={STORE_SECRET}",
        "JmxFixture",
    ], stdout=subprocess.PIPE, stderr=subprocess.PIPE)


def wait_ready(fixture):
    started, _, _ = select.select([fixture.stdout], [], [], 8)
    if not started or fixture.stdout.readline() != b"ready\n":
        details = fixture.stderr.read(3000).decode(errors="replace") if fixture.poll() is not None else ""
        raise RuntimeError("JDK fixture did not start: " + details)


def request(worker, registry, server, secret, ca, host="127.0.0.1", budget=5000):
    def text(value):
        encoded = value.encode()
        return struct.pack(">H", len(encoded)) + encoded

    data = (struct.pack(">I", 0x41494A31) + text(host) + text("127.0.0.1")
            + struct.pack(">HHI", registry, server, budget)
            + text("fixture-observer") + text(secret) + text(ca.read_text()))
    result = subprocess.run(
        [jdk_tool("java"), "-Xmx32m", "-jar", worker],
        input=data, capture_output=True, timeout=8,
    )
    if result.stderr or FIXTURE_SECRET.encode() in result.stdout:
        raise RuntimeError("JMX runner leaked diagnostics or credentials")
    return result.returncode, json.loads(result.stdout)


def verify_fixture(worker, root, registry, server):
    ca = root / "ca.pem"
    status, result = request(worker, registry, server, FIXTURE_SECRET, ca)
    if status != 0 or result["status"] != "ok":
        raise RuntimeError(f"Could not read real JMX metrics: {result}")
    metrics = result["metrics"]
    expected = {"heap_used_bytes", "heap_max_bytes", "uptime_ms", "live_threads", "daemon_threads", "loaded_classes"}
    if set(metrics) != expected or not all(isinstance(value, int) and value >= 0 for value in metrics.values()):
        raise RuntimeError(f"Unexpected JMX metric set: {metrics}")
    for name, port, secret, trust, expected in [
        ("stub port", registry, FIXTURE_SECRET, ca, "endpoint_not_allowed"),
        ("untrusted CA", server, FIXTURE_SECRET, root / "other-ca.pem", "tls_failed"),
        ("password", server, "incorrect-fixture-password", ca, "response_rejected"),
    ]:
        status, result = request(worker, registry, port, secret, trust)
        if status == 0 or result != {"status": "fail", "code": expected}:
            raise RuntimeError(f"JMX {name} should be rejected: {result}")
    print("PASS: six JMX metrics; unapproved RMI port, unknown CA and wrong password refused.", flush=True)


def verify_unapproved_hostname(worker, root, registry, server):
    ca = root / "ca.pem"
    status, result = request(worker, registry, server, FIXTURE_SECRET, ca)
    if status == 0 or result != {"status": "fail", "code": "endpoint_not_allowed"}:
        raise RuntimeError(f"JMX registry advertised an unapproved hostname: {result}")
    status, result = request(worker, registry, server, FIXTURE_SECRET, ca, host=FIXTURE_DNS_NAME)
    if status == 0 or result != {"status": "fail", "code": "invalid_profile"}:
        raise RuntimeError(f"JMX DNS profile unexpectedly accepted a loopback IP: {result}")
    print("PASS: unapproved stub hostname and DNS alias for loopback refused.", flush=True)


def verify_agent(source, root, worker, registry, server):
    profiles = root / "profiles.json"
    profiles.touch(mode=0o600)
    profiles.write_text(json.dumps({"profiles": [{
        "reference": "jmx_probe_profile:22", "client_id": 3, "asset_id": 52, "check_id": 72, "endpoint_id": 17,
        "host": "127.0.0.1", "ip": "127.0.0.1", "registry_port": registry, "server_port": server,
        "user": "fixture-observer", "password": FIXTURE_SECRET, "ca_pem": (root / "ca.pem").read_text(),
    }]}))
    env = os.environ | {
        "AICEBERG_JMX_JAVA": jdk_tool("java"),
        "AICEBERG_JMX_WORKER_JAR": str(worker),
        "AICEBERG_JMX_WORKER_SHA256": hashlib.sha256(worker.read_bytes()).hexdigest(),
        "AICEBERG_JMX_PROBE_PROFILES_FILE": str(profiles),
        "AICEBERG_JMX_PROBE_FIXTURE_ADDRESS": f"127.0.0.1:{registry}",
    }
    test_binary = env.get("AICEBERG_JMX_GO_TEST_BINARY")
    if test_binary:
        command = [str(Path(test_binary).resolve()), "-test.run=^TestJMXProbe", "-test.count=1", "-test.v"]
    else:
        command = ["go", "test", "-race", "./internal/platform/agentless", "./internal/domain/usecase",
                   "-run", "^TestJMXProbe", "-count=1", "-v"]
    subprocess.run(command, cwd=source, env=env, check=True, timeout=45)


def run(*command):
    process = subprocess.run(command, capture_output=True, timeout=20)
    if process.returncode != 0:
        raise RuntimeError(f"{command[0]} failed: {process.stderr.decode(errors='replace')[-1200:]}")


if __name__ == "__main__":
    main()
