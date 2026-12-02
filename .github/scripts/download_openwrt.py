"""Download the pinned OpenWrt toolchain from verified official mirrors."""
import hashlib
import os
import re
import shutil
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

MIRRORS = ("https://downloads.openwrt.org", "https://archive.openwrt.org")


class OfficialRedirects(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, request, response, code, message, headers, url):
        parsed = urllib.parse.urlsplit(url)
        if parsed.scheme != "https" or "https://" + parsed.netloc not in MIRRORS:
            raise urllib.error.URLError("unexpected OpenWrt redirect")
        return super().redirect_request(request, response, code, message, headers, url)


def open_url(url):
    return urllib.request.build_opener(OfficialRedirects()).open(url, timeout=20)


def archive_path(url):
    parsed = urllib.parse.urlsplit(url)
    if (parsed.scheme != "https" or parsed.netloc != "downloads.openwrt.org"
            or parsed.query or parsed.fragment or ".." in parsed.path.split("/")):
        raise ValueError("unexpected OpenWrt URL")
    if not re.fullmatch(r"/releases/[0-9.]+/targets/[a-zA-Z0-9_/-]+/[a-zA-Z0-9_.-]+\.tar\.(xz|zst)", parsed.path):
        raise ValueError("unexpected OpenWrt archive")
    return parsed.path


def expected_digest(base, path):
    url = base + path.rsplit("/", 1)[0] + "/sha256sums"
    with open_url(url) as response:
        manifest = response.read(2 * 1024 * 1024 + 1)
    if len(manifest) > 2 * 1024 * 1024:
        raise ValueError("OpenWrt checksum manifest too large")
    name = path.rsplit("/", 1)[1]
    for line in manifest.decode("ascii").splitlines():
        parts = line.split(maxsplit=1)
        if len(parts) == 2 and parts[1].removeprefix("*") == name and re.fullmatch(r"[a-f0-9]{64}", parts[0]):
            return parts[0]
    raise ValueError("OpenWrt archive checksum not found")


def fetch(base, path, output):
    expected = expected_digest(base, path)
    digest = hashlib.sha256()
    deadline = time.monotonic() + 180
    output.seek(0)
    output.truncate()
    with open_url(base + path) as response:
        while chunk := response.read(1024 * 1024):
            if time.monotonic() > deadline:
                raise TimeoutError("OpenWrt download deadline exceeded")
            digest.update(chunk)
            output.write(chunk)
    if digest.hexdigest() != expected:
        raise ValueError("OpenWrt archive checksum mismatch")
    output.seek(0)


def download(url, output):
    path = archive_path(url)
    with tempfile.TemporaryFile(dir=os.environ.get("RUNNER_TEMP")) as staged:
        for base in MIRRORS:
            try:
                fetch(base, path, staged)
            except (OSError, ValueError) as error:
                print(f"OpenWrt download from {base} failed: {error}", file=sys.stderr)
                continue
            shutil.copyfileobj(staged, output)
            return
    raise OSError("no verified OpenWrt toolchain download available")


def prepare():
    root = Path.home() / "cronet-go"
    path = root / "naiveproxy/src/get-openwrt.sh"
    if path.is_symlink() or not path.resolve(strict=True).is_relative_to(root.resolve(strict=True)):
        raise ValueError("unsafe OpenWrt build script path")
    source = path.read_text()
    original = "curl $SDK_URL"
    if source.count(original) != 2:
        raise ValueError("OpenWrt downloader changed; review the build integration")
    path.write_text(source.replace(original, 'python3 "$OPENWRT_DOWNLOADER" "$SDK_URL"'))


if __name__ == "__main__":
    if len(sys.argv) == 2 and sys.argv[1] == "--prepare":
        prepare()
    elif len(sys.argv) == 2:
        download(sys.argv[1], sys.stdout.buffer)
    else:
        raise SystemExit("expected an OpenWrt archive URL or --prepare")
