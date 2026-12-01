"""Exercise the fixed host boundary through an isolated sshd on the CI runner."""

import gzip
import hashlib
import json
import os
import secrets
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path


def run(*args, **kwargs):
    return subprocess.run(args, check=True, capture_output=True, timeout=30, **kwargs)


def free_port():
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        return sock.getsockname()[1]


def fixture(binary):
    node_id, owner = os.getpid(), secrets.token_hex(16)
    slot = f'{node_id}-{owner[:12]}'
    base = Path('/opt/s-ui-nodes') / slot
    creds = Path('/etc/s-ui-nodes') / slot
    base.parent.mkdir(mode=0o755,exist_ok=True)
    creds.parent.mkdir(mode=0o755,exist_ok=True)
    base.mkdir(parents=True, mode=0o755)
    creds.mkdir(parents=True, mode=0o700)
    try:
        with tempfile.TemporaryDirectory(prefix='node-host-ci-', dir='/root') as temporary:
            temp = Path(temporary)
            run('ssh-keygen', '-q', '-t', 'ed25519', '-N', '', '-f', str(temp / 'server'))
            run('ssh-keygen', '-q', '-t', 'ed25519', '-N', '', '-f', str(temp / 'client'))
            public = ' '.join((temp / 'client.pub').read_text().split()[:2])
            port, control = free_port(), free_port()
            while port == control:
                control = free_port()
            config = {'id': node_id, 'owner': owner, 'control_port': control, 'ssh_uid': 0,
                      'authorized_key': public, 'bootstrap_id': 'fixture-bootstrap-0001'}
            (creds / 'host.json').write_text(json.dumps(config))
            (creds / 'host.json').chmod(0o600)
            shutil.copyfile(binary, base / 'host')
            (base / 'host').chmod(0o755)
            direct=subprocess.run([str(base / 'host'),'s-ui-host/v1/info'],input=b'{}',capture_output=True,timeout=10)
            if direct.returncode:
                raise AssertionError(direct.stderr.decode())
            assert json.loads(direct.stdout)['owner']==owner
            command = str(base / 'host') + ' "$SSH_ORIGINAL_COMMAND"'
            quoted = command.replace('\\', '\\\\').replace('"', '\\"')
            (temp / 'authorized').write_text(f'restrict,command="{quoted}" {public}\n')
            (temp / 'known_hosts').write_text(f'[127.0.0.1]:{port} ' + (temp / 'server.pub').read_text())
            (temp / 'sshd.conf').write_text(f'''Port {port}
ListenAddress 127.0.0.1
HostKey {temp / 'server'}
PidFile {temp / 'sshd.pid'}
AuthorizedKeysFile {temp / 'authorized'}
PermitRootLogin prohibit-password
PubkeyAuthentication yes
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM yes
AllowUsers root
Subsystem sftp internal-sftp
LogLevel ERROR
''')
            ssh = ['ssh', '-F', '/dev/null', '-i', str(temp / 'client'), '-p', str(port),
                   '-o', 'BatchMode=yes', '-o', 'IdentitiesOnly=yes', '-o', 'StrictHostKeyChecking=yes',
                   '-o', f'UserKnownHostsFile={temp / "known_hosts"}', '-o', 'ConnectTimeout=5', 'root@127.0.0.1']
            with (temp / 'sshd.log').open('wb') as log:
                process = subprocess.Popen(['/usr/sbin/sshd', '-D', '-e', '-f', str(temp / 'sshd.conf')], stderr=log)
                try:
                    for _ in range(50):
                        try:
                            with socket.create_connection(('127.0.0.1', port), 0.1):
                                break
                        except OSError:
                            if process.poll() is not None:
                                raise AssertionError((temp / 'sshd.log').read_text())
                            time.sleep(0.1)
                    prefix = 's-ui-host/v1/'
                    def call(op, payload=b'{}', okay=True):
                        result = subprocess.run(ssh + [op], input=payload, capture_output=True, timeout=20)
                        if okay and result.returncode:
                            raise AssertionError(result.stderr.decode())
                        if not okay and not result.returncode:
                            raise AssertionError('unsafe operation accepted: ' + op)
                        return result.stdout
                    assert json.loads(call(prefix + 'info'))['owner'] == owner
                    for op in ['id', 'sh', 'bash -c id', 'internal-sftp', prefix + 'info;id', prefix + 'info --config /tmp/config']:
                        call(op, okay=False)
                    forward = subprocess.run(ssh[:-1] + ['-W', f'127.0.0.1:{control}', ssh[-1]], input=b'x', capture_output=True, timeout=10)
                    assert forward.returncode != 0, 'TCP forwarding was allowed'
                    sftp = subprocess.run(ssh[:-1] + ['-s', ssh[-1], 'sftp'], input=b'', capture_output=True, timeout=10)
                    assert sftp.returncode != 0, 'SFTP was allowed'
                    # The permitted stdio channel always connects to the configured endpoint.
                    with socket.socket() as listener:
                        listener.bind(('127.0.0.1', control))
                        listener.listen()
                        def echo():
                            conn, _ = listener.accept()
                            with conn:
                                data = conn.recv(100)
                                conn.sendall(data)
                        worker = threading.Thread(target=echo)
                        worker.start()
                        assert call(prefix + 'control', b'fixture-stdio') == b'fixture-stdio'
                        worker.join(5)
                    # Upload can replace only agent.next, never host/config, even on a bad digest.
                    before = hashlib.sha256((base / 'host').read_bytes()).digest()
                    content = b'fixture-agent'
                    header = {'sha256': hashlib.sha256(content).hexdigest(), 'size': len(content)}
                    call(prefix + 'upload', json.dumps(header).encode()+b'\n'+gzip.compress(content))
                    assert (base / 'agent.next').read_bytes() == content
                    bad = {**header, 'target': 'host'}
                    call(prefix + 'upload', json.dumps(bad).encode()+b'\n'+gzip.compress(content), okay=False)
                    bad = {**header, 'sha256': '0'*64}
                    call(prefix + 'upload', json.dumps(bad).encode()+b'\n'+gzip.compress(content), okay=False)
                    assert hashlib.sha256((base / 'host').read_bytes()).digest() == before
                    # A symlinked root config and a foreign owner cannot change scope.
                    (creds / 'host.json').rename(creds / 'original.json')
                    (creds / 'host.json').symlink_to(creds / 'original.json')
                    call(prefix + 'info', okay=False)
                    (creds / 'host.json').unlink()
                    (creds / 'original.json').rename(creds / 'host.json')
                    call(prefix + 'uninstall', b'{"owner":"foreign"}', okay=False)
                    print('Host SSH restrictions and artifact boundary passed')
                finally:
                    process.terminate()
                    process.wait(timeout=10)
    finally:
        shutil.rmtree(base)
        shutil.rmtree(creds)


if __name__ == '__main__':
    fixture(Path(sys.argv[1]).resolve())
