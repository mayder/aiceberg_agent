import http.server
import json
import pathlib
import runpy
import socketserver
import tempfile
import threading
import unittest
import urllib.parse


SOURCE = pathlib.Path(__file__).parent / "linux" / "aiceberg-docker-inventory-dpkg.py"
MODULE = runpy.run_path(str(SOURCE))
TARGET = "a" * 64


class FakeDockerHandler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_args):
        pass

    def do_GET(self):
        self.server.requests.append(self.path)
        if self.path.startswith("/containers/json?"):
            data = json.dumps([
                {"Id": TARGET, "State": "running", "Mounts": [], "Labels": {"fixture": "private"}},
                {"Id": "b" * 64, "State": "running", "Mounts": []},
            ]).encode()
        else:
            data = b"fixture-archive"
        self.send_response(200)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


class TestSocketServer(MODULE["ScopedDockerServer"]):
    def get_request(self):
        # The route test also runs on macOS. Production checks SO_PEERCRED.
        return socketserver.UnixStreamServer.get_request(self)


class DockerInventoryTest(unittest.TestCase):
    def test_only_allowlisted_reads_reach_the_docker_socket(self):
        with tempfile.TemporaryDirectory(dir="/tmp", prefix="aiceberg-dpkg-") as root:
            with socketserver.UnixStreamServer(root + "/docker", FakeDockerHandler) as engine:
                with TestSocketServer(root + "/inventory", root + "/docker", TARGET) as proxy:
                    self.exercise_routes(engine, proxy)

    def exercise_routes(self, engine, proxy):
        engine.requests = []
        threads = [threading.Thread(target=server.serve_forever) for server in (engine, proxy)]
        for thread in threads:
            thread.start()
        try:
            q = urllib.parse.urlencode({"all": "0", "filters": json.dumps({"id": [TARGET]})})
            allowed_archive = f"/containers/{TARGET}/archive?path=%2Fvar%2Flib%2Fdpkg%2Fstatus"
            status, body = self.request(proxy, "GET", "/containers/json?" + q)
            self.assertEqual(status, 200)
            self.assertEqual(json.loads(body), [{"Id": TARGET, "State": "running", "Mounts": []}])
            self.assertEqual(self.request(proxy, "GET", allowed_archive), (200, b"fixture-archive"))
            for method, path in [
                ("GET", "/containers/json"),
                ("GET", "/containers/json?" + q.replace(TARGET, "b" * 64)),
                ("GET", allowed_archive.replace(TARGET, "b" * 64)),
                ("GET", f"/containers/{TARGET}/archive?path=/etc/passwd"),
                ("GET", allowed_archive + "&path=/etc/passwd"),
                ("POST", f"/containers/{TARGET}/exec"),
            ]:
                with self.subTest(method=method, path=path):
                    self.assertGreaterEqual(self.request(proxy, method, path)[0], 400)
            # A declared body must be rejected before the proxy reads any of it.
            self.assertEqual(self.request(proxy, "GET", allowed_archive, {"Content-Length": "4"})[0], 403)
            self.assertEqual(len(engine.requests), 2)
        finally:
            proxy.shutdown()
            engine.shutdown()
            for thread in threads:
                thread.join()

    @staticmethod
    def request(proxy, method, path, headers=None):
        connection = MODULE["DockerConnection"](proxy.server_address)
        try:
            connection.request(method, path, headers=headers or {})
            response = connection.getresponse()
            return response.status, response.read()
        finally:
            connection.close()


if __name__ == "__main__":
    unittest.main()
