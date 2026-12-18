package nodes

import _ "embed"

//go:embed provision_executables.py
var prepareExecutablesPython string

const bootstrapPathInspection = `import json,os,re,stat,sys
from pathlib import Path
p=json.load(sys.stdin);ident=int(p['id']);owner=p['owner']
if ident<=0 or not re.fullmatch(r'[a-f0-9]{32}',owner):raise SystemExit('invalid scope')
slot=str(ident)+'-'+owner[:12]
optional=['/opt/s-ui-nodes','/etc/s-ui-nodes','/etc/sudoers.d','/opt/s-ui-nodes/'+slot,'/etc/s-ui-nodes/'+slot]
for name in ['/','/opt','/etc','/etc/systemd','/etc/systemd/system']+optional:
 path=Path(name)
 try:metadata=path.lstat()
 except FileNotFoundError:
  if name in optional:continue
  raise
 if not stat.S_ISDIR(metadata.st_mode) or metadata.st_uid!=0 or metadata.st_mode & 0o022:
  raise SystemExit('unsafe host directory')
 if name in ('/', '/opt') and metadata.st_mode & 0o011 != 0o011:
  raise SystemExit('agent path is not searchable')
print('{}')
`
