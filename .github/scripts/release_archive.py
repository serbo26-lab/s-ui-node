"""Build and independently verify the complete S-UI release without executing its binaries."""

import argparse
import hashlib
import json
import os
import re
import shutil
import stat
import subprocess
import tarfile
import tempfile
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
LINUX = ("amd64", "arm64", "armv7", "armv6", "armv5", "386", "s390x")
WINDOWS = ("amd64", "arm64")
TARGETS = [f"linux-{arch}" for arch in LINUX] + [f"windows-{arch}" for arch in WINDOWS]
SOURCE_FILE = "SOURCE.txt"
WINDOWS_PANEL = "sui.exe"
DIGEST_SUFFIX = ".sha256"
ARCHIVES = {
    name: ("s-ui-" + name + (".tar.gz" if name.startswith("linux-") else ".zip"))
    for name in TARGETS
}
LINUX_FILES = ("s-ui.service", "s-ui.sh", "install-transaction.sh")
WINDOWS_FILES = (
    "README.md",
    "README.ru.md",
    "build-windows.bat",
    "build-windows.ps1",
    "install-windows.bat",
    "s-ui-windows.bat",
    "s-ui-windows.xml",
    "uninstall-windows.bat",
)
AGENTS = {
    f"agents/s-ui-node{suffix}-linux-{arch}": (kind, arch)
    for suffix, kind in (("", "agents"), ("-host", "hosts"))
    for arch in ("amd64", "arm64")
}
LIMIT = 512 << 20  # Native updater archive limit.


def require(condition, message):
    if not condition:
        raise ValueError(message)


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT)


def provenance():
    backend = git("rev-parse", "HEAD").decode().strip()
    frontend = git("rev-parse", "HEAD:frontend").decode().strip()
    require(backend == os.environ["GITHUB_SHA"], "unexpected backend revision")
    require(frontend == os.environ["FRONTEND_SHA"], "unexpected frontend revision")
    core = re.findall(
        rb"^\s*github\.com/sagernet/sing-box\s+(v\S+)", git("show", "HEAD:go.mod"), re.MULTILINE
    )
    require(len(core) == 1, "expected one pinned sing-box version")
    return backend, frontend, core[0].decode()


def source_text(target, source):
    backend, frontend, core = source
    return f"backend={backend}\nfrontend={frontend}\nsing_box={core}\nplatform={target}\n".encode()


def managed_files(target):
    # Read committed bytes even on Windows, where checkout can convert line endings.
    if target.startswith("linux-"):
        return {name: git("show", f"HEAD:{name}") for name in LINUX_FILES}
    return {name: git("show", f"HEAD:windows/{name}") for name in WINDOWS_FILES}


def layout(target):
    require(target in TARGETS, "unsupported platform")
    if target.startswith("linux-"):
        root = "s-ui"
        names = ["sui", *LINUX_FILES, *AGENTS, "agents/manifest.json"]
        names.extend(name + DIGEST_SUFFIX for name in AGENTS)
    else:
        root = "s-ui-windows"
        names = [WINDOWS_PANEL, "libcronet.dll", *WINDOWS_FILES]
    names.extend((SOURCE_FILE, "SHA256SUMS"))
    modes = {
        name: 0o755
        if name == "sui" or name in AGENTS or name.endswith((".sh", ".bat", ".ps1", ".exe", ".dll"))
        else 0o644
        for name in sorted(names)
    }
    return root, ARCHIVES[target], modes


def digest(path):
    with path.open("rb") as stream:
        value = hashlib.sha256()
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            value.update(block)
        return value.hexdigest()


def checksum(path):
    return f"{digest(path)}  {path.name}\n".encode()


def contents(folder, modes):
    return "".join(
        f"{digest(folder / name)}  {name}\n" for name in modes if name != "SHA256SUMS"
    ).encode()


def inventory(folder):
    require(folder.is_dir() and not folder.is_symlink(), "invalid staging folder")
    files = set()
    for path in folder.rglob("*"):
        require(not path.is_symlink(), "symlink in staging folder")
        if not path.is_dir():
            require(path.is_file() and 0 < path.stat().st_size <= LIMIT, "invalid staged file")
            files.add(path.relative_to(folder).as_posix())
    return files


def pack(target, source):
    root, filename, modes = layout(target)
    folder, archive = Path(root), Path(filename)
    sidecar = Path(filename + DIGEST_SUFFIX)
    if sidecar.exists() or sidecar.is_symlink():
        raise FileExistsError("checksum output already exists")
    scripts = managed_files(target)
    inputs = set(modes) - set(scripts) - {SOURCE_FILE, "SHA256SUMS"}
    require(inventory(folder) == inputs, "unexpected or missing build output")
    for name, data in scripts.items():
        (folder / name).write_bytes(data)
    (folder / SOURCE_FILE).write_bytes(source_text(target, source))
    (folder / "SHA256SUMS").write_bytes(contents(folder, modes))
    if target.startswith("linux-"):
        with tarfile.open(archive, "x:gz", compresslevel=6) as output:
            for name, mode in modes.items():
                path = folder / name
                info = tarfile.TarInfo(f"{root}/{name}")
                info.mode, info.size = mode, path.stat().st_size
                with path.open("rb") as stream:
                    output.addfile(info, stream)
    else:
        with zipfile.ZipFile(archive, "x") as output:
            for name, mode in modes.items():
                info = zipfile.ZipInfo(f"{root}/{name}")
                info.create_system = 3  # Store the same Unix permissions on both runners.
                info.external_attr = (stat.S_IFREG | mode) << 16
                info.compress_type = zipfile.ZIP_DEFLATED
                with output.open(info, "w") as dest, (folder / name).open("rb") as stream:
                    shutil.copyfileobj(stream, dest)
    with sidecar.open("xb") as output_sum:
        output_sum.write(checksum(archive))


def copy_member(folder, remaining, name, mode, size, stream):
    # Only exact allowlisted names can reach disk. Never use extractall on a build artifact.
    require(remaining.pop(name, None) == mode, "unexpected member, duplicate or wrong permissions")
    require(0 < size <= LIMIT, "invalid member size")
    dest = folder / name
    dest.parent.mkdir(parents=True, exist_ok=True)
    with dest.open("xb") as output:
        shutil.copyfileobj(stream, output)
    require(dest.stat().st_size == size, "truncated archive member")


def unpack(archive, folder, root, modes):
    remaining = {f"{root}/{name}": mode for name, mode in modes.items()}
    if archive.suffix == ".zip":
        with zipfile.ZipFile(archive) as package:
            for entry in package.infolist():
                flags = entry.external_attr >> 16
                require(entry.create_system == 3 and stat.S_ISREG(flags), "non-file ZIP member")
                require(entry.filename == entry.orig_filename, "ambiguous ZIP member")
                with package.open(entry) as stream:
                    copy_member(
                        folder,
                        remaining,
                        entry.filename,
                        stat.S_IMODE(flags),
                        entry.file_size,
                        stream,
                    )
    else:
        with tarfile.open(archive, "r:gz") as package:
            for entry in package:
                require(entry.type in (tarfile.REGTYPE, tarfile.AREGTYPE), "non-file tar member")
                with package.extractfile(entry) as stream:
                    copy_member(folder, remaining, entry.name, entry.mode, entry.size, stream)
    require(not remaining, "incomplete archive")


def verify_go(path, target, core=None):
    info = subprocess.check_output(["go", "version", "-m", str(path)], text=True)
    system, arch = target.split("-")
    if arch.startswith("armv"):
        require(re.search(rf"\bGOARM={arch[-1]}(,|\s|$)", info), "wrong ARM version")
        arch = "arm"
    require(
        f"\tbuild\tGOOS={system}\n" in info and f"\tbuild\tGOARCH={arch}\n" in info,
        "wrong Go binary platform",
    )
    if core:
        require(f"\tdep\tgithub.com/sagernet/sing-box\t{core}\t" in info, "wrong sing-box version")


def verify_pe(path, arch, library):
    with path.open("rb") as stream:
        header = stream.read(64)
        require(len(header) == 64 and header.startswith(b"MZ"), "missing DOS header")
        stream.seek(int.from_bytes(header[60:64], "little"))
        pe = stream.read(26)
    require(len(pe) == 26 and pe[:4] == b"PE\0\0" and pe[24:26] == b"\x0b\x02", "expected PE32+")
    require(
        int.from_bytes(pe[4:6], "little") == {"amd64": 0x8664, "arm64": 0xAA64}[arch],
        "wrong PE architecture",
    )
    require(bool(pe[23] & 0x20) == library, "wrong Windows binary type")


def verify_agents(folder, core):
    manifest = {"sing_box_version": core, "agents": {}, "hosts": {}}
    for name, (kind, arch) in AGENTS.items():
        path = folder / name
        verify_go(path, f"linux-{arch}", core if kind == "agents" else None)
        line = checksum(path)
        require((folder / (name + DIGEST_SUFFIX)).read_bytes() == line, "agent checksum mismatch")
        manifest[kind][arch] = line[:64].decode()
    expected = json.dumps(manifest, separators=(",", ":")) + "\n"
    require(
        (folder / "agents/manifest.json").read_bytes() == expected.encode(),
        "agent manifest mismatch",
    )


def verify_archive(archive, target, source):
    root, _, modes = layout(target)
    with tempfile.TemporaryDirectory() as temp:
        unpack(archive, Path(temp), root, modes)
        folder = Path(temp) / root
        require(
            (folder / SOURCE_FILE).read_bytes() == source_text(target, source),
            "source revision mismatch",
        )
        require(
            (folder / "SHA256SUMS").read_bytes() == contents(folder, modes),
            "internal checksum mismatch",
        )
        for name, data in managed_files(target).items():
            require((folder / name).read_bytes() == data, "managed file changed")
        if target.startswith("windows-"):
            arch = target.split("-")[1]
            verify_pe(folder / WINDOWS_PANEL, arch, False)
            verify_pe(folder / "libcronet.dll", arch, True)
            verify_go(folder / WINDOWS_PANEL, target, source[2])
        else:
            verify_go(folder / "sui", target, source[2])
            verify_agents(folder, source[2])


def verify(source):
    packages, dist = Path("packages"), Path("dist")
    require(
        {p.name for p in packages.iterdir()} == {f"s-ui-{t}" for t in TARGETS},
        "release platform set mismatch",
    )
    dist.mkdir()
    lines = []
    for target in sorted(TARGETS):
        _, filename, _ = layout(target)
        folder = packages / f"s-ui-{target}"
        require(inventory(folder) == {filename, filename + DIGEST_SUFFIX}, "invalid platform artifact")
        archive = folder / filename
        line = checksum(archive)
        require((folder / (filename + DIGEST_SUFFIX)).read_bytes() == line, "archive checksum mismatch")
        verify_archive(archive, target, source)
        archive.rename(dist / filename)
        lines.append(line)
    (dist / "SHA256SUMS").write_bytes(b"".join(lines))
    print("Verified", len(lines), "platforms for backend, frontend and sing-box:", *source)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    platforms = sub.add_parser("pack").add_subparsers(required=True)
    for name in TARGETS:
        platforms.add_parser(name).set_defaults(platform=name)
    sub.add_parser("verify")
    args = parser.parse_args()
    if args.command == "pack":
        pack(args.platform, provenance())
    else:
        verify(provenance())
