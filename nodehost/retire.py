import json,os,platform,re,socket,subprocess,sys
from pathlib import Path
p=json.load(sys.stdin);ident=int(p['id']);owner=p['owner']
assert ident>0 and re.fullmatch('[a-f0-9]{32}',owner)
slot=str(ident)+'-'+owner[:12];name='s-ui-node-'+slot
unit=Path('/etc/systemd/system')/(name+'.service');marker='# S-UI managed node '+str(ident)+' owner='+owner
if os.geteuid()!=0 or not Path('/run/systemd/system').exists():raise SystemExit('root/systemd required')
if unit.is_symlink():raise SystemExit('unsafe unit path')
if unit.exists() and marker not in unit.read_text():raise SystemExit('foreign service')

import fcntl
base=Path('/opt/s-ui-nodes')/slot
if base.is_symlink():raise SystemExit('unsafe base')
if base.exists():
 upgrade_lock=os.open(base/'upgrade.lock',os.O_CREAT|os.O_RDWR|os.O_NOFOLLOW,0o600)
 fcntl.flock(upgrade_lock,fcntl.LOCK_EX)
 pending=base/'upgrade.pending'
 if pending.is_symlink():raise SystemExit('unsafe upgrade state')
 pending.unlink(missing_ok=True)
if unit.exists():
 subprocess.run(['systemctl','disable','--now',name],check=True,capture_output=True,timeout=90)
 if subprocess.run(['systemctl','is-active','--quiet',name]).returncode==0:raise SystemExit('unit still active')
binary='/opt/s-ui-nodes/'+slot+'/agent'
for proc in Path('/proc').glob('[0-9]*/cmdline'):
 try:parts=proc.read_bytes().split(b'\0')
 except (OSError,PermissionError):continue
 if binary.encode() in parts:raise SystemExit('owned process still active')
release_node_firewall(name)
