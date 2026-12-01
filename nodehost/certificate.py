import fcntl,json,os,re,subprocess,sys
from pathlib import Path
p=json.load(sys.stdin)
node_id=int(p['id']);owner=p['owner']
if os.geteuid()!=0 or node_id<=0 or not re.fullmatch(r'[a-f0-9]{32}',owner):raise SystemExit('invalid scope')
slot=str(node_id)+'-'+owner[:12]
creds=Path('/etc/s-ui-nodes')/slot
service='s-ui-node-'+slot
lock=os.open(creds/'certificate.lock',os.O_CREAT|os.O_RDWR|os.O_NOFOLLOW,0o600)
fcntl.flock(lock,fcntl.LOCK_EX)
files={'ca.pem':p['ca'].encode(),'cert.pem':p['certificate'].encode(),'key.pem':p['key'].encode()}
for name in files:
 if (creds/name).is_symlink():raise SystemExit('unsafe certificate path')
def write(path,body):
 temporary=path.with_suffix(path.suffix+'.new')
 fd=os.open(temporary,os.O_WRONLY|os.O_CREAT|os.O_TRUNC|os.O_NOFOLLOW,0o600)
 with os.fdopen(fd,'wb') as output:output.write(body);output.flush();os.fsync(output.fileno())
 os.replace(temporary,path)
previous={name:(creds/name).read_bytes() for name in files}
try:
 for name,body in files.items():write(creds/name,body)
 subprocess.run(['systemctl','restart',service],check=True,timeout=60,capture_output=True)
 subprocess.run(['systemctl','is-active','--quiet',service],check=True,timeout=10,capture_output=True)
except BaseException:
 for name,body in previous.items():write(creds/name,body)
 subprocess.run(['systemctl','restart',service],timeout=60,capture_output=True)
 raise
print(json.dumps({'renewed':True}))
