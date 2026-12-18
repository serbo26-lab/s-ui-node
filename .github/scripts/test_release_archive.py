"""Offline release contract for both archive formats and all advertised targets."""

import hashlib
import io
import json
import shutil
import stat
import subprocess
import tarfile
import tempfile
import unittest
import zipfile
from contextlib import chdir, redirect_stdout
from pathlib import Path
from unittest.mock import patch

import release_archive as release

SOURCE = ("1" * 40, "2" * 40, "v1.14.9")


def pe(arch, dll):
    data = bytearray(128)
    data[:2] = b"MZ"
    data[60] = 64
    data[64:68] = b"PE\0\0"
    data[68:70] = {"amd64": b"\x64\x86", "arm64": b"\x64\xaa"}[arch]
    data[87] = 0x20 if dll else 0
    data[88:90] = b"\x0b\x02"
    return data


def prepare(target):
    root, filename, _ = release.layout(target)
    folder = Path(root)
    folder.mkdir()
    if target.startswith("windows-"):
        arch = target.split("-")[1]
        (folder / "sui.exe").write_bytes(pe(arch, False))
        (folder / "libcronet.dll").write_bytes(pe(arch, True))
    else:
        (folder / "sui").write_bytes(target.encode())
        (folder / "agents").mkdir()
        manifest = {"sing_box_version": SOURCE[2], "agents": {}, "hosts": {}}
        for name, (kind, arch) in release.AGENTS.items():
            path = folder / name
            path.write_bytes(name.encode())
            (folder / (name + ".sha256")).write_bytes(release.checksum(path))
            manifest[kind][arch] = release.digest(path)
        (folder / "agents/manifest.json").write_text(
            json.dumps(manifest, separators=(",", ":")) + "\n"
        )
    return folder, Path(filename)


class ArchiveTests(unittest.TestCase):
    def setUp(self):
        directory = self.enterContext(tempfile.TemporaryDirectory())
        self.enterContext(chdir(directory))

    def test_pack_rejects_noncanonical_targets(self):
        for target in ("../../amd64", "linux-../amd64", "/amd64", "windows-arm"):
            with self.subTest(target=target), self.assertRaisesRegex(ValueError, "platform"):
                release.pack(target, SOURCE)

    def test_checksum_file_must_be_new(self):
        target = "linux-amd64"
        _, archive = prepare(target)
        sidecar = Path(archive.name + ".sha256")
        sentinel = b"previous build"
        sidecar.write_bytes(sentinel)
        with self.assertRaises(FileExistsError):
            release.pack(target, SOURCE)
        self.assertEqual(sidecar.read_bytes(), sentinel)
        self.assertFalse(archive.exists())

    def test_complete_release_and_external_hashes(self):
        self.assertEqual(len(release.TARGETS), 9)
        expected = {}
        for target in release.TARGETS:
            dest = Path("packages") / f"s-ui-{target}"
            dest.mkdir(parents=True)
            with chdir(dest):
                _, archive = prepare(target)
                release.pack(target, SOURCE)
                expected[archive.name] = hashlib.sha256(archive.read_bytes()).hexdigest()
            for item in dest.iterdir():
                if item.is_dir():
                    shutil.rmtree(item)
        with patch.object(release, "verify_go") as inspect, redirect_stdout(io.StringIO()):
            release.verify(SOURCE)
        self.assertEqual(inspect.call_count, 7 * 5 + 2)
        self.assertEqual({p.name for p in Path("dist").iterdir()}, {*expected, "SHA256SUMS"})
        wanted = "".join(f"{digest}  {name}\n" for name, digest in sorted(expected.items()))
        self.assertEqual(Path("dist/SHA256SUMS").read_text(), wanted)

    def test_missing_platform_or_bad_outer_checksum(self):
        base = Path("packages")
        base.mkdir()
        with self.assertRaisesRegex(ValueError, "platform"):
            release.verify(SOURCE)
        for target in release.TARGETS:
            folder = base / f"s-ui-{target}"
            folder.mkdir()
            _, filename, _ = release.layout(target)
            (folder / filename).write_bytes(b"corrupt")
            (folder / (filename + ".sha256")).write_bytes(b"mismatch")
        with self.assertRaisesRegex(ValueError, "archive checksum"):
            release.verify(SOURCE)

    def test_unexpected_database_and_private_key_are_excluded(self):
        for target in ("linux-386", "windows-arm64"):
            folder, _ = prepare(target)
            for name in ("database.sqlite", "data.db", ".env", "private.pem"):
                (folder / name).write_bytes(b"unwanted")
                with self.assertRaisesRegex(ValueError, "build output"):
                    release.pack(target, SOURCE)
                (folder / name).unlink()

    def test_exact_source_and_internal_checksums(self):
        target = "windows-amd64"
        folder, archive = prepare(target)
        release.pack(target, SOURCE)
        with self.assertRaisesRegex(ValueError, "revision"):
            release.verify_archive(archive, target, ("3" * 40, *SOURCE[1:]))
        self.assertTrue((folder / "SHA256SUMS").is_file())
        with zipfile.ZipFile(archive) as original:
            files = [(entry, original.read(entry)) for entry in original.infolist()]
        with zipfile.ZipFile(archive, "w") as changed:
            for info, data in files:
                changed.writestr(info, b"tampered" if info.filename.endswith(".dll") else data)
        with self.assertRaisesRegex(ValueError, "internal checksum"):
            release.verify_archive(archive, target, SOURCE)

    def test_modified_managed_files_fail_even_with_valid_hashes(self):
        target = "linux-armv5"
        _, archive = prepare(target)
        scripts = release.managed_files(target)
        scripts["s-ui.sh"] = b"replaced"
        with patch.object(release, "managed_files", return_value=scripts):
            release.pack(target, SOURCE)
        with self.assertRaisesRegex(ValueError, "managed file"):
            release.verify_archive(archive, target, SOURCE)

    def test_agent_manifest_and_sidecar_must_match_each_binary(self):
        folder, archive = prepare("linux-arm64")
        sidecar = folder / (next(iter(release.AGENTS)) + ".sha256")
        valid = sidecar.read_bytes()
        with patch.object(release, "verify_go"):
            sidecar.write_bytes(b"wrong")
            with self.assertRaisesRegex(ValueError, "agent checksum"):
                release.verify_agents(folder, SOURCE[2])
            sidecar.write_bytes(valid)
            (folder / "agents/manifest.json").write_text("{}")
            release.pack("linux-arm64", SOURCE)
            with self.assertRaisesRegex(ValueError, "agent manifest"):
                release.verify_archive(archive, "linux-arm64", SOURCE)

    def test_tar_rejects_bad_permissions_links_duplicates_and_foreign_paths(self):
        for name, kind, mode, count in (
            ("s-ui/sui", tarfile.REGTYPE, 0o777, 1),
            ("s-ui/sui", tarfile.SYMTYPE, 0o755, 1),
            ("s-ui/sui", tarfile.REGTYPE, 0o755, 2),
            ("s-ui/../data.db", tarfile.REGTYPE, 0o644, 1),
        ):
            with self.subTest(name=name, kind=kind, mode=mode, count=count):
                with tarfile.open("fixture.tar.gz", "w:gz") as output:
                    member = tarfile.TarInfo(name)
                    member.type, member.mode, member.size = kind, mode, 1
                    for _ in range(count):
                        output.addfile(member, io.BytesIO(b"x"))
                with self.assertRaises(ValueError):
                    release.verify_archive(Path("fixture.tar.gz"), "linux-amd64", SOURCE)

    def test_zip_forbids_links_unsafe_modes_and_unexpected_files(self):
        for name, flags in (
            ("sui.exe", stat.S_IFLNK | 0o755),
            ("sui.exe", stat.S_IFREG | 0o644),
            ("data.db", stat.S_IFREG | 0o644),
            ("../secrets", stat.S_IFREG | 0o644),
        ):
            with zipfile.ZipFile("fixture.zip", "w") as output:
                info = zipfile.ZipInfo("s-ui-windows/" + name)
                info.create_system, info.external_attr = 3, flags << 16
                output.writestr(info, b"x")
            with self.assertRaises(ValueError):
                release.verify_archive(Path("fixture.zip"), "windows-amd64", SOURCE)

    def test_windows_machine_and_dll_type(self):
        path = Path("fake.dll")
        path.write_bytes(b"Not Found")
        with self.assertRaisesRegex(ValueError, "DOS header"):
            release.verify_pe(path, "arm64", True)
        path.write_bytes(pe("amd64", False))
        with self.assertRaisesRegex(ValueError, "architecture"):
            release.verify_pe(path, "arm64", False)
        with self.assertRaisesRegex(ValueError, "binary type"):
            release.verify_pe(path, "amd64", True)

    def test_go_metadata_distinguishes_arm_variants_and_core(self):
        info = (
            "\tbuild\tGOOS=linux\n\tbuild\tGOARCH=arm\n\tbuild\tGOARM=7,hardfloat\n"
            "\tdep\tgithub.com/sagernet/sing-box\tv1.14.9\th1:sample\n"
        )
        with patch.object(subprocess, "check_output", return_value=info):
            release.verify_go(Path("sui"), "linux-armv7", "v1.14.9")
            for target in ("linux-armv5", "linux-armv6", "linux-arm64", "windows-arm64"):
                with self.assertRaises(ValueError):
                    release.verify_go(Path("sui"), target)
            with self.assertRaisesRegex(ValueError, "sing-box"):
                release.verify_go(Path("sui"), "linux-armv7", "v1.13.1")

    def test_revision_mismatch_stops_packaging(self):
        for backend, frontend, mismatch in (
            ("c" * 40, "b" * 40, "backend"),
            ("a" * 40, "c" * 40, "frontend"),
        ):
            with (
                self.subTest(mismatch=mismatch),
                patch.object(release, "git", side_effect=[b"a" * 40, b"b" * 40]),
                patch.dict(release.os.environ, GITHUB_SHA=backend, FRONTEND_SHA=frontend),
                self.assertRaisesRegex(ValueError, mismatch + " revision"),
            ):
                release.provenance()

    def test_push_cannot_enter_the_only_writable_job(self):
        workflow = (release.ROOT / ".github/workflows/release.yml").read_text()
        readonly, publish = workflow.split("\n  publish:\n")
        self.assertIn("verify/release/**", readonly)
        self.assertIn('test "$GITHUB_SHA" = "$main"', readonly)
        self.assertIn('test "$PUSHED_SHA" = "$GITHUB_SHA"', readonly)
        self.assertNotIn("contents: write", readonly)
        self.assertNotIn("upload-release-action", readonly)
        guard = publish.split("runs-on:", 1)[0].split("if: >-", 1)[1]
        self.assertEqual(
            " ".join(guard.split()),
            (
                "github.event_name == 'workflow_dispatch' && inputs.publish == true && "
                "github.ref_type == 'tag' && startsWith(github.ref, 'refs/tags/') && "
                "needs.verify.result == 'success'"
            ),
        )


if __name__ == "__main__":
    unittest.main()
