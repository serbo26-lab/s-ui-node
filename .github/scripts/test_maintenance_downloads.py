import hashlib
import http.server
import os
import ssl
import subprocess
import tempfile
import threading
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]
BODY = b"verified release fixture"


def shell_function(name, script="install.sh"):
    source = (ROOT / script).read_text()
    return name + "() {" + source.split(name + "() {", 1)[1].split("\n}\n", 1)[0] + "\n}\n"


class ReleaseHandler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        self.server.hits += 1
        body = b""
        if self.path in ("/redirect", "/downgrade", "/foreign", "/redirect-installer"):
            target = self.server.secure_url
            if self.path == "/foreign":
                target = target.replace("127.0.0.1", "localhost")
            elif self.path == "/downgrade":
                target = self.server.insecure_url
            self.send_response(302)
            self.send_header("Location", target + ("/installer" if self.path == "/redirect-installer" else "/payload"))
        else:
            status = {"/missing": 404, "/denied": 403}.get(self.path, 200)
            self.send_response(status)
            if self.path == "/payload":
                body = BODY
            elif self.path == "/installer":
                body = b'printf %s "$1" > "$MARKER"\n'
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if body:
            self.wfile.write(body)


class MaintenanceDownloadTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temporary = tempfile.TemporaryDirectory()
        cls.folder = Path(cls.temporary.name)
        cls.certificate = cls.folder / "certificate.pem"
        subprocess.run([
            "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
            "-subj", "/CN=localhost", "-addext", "subjectAltName=IP:127.0.0.1,DNS:localhost",
            "-keyout", str(cls.folder / "key.pem"), "-out", str(cls.certificate),
        ], check=True, capture_output=True, timeout=20)
        cls.http = http.server.ThreadingHTTPServer(("127.0.0.1", 0), ReleaseHandler)
        cls.https = http.server.ThreadingHTTPServer(("127.0.0.1", 0), ReleaseHandler)
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(cls.certificate, cls.folder / "key.pem")
        cls.https.socket = context.wrap_socket(cls.https.socket, server_side=True)
        cls.secure = "https://127.0.0.1:" + str(cls.https.server_port)
        cls.insecure = "http://127.0.0.1:" + str(cls.http.server_port)
        cls.threads = []
        for server in (cls.http, cls.https):
            server.hits = 0
            server.secure_url = cls.secure
            server.insecure_url = cls.insecure
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            cls.threads.append(thread)

    @classmethod
    def tearDownClass(cls):
        for server in (cls.http, cls.https):
            server.shutdown()
            server.server_close()
        for thread in cls.threads:
            thread.join(timeout=3)
        cls.temporary.cleanup()

    def run_function(self, name, *args, trusted=True):
        env = {**os.environ, "NO_PROXY": "127.0.0.1,localhost", "CURL_CA_BUNDLE": str(self.certificate)}
        if not trusted:
            env.pop("CURL_CA_BUNDLE")
        script = "readonly SUI_HTTPS_PROTOCOLS='=https'\nt() { printf '%s' \"$1\"; }\n"
        if name == "fetch_sums":
            script += shell_function("fetch")
        script += shell_function(name) + name + ' "$@"'
        return subprocess.run(["bash", "-c", script, "fixture", *map(str, args)],
                              env=env, capture_output=True, timeout=15)

    def test_https_payload_and_redirect(self):
        for path in ("/payload", "/redirect"):
            with self.subTest(path=path):
                target = self.folder / "download"
                result = self.run_function("fetch", self.secure + path, target)
                self.assertEqual(result.returncode, 0, result.stderr.decode())
                self.assertEqual(target.read_bytes(), BODY)

    def test_http_and_downgrade_are_rejected_before_http_request(self):
        before = self.http.hits
        for url in (self.insecure + "/payload", self.secure + "/downgrade"):
            with self.subTest(url=url):
                result = self.run_function("fetch", url, self.folder / "blocked")
                self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.http.hits, before)

    def test_foreign_https_redirect_rejected_before_fetching_payload(self):
        for name in ("fetch", "fetch_sums"):
            with self.subTest(name=name):
                before = self.https.hits
                result = self.run_function(name, self.secure + "/foreign", self.folder / "blocked")
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(self.https.hits, before + 1)

    def test_release_asset_redirects_remain_usable(self):
        # The second request terminates in this stub and never leaves the test.
        script = """
        readonly SUI_HTTPS_PROTOCOLS='=https'
        curl() {
            case "${!#}" in
                https://github.com/*) printf '302 %s' "$target" ;;
                "$target") printf '200 ' ;;
                *) return 1 ;;
            esac
        }
        """ + shell_function("fetch") + 'fetch https://github.com/owner/project/releases/download/v1/data "$1"'
        for target, accepted in (
            ("https://release-assets.githubusercontent.com/assets/item?sig=example", True),
            ("https://objects.githubusercontent.com/item", True),
            ("https://github-releases.githubusercontent.com/item", True),
            ("https://github.com/different/project/releases/download/v1/item", False),
            ("https://release-assets.githubusercontent.com.example.org/item", False),
            ("https://example.org/item", False),
        ):
            with self.subTest(target=target):
                result = subprocess.run(["bash", "-c", script, "fixture", str(self.folder / "fixture")],
                                        env={**os.environ, "target": target}, capture_output=True, timeout=5)
                self.assertEqual(result.returncode == 0, accepted)

    def test_untrusted_certificate_is_rejected(self):
        result = self.run_function("fetch", self.secure + "/payload", self.folder / "untrusted", trusted=False)
        self.assertNotEqual(result.returncode, 0)

    def test_manifest_status_contract_is_preserved(self):
        for path, code in (("/payload", 0), ("/missing", 1), ("/denied", 1), ("/downgrade", 1)):
            with self.subTest(path=path):
                result = self.run_function("fetch_sums", self.secure + path, self.folder / "sums")
                self.assertEqual(result.returncode, code)

    def test_checksum_accepts_only_matching_manifest(self):
        archive = self.folder / "fixture.tar.gz"
        archive.write_bytes(BODY)
        manifest = self.folder / "SHA256SUMS"
        for digest, code in ((hashlib.sha256(BODY).hexdigest(), 0), ("0" * 64, 1)):
            manifest.write_text(digest + "  " + archive.name + "\n")
            self.assertEqual(self.run_function("verify_checksum", archive, manifest).returncode, code)
        manifest.write_text(hashlib.sha256(BODY).hexdigest() + "  other.tar.gz\n")
        self.assertEqual(self.run_function("verify_checksum", archive, manifest).returncode, 1)

    def test_latest_release_tag(self):
        for script in ("s-ui.sh", "install.sh"):
            function = shell_function("latest_tag", script)
            for response, code, expected in (
                ('{"tag_name":"v1.6.11","html_url":"x","prerelease":false}', 0, "v1.6.11"),
                ('{\n  "tag_name" : \n"1.6.11"\n}', 0, "1.6.11"),
                ('{"tag_name":"v1.6.11","prerelease":true}', 0, ""),
                ('{"draft" : true, "tag_name":"v1.6.11"}', 0, ""),
                ('{"tag_name":"v1.6.11","tag_name":"v1.6.12"}', 0, ""),
                ('{"other":"v1.6.11"}', 0, ""),
                ('{"tag_name":"../main"}', 0, ""),
                ('{"tag_name":"v1.6.11"}', 22, ""),
            ):
                with self.subTest(script=script, response=response, code=code):
                    command = 'curl() { echo "$payload"; return "$status"; }\n' + function + "latest_tag"
                    result = subprocess.run(
                        ["bash", "-c", command], env={**os.environ, "payload": response, "status": str(code)},
                        capture_output=True, timeout=5,
                    )
                    self.assertEqual(result.returncode == 0, bool(expected))
                    self.assertEqual(result.stdout.decode().strip(), expected)

    def test_menu_runs_only_a_direct_successful_installer_response(self):
        source = shell_function("run_installer", "s-ui.sh")
        url = "https://raw.githubusercontent.com/serbo26-lab/s-ui-node/${tag}/install.sh"
        self.assertIn(url, source)
        for path, accepted in (("/installer", True), ("/redirect-installer", False), ("/missing", False)):
            with self.subTest(path=path):
                marker = self.folder / ("ran-" + path[1:])
                script = "readonly SUI_HTTPS_PROTOCOLS='=https'\nLOGE() { :; }\n"
                script += source.replace(url, self.secure + path) + "run_installer v1.6.11"
                env = {**os.environ, "NO_PROXY": "127.0.0.1", "CURL_CA_BUNDLE": str(self.certificate),
                       "TMPDIR": str(self.folder), "MARKER": str(marker)}
                result = subprocess.run(["bash", "-c", script], env=env, capture_output=True, timeout=15)
                self.assertEqual(result.returncode == 0, accepted)
                self.assertEqual(marker.exists(), accepted)
                if accepted:
                    self.assertEqual(marker.read_text(), "v1.6.11")

    def test_invalid_manual_tag_does_not_download(self):
        command = "LOGE() { :; }\ncurl() { echo fetch; }\n" + shell_function("run_installer", "s-ui.sh")
        result = subprocess.run(["bash", "-c", command + "run_installer ../main"],
                                capture_output=True, timeout=5)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(result.stdout, b"")

    def test_panel_version_is_separate_from_core_version(self):
        cases = [
            ("S-UI Panel\t 1.6.10\nSing-Box\t v1.14.7\n", "1.6.10"),
            ("S-UI Panel 1.6.1\nSing-Box v1.6.10\n", "1.6.1"),
            ("Sing-Box v1.6.10\n", ""),
        ]
        for output, expected in cases:
            with self.subTest(output=output):
                result = self.run_function("panel_binary_version", output)
                self.assertEqual(result.returncode, 0)
                self.assertEqual(result.stdout.decode().strip(), expected)


if __name__ == "__main__":
    unittest.main()
