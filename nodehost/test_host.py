"""Exercise the fixed host boundary through an isolated sshd on the CI runner."""

import gzip
import hashlib
import json
import os
import pwd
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
    account = f'nsh{node_id}'
    home = Path(tempfile.mkdtemp(prefix='node-host-user-', dir='/home'))
    sudoer = Path('/etc/sudoers.d') / ('s-ui-node-' + slot)
    service = 's-ui-node-' + slot
    unit = Path('/etc/systemd/system') / (service + '.service')
    created_user = False
    try:
        run('useradd','-M','-U','-d',str(home),'-s','/bin/sh',account)
        created_user = True
        user = pwd.getpwnam(account)
        os.chown(home,user.pw_uid,user.pw_gid)
        with tempfile.TemporaryDirectory(prefix='node-host-ci-', dir='/root') as temporary:
            temp = Path(temporary)
            run('ssh-keygen', '-q', '-t', 'ed25519', '-N', '', '-f', str(temp / 'server'))
            run('ssh-keygen', '-q', '-t', 'ed25519', '-N', '', '-f', str(temp / 'client'))
            public = ' '.join((temp / 'client.pub').read_text().split()[:2])
            port, control = free_port(), free_port()
            while port == control:
                control = free_port()
            config = {'id': node_id, 'owner': owner, 'control_port': control, 'ssh_uid': user.pw_uid,
                      'authorized_key': public, 'bootstrap_id': 'fixture-bootstrap-0001'}
            (creds / 'host.json').write_text(json.dumps(config))
            (creds / 'host.json').chmod(0o600)
            shutil.copyfile(binary, base / 'host')
            (base / 'host').chmod(0o755)
            direct=subprocess.run([str(base / 'host'),'s-ui-host/v1/info'],input=b'{}',capture_output=True,timeout=10)
            if direct.returncode:
                raise AssertionError(direct.stderr.decode())
            assert json.loads(direct.stdout)['owner']==owner
            command = 'sudo -n -- ' + str(base / 'host') + ' "$SSH_ORIGINAL_COMMAND"'
            quoted = command.replace('\\', '\\\\').replace('"', '\\"')
            sshdir=home / '.ssh'
            sshdir.mkdir(mode=0o700)
            os.chown(sshdir,user.pw_uid,user.pw_gid)
            run('ssh-keygen','-q','-t','ed25519','-N','','-f',str(temp / 'foreign'))
            foreign=(temp / 'foreign.pub').read_text().strip()+' fixture-unmanaged-key'
            authorized=sshdir / 'authorized_keys'
            authorized.write_text(f'{foreign}\nrestrict,command="{quoted}" {public} s-ui-managed-node-{slot}\n')
            authorized.chmod(0o600)
            os.chown(authorized,user.pw_uid,user.pw_gid)
            sudoer.write_text(f'# {public} s-ui-managed-node-{slot}\n#{user.pw_uid} ALL=(root) NOPASSWD: NOSETENV: {base / "host"} *\n')
            sudoer.chmod(0o440)
            run('/usr/sbin/visudo','-c','-f',str(sudoer))
            (temp / 'known_hosts').write_text(f'[127.0.0.1]:{port} ' + (temp / 'server.pub').read_text())
            (temp / 'sshd.conf').write_text(f'''Port {port}
ListenAddress 127.0.0.1
HostKey {temp / 'server'}
PidFile {temp / 'sshd.pid'}
AuthorizedKeysFile {authorized}
PermitRootLogin prohibit-password
PubkeyAuthentication yes
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM yes
AllowUsers {account}
Subsystem sftp internal-sftp
LogLevel ERROR
''')
            ssh = ['ssh', '-F', '/dev/null', '-i', str(temp / 'client'), '-p', str(port),
                   '-o', 'BatchMode=yes', '-o', 'IdentitiesOnly=yes', '-o', 'StrictHostKeyChecking=yes',
                   '-o', f'UserKnownHostsFile={temp / "known_hosts"}', '-o', 'ConnectTimeout=5', f'{account}@127.0.0.1']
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
                    assert json.loads(call(prefix + 'info'))['maintenance'] == 1
                    call(prefix + 'reboot', b'{"request_key":"invalid;command","requested_at":123}', okay=False)
                    call(prefix + 'reboot', b'{"request_key":"fixture-reboot-0001","requested_at":123,"command":"id"}', okay=False)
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
                    # A real DynamicUser service exercises certificate replacement and cleanup.
                    (base / 'agent').write_text('#!/usr/bin/python3\nimport time\ntime.sleep(600)\n')
                    (base / 'agent').chmod(0o755)
                    for name in ['ca.pem','cert.pem','key.pem']:
                        (creds / name).write_text('fixture previous credential')
                        (creds / name).chmod(0o600)
                    unit.write_text(f"""# S-UI managed node {node_id} owner={owner}
[Unit]
Description=Restricted host CI fixture
[Service]
DynamicUser=yes
StateDirectory={service}
StateDirectoryMode=0700
ExecStart={base / 'agent'}
LoadCredential=ca.pem:{creds / 'ca.pem'}
LoadCredential=cert.pem:{creds / 'cert.pem'}
LoadCredential=key.pem:{creds / 'key.pem'}
NoNewPrivileges=yes
TimeoutStopSec=5
[Install]
WantedBy=multi-user.target
""")
                    run('systemctl','daemon-reload')
                    run('systemctl','start',service)
                    state=Path('/var/lib') / service
                    assert state.exists()
                    before_pid=int(run('systemctl','show','-p','MainPID','--value',service+'.service').stdout.strip())
                    assert before_pid>0
                    run('openssl','req','-x509','-newkey','ed25519','-nodes','-days','2','-subj','/CN=localhost',
                        '-addext','subjectAltName=DNS:localhost','-addext','extendedKeyUsage=serverAuth',
                        '-keyout',str(temp / 'tls.key'),'-out',str(temp / 'tls.crt'))
                    cert=(temp / 'tls.crt').read_text()
                    key=(temp / 'tls.key').read_text()
                    result=json.loads(call(prefix+'control-certificate',json.dumps({'ca':cert,'certificate':cert,'key':key}).encode()))
                    assert result['renewed']
                    assert (creds / 'ca.pem').read_text()==cert
                    assert (creds / 'cert.pem').read_text()==cert
                    assert (creds / 'key.pem').read_text()==key
                    after_pid=int(run('systemctl','show','-p','MainPID','--value',service+'.service').stdout.strip())
                    assert after_pid>0, after_pid
                    assert after_pid!=before_pid, (before_pid,after_pid)
                    assert (base / 'host').is_file()
                    assert json.loads((creds / 'host.json').read_text())==config
                    keep=home / 'keep.txt'
                    keep.write_text('fixture unmanaged file')
                    receipt=json.loads(call(prefix+'uninstall'))
                    assert receipt['uninstalled']
                    assert receipt['owner']==owner
                    for path in [base,creds,unit,sudoer]:
                        assert not path.exists(), str(path)
                    assert not state.exists()
                    assert not (Path('/var/lib/private') / service).exists()
                    assert authorized.read_text().strip()==foreign
                    assert keep.read_text()=='fixture unmanaged file'
                    call(prefix+'info',okay=False)
                    print('Restricted SSH, certificate rotation and scoped uninstall passed')
                finally:
                    process.terminate()
                    process.wait(timeout=10)
    finally:
        if unit.exists():
            subprocess.run(['systemctl','stop',service],capture_output=True,timeout=15)
            unit.unlink()
            subprocess.run(['systemctl','daemon-reload'],capture_output=True,timeout=15)
        sudoer.unlink(missing_ok=True)
        shutil.rmtree(base,ignore_errors=True)
        shutil.rmtree(creds,ignore_errors=True)
        if created_user:
            subprocess.run(['userdel','-f',account],capture_output=True,timeout=15)
        shutil.rmtree(home,ignore_errors=True)


if __name__ == '__main__':
    fixture(Path(sys.argv[1]).resolve())
