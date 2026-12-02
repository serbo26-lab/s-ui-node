import contextlib
import hashlib
import io
import tempfile
import unittest
import urllib.error
from pathlib import Path
from unittest.mock import patch

import download_openwrt as downloader

URL = "https://downloads.openwrt.org/releases/23.05.5/targets/x86/64/toolchain.tar.xz"
BODY = b"verified toolchain fixture"
MANIFEST = (hashlib.sha256(BODY).hexdigest() + " *toolchain.tar.xz\n").encode()


class OpenWrtDownloadTests(unittest.TestCase):
    def run_download(self, responses):
        output = io.BytesIO()
        with patch.object(downloader, "open_url", side_effect=responses), contextlib.redirect_stderr(io.StringIO()):
            downloader.download(URL, output)
        return output.getvalue()

    def test_primary_failure_uses_verified_archive(self):
        unavailable = urllib.error.HTTPError(URL, 503, "unavailable", None, None)
        self.assertEqual(self.run_download([unavailable, io.BytesIO(MANIFEST), io.BytesIO(BODY)]), BODY)

    def test_corrupt_primary_is_not_forwarded(self):
        self.assertEqual(self.run_download([io.BytesIO(MANIFEST), io.BytesIO(b"corrupt"), io.BytesIO(MANIFEST), io.BytesIO(BODY)]), BODY)

    def test_no_unverified_output(self):
        output = io.BytesIO()
        responses = [io.BytesIO(MANIFEST), io.BytesIO(b"corrupt"), io.BytesIO(MANIFEST), io.BytesIO(b"corrupt")]
        with patch.object(downloader, "open_url", side_effect=responses), contextlib.redirect_stderr(io.StringIO()):
            with self.assertRaises(OSError):
                downloader.download(URL, output)
        self.assertEqual(output.getvalue(), b"")

    def test_only_expected_https_paths(self):
        for url in (URL.replace("https:", "http:"), URL.replace("downloads.openwrt.org", "example.invalid"), URL + "?version=other", URL.replace("/targets/", "/targets/../")):
            with self.subTest(url=url), self.assertRaises(ValueError):
                downloader.archive_path(url)

    def test_prepare_preserves_extraction_and_rejects_changed_upstream(self):
        with tempfile.TemporaryDirectory() as folder, patch.object(Path, "home", return_value=Path(folder)):
            path = Path(folder) / "cronet-go/naiveproxy/src/get-openwrt.sh"
            path.parent.mkdir(parents=True)
            path.write_text("curl $SDK_URL | tar xJf -\ncurl $SDK_URL | tar --zstd -xf -\n")
            downloader.prepare()
            self.assertEqual(path.read_text().count('python3 "$OPENWRT_DOWNLOADER" "$SDK_URL"'), 2)
            self.assertIn("tar --zstd -xf -", path.read_text())
            with self.assertRaises(ValueError):
                downloader.prepare()

    def test_redirects_cannot_downgrade_or_leave_official_hosts(self):
        handler = downloader.OfficialRedirects()
        for url in (URL.replace("https:", "http:"), URL.replace("downloads.openwrt.org", "example.invalid")):
            with self.subTest(url=url), self.assertRaises(urllib.error.URLError):
                handler.redirect_request(None, None, 302, "redirect", {}, url)


if __name__ == "__main__":
    unittest.main()
