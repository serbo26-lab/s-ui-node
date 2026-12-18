"""Prepare the root-owned executable tree before transferring a node agent."""

import json
import os
import re
import stat
import sys
from pathlib import Path


def checked_mode(path, kind):
    metadata = path.lstat()
    if (metadata.st_uid != os.geteuid() or not kind(metadata.st_mode)
            or metadata.st_mode & 0o022 or (stat.S_ISREG(metadata.st_mode) and metadata.st_nlink != 1)):
        raise SystemExit('unsafe executable path')
    return stat.S_IMODE(metadata.st_mode)


def owned_slot(directory, unit, marker):
    managed = False
    if unit.is_symlink() or unit.exists():
        checked_mode(unit, stat.S_ISREG)
        if marker not in unit.read_text().splitlines():
            raise SystemExit('foreign service')
        managed = True
    # Keep interrupted uploads retryable before the first unit exists.
    receipt = directory / '.install-owner'
    if receipt.is_symlink() or receipt.exists():
        checked_mode(receipt, stat.S_ISREG)
        if receipt.read_text() != marker:
            raise SystemExit('foreign upload')
        managed = True
    return managed


def make_searchable(directory):
    # DynamicUser only needs search permission. Never grant listing or write.
    descriptor = os.open(directory, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        metadata = os.fstat(descriptor)
        if metadata.st_uid != os.geteuid() or metadata.st_mode & 0o022:
            raise SystemExit('unsafe executable directory')
        os.fchmod(descriptor, stat.S_IMODE(metadata.st_mode) | 0o011)
    finally:
        os.close(descriptor)


def repair_search_permissions(parent, directory, parent_mode, mode):
    if parent_mode & 0o011 == 0o011 and mode & 0o011 == 0o011:
        return
    if parent_mode & 0o011 != 0o011 and set(parent.iterdir()) != {directory}:
        raise SystemExit('foreign executable root')
    for child in directory.iterdir():
        if child.name not in {'agent', 'host', 'agent.next', 'host.next', 'agent.previous',
                              'upgrade.lock', 'upgrade.pending', '.install-owner'}:
            raise SystemExit('foreign executable content')
        checked_mode(child, stat.S_ISREG)
    if mode & 0o011 != 0o011:
        make_searchable(directory)
    if parent_mode & 0o011 != 0o011:
        make_searchable(parent)


def create_executable_directory(directory):
    directory.mkdir(mode=0o711)
    # A restrictive SSH or sudo umask may have removed the search bits.
    make_searchable(directory)


def prepare_executables(parent, units, ident, owner):
    if ident <= 0 or not re.fullmatch('[a-f0-9]{32}', owner):
        raise SystemExit('invalid scope')
    slot = str(ident) + '-' + owner[:12]
    directory = parent / slot
    unit = units / ('s-ui-node-' + slot + '.service')
    marker = '# S-UI managed node ' + str(ident) + ' owner=' + owner
    if not parent.exists():
        try:
            create_executable_directory(parent)
        except FileExistsError:
            pass  # Another slot may have created the shared directory.
    parent_mode = checked_mode(parent, stat.S_ISDIR)
    mode = checked_mode(directory, stat.S_ISDIR) if directory.is_symlink() or directory.exists() else None
    managed = owned_slot(directory, unit, marker)
    if mode is not None:
        if not managed:
            raise SystemExit('foreign executable directory')
        repair_search_permissions(parent, directory, parent_mode, mode)
        return
    if parent_mode & 0o011 != 0o011:
        raise SystemExit('foreign executable root')
    create_executable_directory(directory)
    receipt = directory / '.install-owner'
    with os.fdopen(os.open(receipt, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'w') as stream:
        stream.write(marker)


if __name__ == '__main__':
    request = json.load(sys.stdin)
    if os.geteuid() != 0:
        raise SystemExit('root required')
    prepare_executables(Path('/opt/s-ui-nodes'), Path('/etc/systemd/system'),
                        int(request['id']), request['owner'])
