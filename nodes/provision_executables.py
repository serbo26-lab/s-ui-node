"""Prepare the root-owned executable tree before transferring a node agent."""

import json
import os
import re
import stat
import sys
from pathlib import Path


RECEIPT = '.install-owner'
ROOT_MARKER = '# S-UI managed executable directory'
MANAGED_FILES = {'agent', 'host', 'agent.next', 'host.next', 'agent.previous',
                 'upgrade.lock', 'upgrade.pending', RECEIPT}


def checked_mode(path, kind):
    metadata = path.lstat()
    if (metadata.st_uid != os.geteuid() or not kind(metadata.st_mode)
            or metadata.st_mode & 0o022 or (stat.S_ISREG(metadata.st_mode) and metadata.st_nlink != 1)):
        raise SystemExit('unsafe executable path')
    return stat.S_IMODE(metadata.st_mode)


def has_receipt(directory, marker):
    receipt = directory / RECEIPT
    if not receipt.is_symlink() and not receipt.exists():
        return False
    checked_mode(receipt, stat.S_ISREG)
    if receipt.read_text() != marker:
        raise SystemExit('foreign upload')
    return True


def create_private_directory(directory, marker):
    directory.mkdir(mode=0o700)
    # Keep interrupted uploads retryable before the first unit exists.
    descriptor = os.open(directory / RECEIPT, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(descriptor, 'w') as stream:
        stream.write(marker)


def ensure_parent(parent, directory, has_unit):
    if not parent.exists():
        try:
            create_private_directory(parent, ROOT_MARKER)
        except FileExistsError:
            pass  # Another slot may have created the shared directory.
    mode = checked_mode(parent, stat.S_ISDIR)
    if has_receipt(parent, ROOT_MARKER) or mode & 0o011 == 0o011:
        return
    if not has_unit or set(parent.iterdir()) != {directory}:
        raise SystemExit('foreign executable root')


def prepare_executables(parent, units, ident, owner):
    if ident <= 0 or not re.fullmatch('[a-f0-9]{32}', owner):
        raise SystemExit('invalid scope')
    slot = str(ident) + '-' + owner[:12]
    directory = parent / slot
    unit = units / ('s-ui-node-' + slot + '.service')
    marker = '# S-UI managed node ' + str(ident) + ' owner=' + owner
    has_unit = unit.is_symlink() or unit.exists()
    if has_unit:
        checked_mode(unit, stat.S_ISREG)
        if marker not in unit.read_text().splitlines():
            raise SystemExit('foreign service')
    ensure_parent(parent, directory, has_unit)
    if not directory.is_symlink() and not directory.exists():
        create_private_directory(directory, marker)
        return
    checked_mode(directory, stat.S_ISDIR)
    if not has_receipt(directory, marker) and not has_unit:
        raise SystemExit('foreign executable directory')
    for child in directory.iterdir():
        if child.name not in MANAGED_FILES:
            raise SystemExit('foreign executable content')
        checked_mode(child, stat.S_ISREG)


if __name__ == '__main__':
    request = json.load(sys.stdin)
    if os.geteuid() != 0:
        raise SystemExit('root required')
    prepare_executables(Path('/opt/s-ui-nodes'), Path('/etc/systemd/system'),
                        int(request['id']), request['owner'])
