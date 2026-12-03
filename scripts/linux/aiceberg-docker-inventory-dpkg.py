#!/usr/bin/python3
"""Read-only package metadata socket for an explicitly selected Docker task."""
import grp
import pwd
import struct
import http.client
import http.server
import json
import os
import re
import socket
import socketserver
import sys
import urllib.parse

PACKAGE_PATH = "/var/lib/dpkg/status"
LIST_PATH = "/containers/json"
BODY_LIMIT = (4 << 20) + 8192


class DockerConnection(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(3)
        self.sock.connect(self.host)


class ScopedDockerServer(socketserver.UnixStreamServer):
    def __init__(self, path, backend, target):
        self.backend = backend
        self.target = target
        self.archive_path = f"/containers/{target}/archive"
        self.filter = {"id": [target]}
        super().__init__(path, ScopedDockerHandler)

    def get_request(self):
        client, address = super().get_request()
        client.settimeout(3)
        _, uid, _ = struct.unpack('3i', client.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, struct.calcsize('3i')))
        if uid != pwd.getpwnam('aiceberg_agent').pw_uid:
            client.close()
            raise PermissionError('unexpected inventory socket peer')
        return client, address


class ScopedDockerHandler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_args):
        pass

    def do_GET(self):
        try:
            url = urllib.parse.urlsplit(self.path)
            if url.scheme or url.netloc or url.fragment or self.headers.get("Transfer-Encoding"):
                raise ValueError("invalid request")
            if self.headers.get("Content-Length", "0") != "0":
                raise ValueError("body prohibited")
            query = urllib.parse.parse_qs(url.query, strict_parsing=True, max_num_fields=2)
            if url.path == LIST_PATH and set(query) == {"all", "filters"} and query["all"] == ["0"]:
                if len(query["filters"]) != 1 or json.loads(query["filters"][0]) != self.server.filter:
                    raise ValueError("unexpected container filter")
                self.forward(LIST_PATH, {"all": "0", "filters": json.dumps(self.server.filter)}, True)
            elif url.path == self.server.archive_path and query == {"path": [PACKAGE_PATH]}:
                self.forward(self.server.archive_path, {"path": PACKAGE_PATH}, False)
            else:
                raise ValueError("operation prohibited")
        except (TypeError, ValueError, RecursionError):
            self.send_error(403)

    def forward(self, path, query, listing):
        engine = DockerConnection(self.server.backend)
        try:
            engine.request("GET", path + "?" + urllib.parse.urlencode(query), headers={"Host": "docker"})
            upstream = engine.getresponse()
            if upstream.status != 200:
                print(f"docker metadata unavailable: HTTP {upstream.status}", file=sys.stderr, flush=True)
                self.send_error(404 if upstream.status == 404 else 502)
                return
            data = upstream.read(BODY_LIMIT + 1)
            if len(data) > BODY_LIMIT:
                self.send_error(413)
                return
            if listing:
                rows = json.loads(data)
                if not isinstance(rows, list):
                    raise ValueError("malformed Docker response")
                data = json.dumps([
                    {"Id": row["Id"], "State": row["State"], "Mounts": [
                        {"Destination": entry["Destination"]} for entry in row.get("Mounts", [])
                    ]}
                    for row in rows if row.get("Id") == self.server.target
                ]).encode()
            self.send_response(200)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
        except (OSError, http.client.HTTPException, TypeError, ValueError, KeyError, AttributeError) as error:
            print(f"docker metadata unavailable: {type(error).__name__}", file=sys.stderr, flush=True)
            self.send_error(502)
        finally:
            engine.close()


def main():
    path, backend, target, group = sys.argv[1:]
    if not re.fullmatch(r"[a-f0-9]{64}", target):
        raise SystemExit("invalid immutable container identity")
    os.umask(0o117)
    with ScopedDockerServer(path, backend, target) as proxy:
        os.chown(path, -1, grp.getgrnam(group).gr_gid)
        os.chmod(path, 0o660)
        proxy.serve_forever()


if __name__ == "__main__":
    main()
