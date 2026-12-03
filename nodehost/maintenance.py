import fcntl
import json
import os
import secrets
import stat
import subprocess
import time
from pathlib import Path


HOST_ROOT = Path('/var/lib/s-ui-node-host')
HOST_MARKER = '# S-UI managed node host'
JOURNAL_CONFIG = Path('/etc/systemd/journald@s-ui-nodes.conf')
SYSTEMD_UNITS = Path('/etc/systemd/system')
JOURNAL_SETTINGS = HOST_MARKER + '''
[Journal]
Storage=persistent
SystemMaxUse=64M
SystemMaxFileSize=8M
SystemKeepFree=128M
RuntimeMaxUse=16M
RuntimeMaxFileSize=2M
MaxRetentionSec=7day
RateLimitIntervalSec=30s
RateLimitBurst=1000
ForwardToSyslog=no
ForwardToKMsg=no
ForwardToConsole=no
'''


def host_command(*args, timeout=30):
    return subprocess.run(args, check=True, capture_output=True, text=True, timeout=timeout).stdout.strip()


def secure_host_path(path, directory=False):
    if path.parent != path:
        secure_host_path(path.parent, True)
    metadata = path.lstat()
    kind = stat.S_ISDIR if directory else stat.S_ISREG
    if metadata.st_uid != 0 or not kind(metadata.st_mode) or metadata.st_mode & 0o022:
        raise RuntimeError('unsafe node host path')
    if not directory and metadata.st_nlink != 1:
        raise RuntimeError('shared node host file')


def host_write(path, content):
    secure_host_path(path.parent, True)
    if path.exists() or path.is_symlink():
        secure_host_path(path)
    temporary = path.parent / ('.' + path.name + '-' + secrets.token_hex(8))
    try:
        with os.fdopen(os.open(temporary, os.O_CREAT | os.O_EXCL | os.O_WRONLY | os.O_NOFOLLOW, 0o600), 'w') as stream:
            stream.write(content)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
        sync_host_directory(path.parent)
    finally:
        temporary.unlink(missing_ok=True)


def sync_host_directory(path):
    descriptor = os.open(path, os.O_DIRECTORY | os.O_RDONLY | os.O_NOFOLLOW)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def host_lock():
    secure_host_path(HOST_ROOT.parent, True)
    HOST_ROOT.mkdir(mode=0o700, exist_ok=True)
    secure_host_path(HOST_ROOT, True)
    lock_path = HOST_ROOT / 'maintenance.lock'
    descriptor = os.open(lock_path, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    lock = os.fdopen(descriptor, 'r+')
    try:
        secure_host_path(lock_path)
        fcntl.flock(lock, fcntl.LOCK_EX)
        marker = HOST_ROOT / 'owner'
        if marker.exists() or marker.is_symlink():
            secure_host_path(marker)
            if marker.read_text() != HOST_MARKER:
                raise RuntimeError('foreign node host directory')
        else:
            if any(path != lock_path for path in HOST_ROOT.iterdir()):
                raise RuntimeError('foreign node host directory')
            host_write(marker, HOST_MARKER)
    except BaseException:
        lock.close()
        raise
    return lock


def swap_size(available):
    mib = 1 << 20
    size = (available // 10 // mib) * mib
    if size < 16 * mib:
        raise RuntimeError('insufficient disk space for node swap')
    return size


def configure_node_journal():
    if JOURNAL_CONFIG.exists() or JOURNAL_CONFIG.is_symlink():
        secure_host_path(JOURNAL_CONFIG)
        prior = JOURNAL_CONFIG.read_text()
        if not prior.startswith(HOST_MARKER + '\n'):
            raise RuntimeError('foreign node journal configuration')
        if prior == JOURNAL_SETTINGS:
            return
    host_write(JOURNAL_CONFIG, JOURNAL_SETTINGS)
    host_command('systemctl', 'try-restart', 'systemd-journald@s-ui-nodes.service')


def create_node_swap(path, size):
    filesystem = host_command('stat', '-f', '-c', '%T', str(path.parent))
    if filesystem not in ('ext2/ext3', 'xfs', 'btrfs'):
        raise RuntimeError('node swap filesystem is unsupported')
    temporary = path.with_suffix('.new')
    if temporary.exists() or temporary.is_symlink():
        secure_host_path(temporary)
        temporary.unlink()
    descriptor = os.open(temporary, os.O_CREAT | os.O_EXCL | os.O_WRONLY | os.O_NOFOLLOW, 0o600)
    try:
        if filesystem == 'btrfs':
            # Disable COW before allocating the first block.
            host_command('chattr', '+C', str(temporary))
        with os.fdopen(descriptor, 'wb') as stream:
            descriptor = -1
            try:
                os.posix_fallocate(stream.fileno(), 0, size)
            except OSError:
                chunk = bytes(1 << 20)
                for _ in range(size // len(chunk)):
                    stream.write(chunk)
            stream.flush()
            os.fsync(stream.fileno())
        host_command('mkswap', str(temporary))
        os.replace(temporary, path)
        sync_host_directory(path.parent)
    except BaseException:
        temporary.unlink(missing_ok=True)
        raise
    finally:
        if descriptor != -1:
            os.close(descriptor)


def load_swap_size(state):
    if state.exists() or state.is_symlink():
        secure_host_path(state)
        size = json.loads(state.read_text())['size']
        if not isinstance(size, int) or size <= 0 or size % (1 << 20):
            raise RuntimeError('invalid node swap size')
    else:
        space = os.statvfs(HOST_ROOT)
        size = swap_size(space.f_bavail * space.f_frsize)
        host_write(state, json.dumps({'size': size}))
    return size


def prepare_swap_file(path, size):
    if path.exists() or path.is_symlink():
        secure_host_path(path)
        if path.stat().st_size != size or stat.S_IMODE(path.stat().st_mode) != 0o600:
            raise RuntimeError('node swap file changed')
    else:
        create_node_swap(path, size)


def label_node_swap(path):
    if Path('/sys/fs/selinux/enforce').exists():
        try:
            host_command('semanage', 'fcontext', '-a', '-t', 'swapfile_t', str(path))
        except subprocess.CalledProcessError:
            host_command('semanage', 'fcontext', '-m', '-t', 'swapfile_t', str(path))
        host_command('restorecon', '-F', str(path))


def enable_node_swap(path):
    unit_name = host_command('systemd-escape', '--path', '--suffix=swap', str(path))
    if not unit_name.endswith('.swap') or '/' in unit_name or '\n' in unit_name:
        raise RuntimeError('invalid node swap unit')
    unit = SYSTEMD_UNITS / unit_name
    body = HOST_MARKER + '\n[Unit]\nDescription=S-UI node swap\n[Swap]\nWhat=' + str(path) + '\n[Install]\nWantedBy=swap.target\n'
    if unit.exists() or unit.is_symlink():
        secure_host_path(unit)
        if not unit.read_text().startswith(HOST_MARKER + '\n'):
            raise RuntimeError('foreign node swap unit')
    if not unit.exists() or unit.read_text() != body:
        host_write(unit, body)
        host_command('systemctl', 'daemon-reload')
    host_command('systemctl', 'enable', '--now', unit_name)
    if str(path) not in [line.split()[0] for line in Path('/proc/swaps').read_text().splitlines()[1:]]:
        raise RuntimeError('node swap is inactive')


def configure_node_swap():
    path = HOST_ROOT / 'swapfile'
    size = load_swap_size(HOST_ROOT / 'swap.json')
    prepare_swap_file(path, size)
    label_node_swap(path)
    enable_node_swap(path)
    return size


def configure_node_maintenance():
    with host_lock():
        configure_node_journal()
        return configure_node_swap()


def request_node_reboot(request, node_id, owner):
    import re
    key = request['request_key']
    requested_at = request['requested_at']
    if not isinstance(key, str) or not re.fullmatch(r'[a-zA-Z0-9_-]{16,96}', key):
        raise RuntimeError('invalid reboot request')
    if not isinstance(requested_at, int):
        raise RuntimeError('invalid reboot time')
    with host_lock():
        path = HOST_ROOT / 'reboot.json'
        boot = Path('/proc/sys/kernel/random/boot_id').read_text().strip()
        prior = None
        if path.exists() or path.is_symlink():
            secure_host_path(path)
            prior = json.loads(path.read_text())
        same = prior and (prior['request_key'], prior['node_id'], prior['owner']) == (key, node_id, owner)
        if same and prior['boot_id'] != boot:
            return {'accepted': True, 'rebooted': True}
        now = int(time.time())
        if requested_at > now + 30 or now - requested_at > 300:
            raise RuntimeError('reboot request expired')
        pending = subprocess.run(['systemctl', 'is-active', '--quiet', 's-ui-nodes-reboot.timer'], timeout=10).returncode == 0
        if pending:
            if not same:
                raise RuntimeError('another reboot is pending')
            return {'accepted': True, 'rebooted': False}
        if same and prior['scheduled']:
            return {'accepted': True, 'rebooted': False}
        receipt = {'request_key': key, 'requested_at': requested_at, 'node_id': node_id,
                   'owner': owner, 'boot_id': boot, 'scheduled': False}
        host_write(path, json.dumps(receipt))
        host_command('systemd-run', '--quiet', '--collect', '--unit=s-ui-nodes-reboot',
                     '--on-active=3s', '--timer-property=AccuracySec=1s',
                     '/usr/bin/systemctl', 'reboot', timeout=10)
        receipt['scheduled'] = True
        host_write(path, json.dumps(receipt))
        return {'accepted': True, 'rebooted': False}
