package nodehost

import _ "embed"

//go:embed provision_firewall.py
var FirewallPython string

//go:embed upgrade_agent.py
var UpgradePython string

//go:embed inspection.py
var InspectionPython string

//go:embed maintenance.py
var MaintenancePython string

//go:embed website.py
var WebsitePython string

var InstallWebsitePython = WebsitePython + HostHeader + `
install_node_website()
print(json.dumps({'installed':True}))
`

var RebootPython = MaintenancePython + HostHeader + `
print(json.dumps(request_node_reboot(p,ident,owner)))
`

//go:embed retire.py
var RetirePython string

// HostHeader is also used during the explicit administrator bootstrap.
const HostHeader = `import json,os,platform,re,socket,subprocess,sys
from pathlib import Path
p=json.load(sys.stdin);ident=int(p['id']);owner=p['owner']
assert ident>0 and re.fullmatch('[a-f0-9]{32}',owner)
slot=str(ident)+'-'+owner[:12];name='s-ui-node-'+slot
unit=Path('/etc/systemd/system')/(name+'.service');marker='# S-UI managed node '+str(ident)+' owner='+owner
if os.geteuid()!=0 or not Path('/run/systemd/system').exists():raise SystemExit('root/systemd required')
if unit.is_symlink():raise SystemExit('unsafe unit path')
if unit.exists() and marker not in unit.read_text().splitlines():raise SystemExit('foreign service')
`
