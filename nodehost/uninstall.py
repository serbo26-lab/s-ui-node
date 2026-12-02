
import fcntl,pwd,shutil,stat,tempfile
base=Path('/opt/s-ui-nodes')/slot;creds=Path('/etc/s-ui-nodes')/slot
for parent in [base,creds]:
 if parent.is_symlink() or not parent.is_dir() or parent.stat().st_uid!=0:raise SystemExit('unsafe managed directory')
sudoer=Path('/etc/sudoers.d')/('s-ui-node-'+slot)
if sudoer.is_symlink():raise SystemExit('unsafe sudo rule')
if sudoer.exists():
 if (' '+p['authorized_key']+' s-ui-managed-node-'+slot).strip() not in sudoer.read_text():raise SystemExit('foreign sudo rule')
# systemd DynamicUser may expose its state through this one documented symlink.
state=Path('/var/lib')/name
private=Path('/var/lib/private')/name
if state.is_symlink():
 if state.resolve()!=private:raise SystemExit('foreign state link')
 state.unlink()
elif state.exists():
 if not state.is_dir():raise SystemExit('unsafe state')
 shutil.rmtree(state)
if private.is_symlink():raise SystemExit('unsafe private state')
if private.exists():shutil.rmtree(private)
if unit.exists():unit.unlink()
subprocess.run(['systemctl','daemon-reload'],check=True,capture_output=True,timeout=30)
subprocess.run(['systemctl','reset-failed',name],capture_output=True,timeout=10)
# Remove only the exact managed key, under the same lock as bootstrap.
account=pwd.getpwuid(p['ssh_uid']);sshdir=Path(account.pw_dir)/'.ssh'
if sshdir.is_symlink():raise SystemExit('unsafe SSH directory')
sshfd=os.open(sshdir,os.O_RDONLY|os.O_DIRECTORY|os.O_NOFOLLOW)
try:
 lock=os.open('.s-ui-node-key.lock',os.O_RDWR|os.O_CREAT|os.O_NOFOLLOW,0o600,dir_fd=sshfd)
 with os.fdopen(lock,'r+') as keylock:
  fcntl.flock(keylock,fcntl.LOCK_EX)
  try:
   fd=os.open('authorized_keys',os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK,dir_fd=sshfd)
   with os.fdopen(fd) as source:
    metadata=os.fstat(source.fileno())
    if not stat.S_ISREG(metadata.st_mode) or metadata.st_nlink!=1:raise SystemExit('unsafe SSH key file')
    prior=source.read()
  except FileNotFoundError:prior=''
  marker=' '+p['authorized_key']+' s-ui-managed-node-'+slot
  lines=[line for line in prior.splitlines() if not line.endswith(marker)]
  temporary='.s-ui-uninstall-key-'+os.urandom(8).hex()
  fd=os.open(temporary,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600,dir_fd=sshfd)
  try:
   with os.fdopen(fd,'w') as dest:
    dest.write('\n'.join(lines)+'\n');dest.flush();os.fchown(dest.fileno(),account.pw_uid,account.pw_gid);os.fsync(dest.fileno())
   os.rename(temporary,'authorized_keys',src_dir_fd=sshfd,dst_dir_fd=sshfd)
  finally:
   try:os.unlink(temporary,dir_fd=sshfd)
   except FileNotFoundError:pass
finally:os.close(sshfd)
if sudoer.exists():sudoer.unlink()
shutil.rmtree(creds);shutil.rmtree(base)
print(json.dumps({'uninstalled':True,'id':p['id'],'owner':p['owner']}))
