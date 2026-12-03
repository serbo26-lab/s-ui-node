"""Install the optional nginx executable without changing another nginx service."""
import fcntl
from contextlib import contextmanager
import os
import shutil
import subprocess
from pathlib import Path


def install_node_website():
    if any(Path(name).is_file() for name in ('/usr/sbin/nginx', '/usr/bin/nginx', '/sbin/nginx')):
        return
    root = Path('/var/lib/s-ui-node-host')
    root.mkdir(mode=0o700, exist_ok=True)
    info = root.lstat()
    if root.is_symlink() or not root.is_dir() or info.st_uid != 0 or info.st_mode & 0o022:
        raise RuntimeError('node_website_storage_unsafe')
    lock = root / 'packages.lock'
    fd = os.open(lock, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, 'r+') as stream:
        fcntl.flock(stream, fcntl.LOCK_EX)
        if any(Path(name).is_file() for name in ('/usr/sbin/nginx', '/usr/bin/nginx', '/sbin/nginx')):
            return
        data = {}
        for line in Path('/etc/os-release').read_text().splitlines():
            if '=' in line:
                key, value = line.split('=', 1)
                data[key] = value.strip('"\'')
        with nginx_package_service_guard():
            family = data.get('ID', '')
            if family in ('ubuntu', 'debian', 'astra', 'astra-linux'):
                install_nginx_apt()
            elif family in ('centos', 'almalinux', 'rocky', 'ol', 'rhel', 'fedora'):
                manager = shutil.which('dnf') or shutil.which('yum')
                if not manager:
                    raise RuntimeError('node_website_package_manager_unavailable')
                subprocess.run([manager, '-y', 'install', 'nginx'], check=True, capture_output=True, timeout=180)
            else:
                raise RuntimeError('node_website_os_unsupported')
    if not any(Path(name).is_file() for name in ('/usr/sbin/nginx', '/usr/bin/nginx', '/sbin/nginx')):
        raise RuntimeError('node_website_nginx_missing')


@contextmanager
def nginx_package_service_guard():
    state = subprocess.run(['systemctl', 'is-enabled', 'nginx.service'], capture_output=True, text=True, timeout=10).stdout.strip()
    if subprocess.run(['systemctl', 'is-active', '--quiet', 'nginx.service'], capture_output=True, timeout=10).returncode == 0:
        raise RuntimeError('node_website_existing_service')
    persistent = Path('/etc/systemd/system/nginx.service')
    if persistent.exists() and not (persistent.is_symlink() and persistent.resolve() == Path('/dev/null')):
        raise RuntimeError('node_website_existing_service')
    mask = Path('/run/systemd/system/nginx.service')
    created = not mask.exists() and not mask.is_symlink()
    inode = None
    if created:
        subprocess.run(['systemctl', 'mask', '--runtime', 'nginx.service'], check=True, capture_output=True, timeout=10)
        inode = mask.lstat().st_ino
    elif not mask.is_symlink() or mask.resolve() != Path('/dev/null'):
        raise RuntimeError('node_website_existing_service')
    try:
        yield
        if state not in ('enabled', 'enabled-runtime', 'linked', 'linked-runtime', 'masked', 'masked-runtime'):
            subprocess.run(['systemctl', 'disable', 'nginx.service'], check=True, capture_output=True, timeout=10)
    finally:
        if created:
            if not mask.is_symlink() or mask.lstat().st_ino != inode or mask.resolve() != Path('/dev/null'):
                raise RuntimeError('node_website_package_service_changed')
            subprocess.run(['systemctl', 'unmask', '--runtime', 'nginx.service'], check=True, capture_output=True, timeout=10)


def install_nginx_apt():
    policy = Path('/usr/sbin/policy-rc.d')
    created = False
    expected = b'#!/bin/sh\n# S-UI optional nginx package bootstrap\nexit 101\n'
    if not policy.exists() and not policy.is_symlink():
        fd = os.open(policy, os.O_CREAT | os.O_EXCL | os.O_WRONLY | os.O_NOFOLLOW, 0o755)
        with os.fdopen(fd, 'wb') as stream:
            stream.write(expected)
        created = True
    environment = dict(os.environ, DEBIAN_FRONTEND='noninteractive')
    try:
        subprocess.run(['apt-get', '-o', 'Acquire::Retries=2', '-o', 'Acquire::http::Timeout=30',
                        '-o', 'Acquire::https::Timeout=30', 'update'], check=True, capture_output=True, timeout=90, env=environment)
        subprocess.run(['apt-get', '-o', 'DPkg::Lock::Timeout=45', '-o', 'Dpkg::Options::=--force-confold',
                        '-y', '--no-install-recommends', 'install', 'nginx'],
                       check=True, capture_output=True, timeout=180, env=environment)
    finally:
        if created:
            if policy.is_symlink() or policy.read_bytes() != expected:
                raise RuntimeError('node_website_bootstrap_policy_changed')
            policy.unlink()
