
import base64
import hashlib
import http.client
import http.cookiejar
import http.server
import json
import os
import re
import secrets
import shutil
import socket
import sqlite3
import ssl
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
import urllib.parse
import urllib.request
import uuid
from pathlib import Path

commit = os.environ["BACKEND_SHA"]
assert re.fullmatch("[a-f0-9]{40}", commit)
archive = Path(sys.argv[1]).resolve(strict=True)
tag = secrets.token_hex(6)
P = {"nonce": tag, "admin": secrets.token_hex(20), "bootstrap": secrets.token_hex(23),
     "proxy_password": secrets.token_hex(16), "inbound": str(uuid.uuid4())}
work = tempfile.TemporaryDirectory(prefix="sui-node-enforcing-")
root = Path(work.name)
stage = root / "guest"
stage.mkdir(mode=0o700)
unit = "sui-node-ci-" + tag
sources = "https://cloud.centos.org/centos/10-stream/x86_64/images/"
image = "CentOS-Stream-GenericCloud-10-20261130.0.x86_64.qcow2"
print("Downloading the pinned CentOS Stream image", flush=True)
with urllib.request.urlopen(sources + image + ".SHA256SUM", timeout=30) as checksum:
    expected = re.search(rb"\b[a-fA-F0-9]{64}\b", checksum.read()).group().decode().lower()
with urllib.request.urlopen(sources + image, timeout=100) as response, (stage/"guest.qcow2").open("xb") as file:
    shutil.copyfileobj(response, file, 1024*1024)
with (stage/"guest.qcow2").open("rb") as file:
    assert hashlib.file_digest(file,"sha256").hexdigest() == expected

def prepare(_):
    with tarfile.open(archive, "r:gz") as packed:
        packed.extractall(root / "package", filter="data")
    package = root / "package/s-ui"
    assert "backend=" + commit in (package / "SOURCE.txt").read_text().splitlines()
    (root/"data").mkdir()
    panel_port, sub_port = free_port(), free_port()
    while panel_port == sub_port:
        sub_port = free_port()
    binary = package / "sui"
    meta = {"binary":str(binary), "agents":str(package/"agents"), "port":panel_port, "sub":sub_port}
    configure(binary,panel_port,sub_port)
    command([str(binary),"admin","-username","transfer","-password",P["admin"]],
            cwd=root,env={**os.environ,"SUI_DB_FOLDER":str(root/"data")})
    start(meta)
    return meta

def command(args, **kw):
 return subprocess.run(args,check=True,capture_output=True,timeout=40,**kw)

def free_port():
 with socket.socket() as s:s.bind(('127.0.0.1',0));return s.getsockname()[1]

def configure(binary, panel_port, sub_port):
 env={**os.environ,'SUI_DB_FOLDER':str(root/'data')}
 command([str(binary),'setting','-port',str(panel_port),'-path','/transfer/','-subPort',str(sub_port),'-subPath','/transfer-sub/'],env=env,cwd=root)
 with sqlite3.connect(root/'data/s-ui.db') as db:
  for key,value in {'webListen':'127.0.0.1','subListen':'127.0.0.1','webDomain':'','subDomain':'','webCertFile':'','webKeyFile':'','subCertFile':'','subKeyFile':''}.items():
   if db.execute('UPDATE settings SET value=? WHERE key=?',(value,key)).rowcount==0:db.execute('INSERT INTO settings(key,value) VALUES(?,?)',(key,value))

def start(meta):
 command(['systemd-run','--collect','--unit='+unit,'--property=WorkingDirectory='+str(root),
  '--setenv=SUI_DB_FOLDER='+str(root/'data'),'--setenv=SUI_NODE_AGENT_DIR='+meta['agents'],
  '--setenv=SUI_SESSION_COOKIE_NAME='+unit,meta['binary']])

def stop():
 command(['systemctl','stop',unit]);assert subprocess.run(['systemctl','is-active','--quiet',unit]).returncode!=0

def api(meta):
 panel=('https' if meta.get('tls_cert') else 'http')+'://127.0.0.1:'+str(meta['port'])+'/transfer/'
 handlers=[urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar())]
 if meta.get('tls_cert'):handlers.append(urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=meta['tls_cert'])))
 o=urllib.request.build_opener(*handlers)
 o.addheaders=[('Origin',panel.rstrip('/')),('Referer',panel),('X-Requested-With','XMLHttpRequest')]
 def read(path,data=None,raw=False):
  form=urllib.parse.urlencode(data).encode() if data is not None else None
  with o.open(panel+'api/'+path,data=form,timeout=45) as r:body=r.read()
  if raw:return body
  result=json.loads(body);assert result['success'],result.get('msg');return result.get('obj')
 for _ in range(50):
  try:read('login',{'user':'transfer','pass':P['admin']});return read,o,panel
  except (ConnectionError,urllib.error.URLError):time.sleep(.3)
 raise TimeoutError('fixture panel did not start')

def save(read,obj,action,value):return read('save',{'object':obj,'action':action,'data':json.dumps(value)})

def owner(ident):
 with sqlite3.connect((root/'data/s-ui.db').as_uri()+'?mode=ro',uri=True) as db:
  result=db.execute('SELECT owner_id FROM node_installations WHERE node_id=?',(ident,)).fetchone()
  assert result and re.fullmatch('[a-f0-9]{32}',result[0])
  return result[0]

def node_ready(read,ident):
 end=time.monotonic()+140
 while time.monotonic()<end:
  full=read('nodes');row=next(x for x in full['nodes'] if x['id']==ident)
  access=next((x for x in full['nodeaccess'] if x['node_id']==ident),{})
  if (row['agent_running'] and row['desired_revision']==row['applied_revision'] and not row.get('last_error')
      and access.get('desired_revision')==access.get('applied_revision') and access.get('applied_revision',0)>0 and not access.get('last_error')):
   return row,access
  time.sleep(1)
 raise TimeoutError('fixture node failed to acknowledge restored state')

env=os.environ.copy()
acceleration,cpu=('kvm','host') if Path('/dev/kvm').exists() else ('tcg,thread=multi','max')
vm=None
meta=None

def spawn_guest():
 user='nodeqa'
 key=stage/'guest';admin_key=stage/'admin'
 for file in (key,admin_key):
  command(['ssh-keygen','-q','-N','','-t','ed25519','-f',str(file)])
 host_pub=key.with_suffix('.pub').read_text().split()[:2]
 admin_pub=admin_key.with_suffix('.pub').read_text().strip()
 password_hash=command(['openssl','passwd','-6','-stdin'],input=(P['bootstrap']+'\n').encode()).stdout.decode().strip()
 (stage/'meta-data').write_text('instance-id: node-selinux-qa\nlocal-hostname: node-selinux-qa\n')
 (stage/'user-data').write_text('#cloud-config\n'+json.dumps({
   'ssh_pwauth': True,
   'ssh_keys': {'ed25519_private': key.read_text(), 'ed25519_public': ' '.join(host_pub)},
   'users': [{'name': user, 'shell': '/bin/bash', 'sudo': 'ALL=(ALL) NOPASSWD:ALL',
              'lock_passwd': False,'passwd':password_hash,'ssh_authorized_keys':[admin_pub]}]}))
 (stage/'network-config').write_text('version: 2\nethernets:\n  primary:\n    match:\n      macaddress: "52:54:00:12:34:56"\n    dhcp4: true\n')
 command(['cloud-localds','--network-config='+str(stage/'network-config'),str(stage/'seed.iso'),str(stage/'user-data'),str(stage/'meta-data')],env=env)
 ssh_port=free_port();http_port=free_port()
 if http_port==ssh_port:http_port=free_port()
 firmware=Path('/usr/share/OVMF')
 code=firmware/'OVMF_CODE_4M.fd'
 variables=stage/'ovmf-vars.fd'
 shutil.copyfile(firmware/'OVMF_VARS_4M.fd',variables)
 vm=subprocess.Popen(['qemu-system-x86_64','-machine','q35','-accel',acceleration,'-cpu',cpu,'-smp','2','-m','2048',
  '-nodefaults','-display','none','-monitor','none','-serial','file:'+str(stage/'console.log'),'-L','/usr/share/qemu',
  '-drive','if=pflash,unit=0,format=raw,readonly=on,file='+str(code),
  '-drive','if=pflash,unit=1,format=raw,file='+str(variables),
  '-drive','file='+str(stage/'guest.qcow2')+',if=virtio,format=qcow2,snapshot=on',
  '-drive','file='+str(stage/'seed.iso')+',media=cdrom,readonly=on',
  '-netdev',f'user,id=qa,hostfwd=tcp:127.0.0.1:{ssh_port}-:22,hostfwd=tcp:127.0.0.1:{http_port}-:18080',
  '-device','virtio-net-pci,netdev=qa,romfile=','-object','rng-random,id=guest-rng,filename=/dev/urandom','-device','virtio-rng-pci,rng=guest-rng'],
  env=env,stdout=(stage/'qemu.log').open('wb'),stderr=subprocess.STDOUT)
 return vm,user,ssh_port,http_port,host_pub,admin_key

def ssh_ready(vm,user,port,host_pub,key):
 hosts=stage/'known_hosts'
 hosts.write_text(f'[127.0.0.1]:{port} '+' '.join(host_pub)+'\n')
 ssh=['ssh','-o','BatchMode=yes','-o','ConnectTimeout=3','-o','StrictHostKeyChecking=yes',
      '-o','UserKnownHostsFile='+str(hosts),'-o','IdentitiesOnly=yes','-i',str(key),'-p',str(port),user+'@127.0.0.1']
 deadline=time.monotonic()+490
 while time.monotonic()<deadline:
  if vm.poll() is not None:raise RuntimeError('CentOS guest stopped; qemu log retained')
  check=subprocess.run(ssh+['getenforce'],capture_output=True,timeout=10)
  if check.returncode==0:
   assert check.stdout.strip()==b'Enforcing', 'CentOS did not start in Enforcing mode'
   return ssh
  time.sleep(3)
 raise TimeoutError('CentOS guest SSH did not start; serial console retained')

def run_http_probe(ssh, port, outbound):
 guest = '/var/tmp/' + unit
 command(ssh + ['mkdir', '-m', '700', guest])
 command(ssh + ['tee', guest+'/health'], input=b'selinux-node-ready')
 command(ssh + ['sudo','systemd-run','--collect','--unit='+unit+'-echo',
                '/usr/bin/python3','-m','http.server','18081','--bind','127.0.0.1','--directory',guest])
 deadline=time.monotonic()+15
 while True:
  expected=subprocess.run(ssh+['curl','-fsS','--max-time','2','http://127.0.0.1:18081/health'],capture_output=True,timeout=7)
  if expected.returncode==0 and expected.stdout==b'selinux-node-ready':break
  assert time.monotonic()<deadline,'guest echo service failed'
  time.sleep(1)
 conn=http.client.HTTPConnection('127.0.0.1',port,timeout=12)
 try:
  auth=base64.b64encode((outbound['username']+':'+outbound['password']).encode()).decode()
  conn.request('GET','http://127.0.0.1:18081/health',headers={'Proxy-Authorization':'Basic '+auth})
  response=conn.getresponse()
  assert response.status==200, f'proxy HTTP status {response.status}'
  assert response.read()==b'selinux-node-ready','incorrect proxy response'
 finally:conn.close()

try:
 vm,user,ssh_port,http_port,host_pub,key=spawn_guest()
 ssh=ssh_ready(vm,user,ssh_port,host_pub,key)
 (stage/'run-observed.json').write_text(json.dumps({'guest_enforcing':True,'booted':True}))
 meta=prepare('destination'); read,_,_=api(meta)
 spec={'schema_version':1,'config':{'outbounds':[{'type':'direct','tag':'direct'}],'route':{'final':'direct'}},
       'entries':[{'connection_key':P['inbound'],'name':'HTTP','protocol':'http','enable':True,
                   'options':{'listen':'::','listen_port':18080},'sources':{}}]}
 save(read,'nodetemplates','new',{'name':'HTTP','kind':'inbound','spec':spec})
 template=read('nodes')['nodetemplates'][0]['id']
 key_from_panel=read('node-ssh-host-key',{'data':json.dumps({'ip':'127.0.0.1','ssh_port':ssh_port})})['key'].strip()
 assert key_from_panel==' '.join(host_pub)
 job=read('node-provision',{'data':json.dumps({'model_version':2,'request_key':P['nonce']+'-selinux','action':'install',
    'name':'CentOS test node','ip':'127.0.0.1','ssh_port':ssh_port,'ssh_user':user,'password':P['bootstrap'],
    'ssh_host_key':key_from_panel,'inbound_template_ids':[template]})})
 ident=job['node_id']
 end=time.monotonic()+215
 while True:
  current=next(j for j in read('nodes')['nodejobs'] if j['id']==job['id'])
  (stage/'run-observed.json').write_text(json.dumps({'guest_enforcing':True,'stage':current.get('stage'),'state':current['state'],'error':current.get('error')}))
  if current['state']=='succeeded':break
  assert current['state'] not in ('failed','interrupted') and time.monotonic()<end, current.get('error')
  time.sleep(2)
 _, before_access=node_ready(read,ident)
 save(read,'clients','new',{'name':'transfer-client','enable':True,'inbounds':[],'nodes':[ident],'links':[],
      'config':{'http':{'username':'transfer-client','password':P['proxy_password']}}})
 deadline=time.monotonic()+95
 while True:
  _, access=node_ready(read,ident)
  if access['applied_revision']>before_access['applied_revision']:break
  assert time.monotonic()<deadline,'the new client access revision was not applied'
  time.sleep(1)
 state_file='/var/lib/s-ui-node-'+str(ident)+'-'+owner(ident)[:12]+'/state-v2.json'
 applied=json.loads(command(ssh+['sudo','cat',state_file]).stdout)['state']['applied_access']
 expected={'username':'transfer-client','password':P['proxy_password']}
 assert any(all(row['credentials'].get('http',{}).get(k)==v for k,v in expected.items())
            for row in applied['clients']), 'the fixture credentials were not applied on the guest'
 published=read('nodes')['nodeinbounds']
 assert any(item['node_id']==ident and item['type']=='http' and item['options']['listen_port']==18080
            for item in published), 'the node did not report the configured listener'
 run_http_probe(ssh,http_port,expected)
 assert command(ssh+['getenforce']).stdout.strip()==b'Enforcing'
 agent_unit='s-ui-node-'+str(ident)+'-'+owner(ident)[:12]+'.service'
 assert command(ssh+['systemctl','is-active',agent_unit]).stdout.strip()==b'active'
 print('CentOS SELinux Enforcing: SSH installation, running agent, and HTTP traffic passed', flush=True)
except Exception as error:
 missing = ' (' + error.name + ')' if isinstance(error, NameError) else ''
 hint = ': ' + str(error) if isinstance(error, AssertionError) else ''
 print('Verification failed:', type(error).__name__ + missing + hint, flush=True)
 observed = stage/'run-observed.json'
 if observed.exists():
  value=json.loads(observed.read_text())
  print(json.dumps({key:value.get(key) for key in ('booted','guest_enforcing','stage','state','error')}),flush=True)
 raise SystemExit(1) from None
finally:
 if subprocess.run(['systemctl','is-active','--quiet',unit]).returncode==0:
  stop()
 if vm is not None and vm.poll() is None:
  vm.terminate()
  try:vm.wait(timeout=10)
  except subprocess.TimeoutExpired:vm.kill();vm.wait(timeout=5)
 if root.exists():shutil.rmtree(root)
