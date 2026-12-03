import json,os,platform,re,socket,subprocess,sys
from pathlib import Path
p=json.load(sys.stdin);ident=int(p['id']);owner=p['owner']
assert ident>0 and re.fullmatch('[a-f0-9]{32}',owner)
slot=str(ident)+'-'+owner[:12];name='s-ui-node-'+slot
unit=Path('/etc/systemd/system')/(name+'.service');marker='# S-UI managed node '+str(ident)+' owner='+owner
if os.geteuid()!=0 or not Path('/run/systemd/system').exists():raise SystemExit('root/systemd required')
if unit.is_symlink():raise SystemExit('unsafe unit path')
if unit.exists() and marker not in unit.read_text().splitlines():raise SystemExit('foreign service')

pid=0
if unit.exists():
 r=subprocess.run(['systemctl','show','-p','MainPID','--value',unit.name],capture_output=True,text=True)
 if r.returncode==0:pid=int(r.stdout.strip() or '0')
owned=set()
if pid>0:
 r=subprocess.run(['systemctl','show','-p','ControlGroup','--value',unit.name],capture_output=True,text=True)
 group=r.stdout.strip() if r.returncode==0 else ''
 processes={pid}
 if group.startswith('/') and group!='/':
  for process in Path('/proc').iterdir():
   if not process.name.isdigit():continue
   try:
    groups=[line.split(':',2)[2] for line in (process/'cgroup').read_text().splitlines()]
    if any(value==group or value.startswith(group+'/') for value in groups):processes.add(int(process.name))
   except (OSError,IndexError):continue
 for process in processes:
  for fd in Path('/proc/'+str(process)+'/fd').glob('*'):
   try:target=os.readlink(fd)
   except OSError:continue
   if target.startswith('socket:['):owned.add(target[8:-1])
flows={}
for network in ('tcp','udp'):
 for suffix in ('','6'):
  path=Path('/proc/net/'+network+suffix)
  if not path.exists():continue
  for line in path.read_text().splitlines()[1:]:
   row=line.split()
   if network=='udp' or row[3]=='0A':
    port=int(row[1].rsplit(':',1)[1],16)
    flows.setdefault((network,port),set()).add(row[9])
def free(port,network,control=False):
 inodes=flows.get((network,port),set())
 if inodes:return inodes.issubset(owned)
 kind=socket.SOCK_DGRAM if network=='udp' else socket.SOCK_STREAM
 for family,address in [(socket.AF_INET,'127.0.0.1' if control else '0.0.0.0'),(socket.AF_INET6,'::1' if control else '::')]:
  try:
   with socket.socket(family,kind) as sock:
    if network=='tcp':sock.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
    if family==socket.AF_INET6:sock.setsockopt(socket.IPPROTO_IPV6,socket.IPV6_V6ONLY,1)
    sock.bind((address,port))
  except OSError as e:
   if family==socket.AF_INET6 and e.errno in (97,99):continue
   return False
 return True
occupied=[]
for listener in p['probes']:
 if listener['network'] not in ('tcp','udp') or not 1<=int(listener['port'])<=65535:raise SystemExit('invalid listener')
 if not free(int(listener['port']),listener['network']):occupied.append(listener)
control=int(p.get('control_port') or 0)
if control and not free(control,'tcp',True):print(json.dumps({'error':'node_listener_port_occupied'}));raise SystemExit(0)
if not control:
 fixed=set(p.get('fixed_tcp_ports') or [])
 control=next((port for port in range(16500,16600) if port not in fixed and free(port,'tcp',True)),0)
arch={'x86_64':'amd64','aarch64':'arm64'}.get(platform.machine(),'unsupported')
print(json.dumps({'arch':arch,'control_port':control,'occupied':occupied}))
