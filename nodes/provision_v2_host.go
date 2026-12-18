package nodes

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodehost"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
)

type provisionListener struct {
	Key     string `json:"key"`
	Network string `json:"network"`
	Port    int    `json:"port"`
}

// Resolve only listener ports for preflight. It neither creates NodeInbounds
// nor pretends an uninstalled certificate is ready.
func plannedLiveListeners(tx *gorm.DB, node model.Node, host string, occupied map[listenerSocket]bool) ([]provisionListener, error) {
	requests, err := loadListenerRequests(tx, node)
	if err != nil {
		return nil, err
	}
	return reserveNodeListenerPlan(tx, node, host, requests, occupied)
}

func stageLiveJob(job *model.NodeJob, plan liveProvisionPlan, stage string) error {
	if err := saveLivePlan(job, plan); err != nil {
		return err
	}
	jobStage(job, stage, "running", "")
	// Do not perform a remote mutation unless its intent is durable.
	var saved model.NodeJob
	if err := database.GetDB().First(&saved, "id = ?", job.Id).Error; err != nil {
		return err
	}
	if saved.Stage != stage || saved.Plan != job.Plan || saved.State != "running" {
		return errors.New("install_checkpoint_failed")
	}
	return nil
}

func liveControlValid(node model.Node, installation model.NodeInstallation) bool {
	return controlIdentityValid(node, installation, time.Now())
}

func executeLiveProvision(ctx context.Context, job *model.NodeJob, plan *liveProvisionPlan, password string) error {
	db := database.GetDB()
	var node model.Node
	if err := db.First(&node, job.NodeId).Error; err != nil {
		return err
	}
	if node.ManagementGeneration != plan.ExpectedGeneration {
		return errors.New("management_target_changed")
	}
	if plan.ControlRenewal {
		return executeControlRenewal(ctx, job, plan, node)
	}
	if err := stageLiveJob(job, *plan, "ssh"); err != nil {
		return err
	}
	if !plan.Committed && password == "" {
		return errors.New("ssh_password_required")
	}
	adminTarget := plan.Target
	if !plan.Committed {
		adminTarget.PrivateKey = ""
	}
	client, err := connectSSH(ctx, &adminTarget, password)
	password = ""
	if err != nil {
		return err
	}
	defer client.Close()
	if !plan.Previous.Ready {
		if err := db.Model(&model.NodeInstallation{}).Where("node_id = ? AND owner_id = ? AND ip = ? AND ssh_port = ? AND ssh_user = ? AND ready = false", job.NodeId, plan.Target.OwnerID, plan.Target.IP, plan.Target.SSHPort, plan.Target.SSHUser).Update("host_key", plan.Target.HostKey).Error; err != nil {
			return err
		}
	}
	if plan.Committed {
		return resumeLiveProvision(ctx, client, job, plan, node)
	}
	artifact, digest, err := prepareLiveProvisionHost(ctx, client, job, plan, node)
	if err != nil {
		return err
	}
	if err := uploadLiveProvisionArtifacts(ctx, client, job, plan, artifact, digest); err != nil {
		return err
	}
	return registerLiveProvisionHost(ctx, job, plan, digest)
}

func prepareLiveProvisionHost(ctx context.Context, client *ssh.Client, job *model.NodeJob, plan *liveProvisionPlan, node model.Node) (string, string, error) {
	db := database.GetDB()
	if err := stageLiveJob(job, *plan, "preflight"); err != nil {
		return "", "", err
	}
	host, err := inspectProvisionHost(ctx, client, plan.Target.SSHUser)
	if err != nil {
		return "", "", err
	}
	artifact, digest, err := agentArtifact(host.architecture)
	if err != nil {
		return "", "", errors.New("agent_build_unavailable")
	}
	if err := stageLiveJob(job, *plan, "dependencies"); err != nil {
		return "", "", err
	}
	if err = ensureRemotePython(ctx, client, plan.Target.SSHUser, host); err != nil {
		return "", "", err
	}
	if err := stageLiveJob(job, *plan, "maintenance"); err != nil {
		return "", "", err
	}
	maintenance := nodehost.MaintenancePython + "\nimport sys\njson.load(sys.stdin)\nprint(json.dumps({'configured':True,'swap_bytes':configure_node_maintenance()}))\n"
	if _, err = remotePython(ctx, client, plan.Target.SSHUser, maintenance, struct{}{}); err != nil {
		return "", "", errors.New("node_host_maintenance_failed")
	}
	if _, err = remotePython(ctx, client, plan.Target.SSHUser, bootstrapPathInspection, map[string]interface{}{"id": job.NodeId, "owner": plan.Target.OwnerID}); err != nil {
		return "", "", errors.New("node_unsafe_host_path")
	}
	if err := stageLiveJob(job, *plan, "inspect"); err != nil {
		return "", "", err
	}
	requests, err := loadListenerRequests(db, node)
	if err != nil {
		return "", "", err
	}
	inspection, occupied, err := inspectBootstrapListeners(ctx, client, plan.Target, requests)
	if err != nil {
		return "", "", err
	}
	if inspection.Arch != host.architecture {
		return "", "", errors.New("unsupported_architecture")
	}
	err = planProvisionListeners(db, node, plan, occupied)
	if err != nil {
		return "", "", err
	}
	plan.Target.ControlPort = inspection.ControlPort
	plan.Target.Architecture = host.architecture
	if err := prepareLiveControlIdentity(db, job.NodeId, node, plan); err != nil {
		return "", "", err
	}
	return artifact, digest, nil
}

func planProvisionListeners(db *gorm.DB, node model.Node, plan *liveProvisionPlan, occupied map[listenerSocket]bool) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var current model.Node
		if err := tx.First(&current, node.Id).Error; err != nil {
			return err
		}
		if !sameListenerDraft(node, current) {
			return errors.New("management_target_changed")
		}
		var e error
		plan.Listeners, e = plannedLiveListeners(tx, current, plan.Target.IP, occupied)
		return e
	})
}

func uploadLiveProvisionArtifacts(ctx context.Context, client *ssh.Client, job *model.NodeJob, plan *liveProvisionPlan, artifact, digest string) error {
	key, err := openSecret(plan.Target.PrivateKey)
	if err != nil {
		return err
	}
	authorized, err := parseProvisionSSHKey(key)
	if err != nil {
		return err
	}
	if err = stageLiveJob(job, *plan, "upload"); err != nil {
		return err
	}
	scope := map[string]any{"id": job.NodeId, "owner": plan.Target.OwnerID}
	if _, err = remotePython(ctx, client, plan.Target.SSHUser, prepareExecutablesPython, scope); err != nil {
		return errors.New("node_unsafe_host_path")
	}
	if err = uploadLiveAgent(ctx, client, plan.Target, artifact, digest); err != nil {
		return err
	}
	helperPath, helperDigest, err := hostArtifact(plan.Target.Architecture)
	if err != nil {
		return errors.New("agent_build_unavailable")
	}
	if err = uploadBootstrapArtifact(ctx, client, plan.Target, helperPath, helperDigest, "host.next"); err != nil {
		return err
	}
	if err := fenceLiveInstallation(ctx, client, job, plan); err != nil {
		return err
	}
	return activateLiveProvisionArtifacts(ctx, client, job, plan, digest, authorized, helperDigest)
}

func (plan *liveProvisionPlan) installRequest(nodeID uint, digest, authorized, helperDigest string) (map[string]any, error) {
	cert, err := openSecret(plan.Target.ServerCertificate)
	if err != nil {
		return nil, err
	}
	serverKey, err := openSecret(plan.Target.ServerKey)
	if err != nil {
		return nil, err
	}
	// The firewall script iterates this array. Empty selections and restored
	// gob checkpoints can both yield a nil slice, which JSON encodes as null.
	listeners := plan.Listeners
	if listeners == nil {
		listeners = []provisionListener{}
	}
	return map[string]any{
		"id":             nodeID,
		"owner":          plan.Target.OwnerID,
		"bootstrap_id":   plan.Target.BootstrapID,
		"ssh_user":       plan.Target.SSHUser,
		"control_port":   plan.Target.ControlPort,
		"sha256":         digest,
		"ca":             plan.Control.CA,
		"certificate":    cert,
		"key":            serverKey,
		"authorized_key": authorized,
		"listeners":      listeners,
		"generation":     plan.ExpectedGeneration + 1,
		"host_sha256":    helperDigest,
	}, nil
}

func activateLiveProvisionArtifacts(ctx context.Context, client *ssh.Client, job *model.NodeJob, plan *liveProvisionPlan, digest, authorized, helperDigest string) error {
	if err := stageLiveJob(job, *plan, "install"); err != nil {
		return err
	}
	input, err := plan.installRequest(job.NodeId, digest, authorized, helperDigest)
	if err != nil {
		return err
	}
	if err = installRemoteAgent(ctx, client, plan.Target.SSHUser, liveInstallScript, input); err != nil {
		return err
	}
	if _, err = remotePython(ctx, client, plan.Target.SSHUser, liveAuthorizeKeyScript, map[string]interface{}{"id": job.NodeId, "owner": plan.Target.OwnerID, "ssh_user": plan.Target.SSHUser, "control_port": plan.Target.ControlPort, "authorized_key": authorized}); err != nil {
		return err
	}
	return nil
}

func registerLiveProvisionHost(ctx context.Context, job *model.NodeJob, plan *liveProvisionPlan, digest string) error {
	keyTarget := plan.Target
	keyClient, err := connectSSH(ctx, &keyTarget, "")
	if err != nil {
		return errors.New("ssh_key_verification_failed")
	}
	defer keyClient.Close()
	if err = verifyHostHelper(ctx, keyClient, plan.Target); err != nil {
		return err
	}
	plan.Target.HostProtocol = 1
	if err = stageLiveJob(job, *plan, "register"); err != nil {
		return err
	}
	status, err := readInstalledIdentity(ctx, keyClient, *plan)
	if err != nil {
		return err
	}
	if status.SingBoxVersion != nodeagent.SingBoxVersion() || status.AgentDigest != digest {
		return errors.New("agent_build_mismatch")
	}
	if !plan.Committed {
		if err = commitLiveTarget(job, plan, status); err != nil {
			return err
		}
	}
	return verifyLiveProvision(ctx, job, plan)
}

func resumeLiveProvision(ctx context.Context, client *ssh.Client, job *model.NodeJob, plan *liveProvisionPlan, node model.Node) error {
	if plan.Target.HostProtocol != 1 {
		return errHostAccessRequired
	}
	status, err := readInstalledIdentity(ctx, client, *plan)
	if err != nil {
		return err
	}
	if status.Epoch != node.ControlEpoch {
		return errors.New("agent_epoch_changed_recovery_required")
	}
	// Resume verification only; never reinstall a committed runtime after restart.
	return verifyLiveProvision(ctx, job, plan)
}

func verifyLiveProvision(ctx context.Context, job *model.NodeJob, plan *liveProvisionPlan) error {
	if err := stageLiveJob(job, *plan, "verify"); err != nil {
		return err
	}
	for ctx.Err() == nil {
		// Import/restart may replace the pool while this durable job is waiting.
		db := database.GetDB()
		_ = ReconcileAccess(ctx, job.NodeId)
		if err := pollLiveProvision(ctx, db, job.NodeId, job); err != nil {
			return err
		}
		if liveProvisionReady(job.NodeId) {
			return markLiveProvisionReady(db, job.NodeId, plan)
		}
		var structureTask model.NodeTask
		if db.First(&structureTask, "node_id = ? AND kind = ?", job.NodeId, "structure").Error == nil && structureTask.State == "rejected" {
			if structureTask.LastError == errRealityHandshakeLoop.Error() {
				return errRealityHandshakeLoop
			}
			return errors.New("structural_revision_rejected")
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	return errors.New("install_timeout")
}

func readInstalledIdentity(ctx context.Context, client *ssh.Client, plan liveProvisionPlan) (nodeagent.StatusV2, error) {
	var status nodeagent.StatusV2
	identity, err := tls.X509KeyPair([]byte(plan.Control.Certificate), []byte(plan.Control.Key))
	if err != nil {
		return status, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(plan.Control.CA)) {
		return status, errors.New("invalid_control_ca")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{identity}}, DialContext: hostControlDial(client)}
	defer transport.CloseIdleConnections()
	control := &http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for attempt := 0; attempt < 10; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "GET", controlAddress(plan.Target.ControlPort)+"/v2/status", nil)
		if err != nil {
			return status, err
		}
		response, err := control.Do(req)
		if err == nil {
			err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&status)
			response.Body.Close()
			if err == nil && response.StatusCode == 200 {
				if status.NodeID != uint64(plan.Target.NodeId) || status.Protocol != 2 || status.Epoch == "" || status.BootstrapID != plan.Target.BootstrapID {
					return status, errors.New("agent_bootstrap_identity_mismatch")
				}
				return status, nil
			}
		}
		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return status, errors.New("agent_startup_unreachable")
}

func commitLiveTarget(job *model.NodeJob, plan *liveProvisionPlan, status nodeagent.StatusV2) error {
	db := database.GetDB()
	committed := *plan
	committed.ExpectedGeneration++
	committed.Committed = true
	sealed, err := encodeLivePlan(committed)
	if err != nil {
		return err
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		var current model.Node
		if err := tx.First(&current, job.NodeId).Error; err != nil {
			return err
		}
		if current.ManagementGeneration != plan.ExpectedGeneration {
			return errors.New("management_target_changed")
		}
		if !plan.Fenced || status.NodeID != uint64(current.Id) || status.BootstrapID != plan.Target.BootstrapID {
			return errors.New("agent_bootstrap_identity_mismatch")
		}
		if err := tx.Save(&plan.Target).Error; err != nil {
			return err
		}
		// Counters and client material are retained. New epoch is explicitly accepted
		// only here after pinned SSH, mTLS and this installation's bootstrap receipt.
		updates := map[string]interface{}{"name": plan.Request.Name, "address": controlAddress(plan.Target.ControlPort), "control_ca": plan.Control.CA, "control_certificate": plan.Control.Certificate, "control_key": plan.Control.Key, "control_epoch": status.Epoch, "management_generation": current.ManagementGeneration + 1, "agent_protocol": 2, "agent_running": false, "agent_observed_at": time.Now().Unix(), "last_seen": 0, "tls_status": json.RawMessage(`{}`), "desired_fingerprint": "", "last_error": "", "rejected_revision": 0}
		updates["sing_box_version"], updates["agent_digest"] = status.SingBoxVersion, status.AgentDigest
		updates["agent_extended_inbounds"] = status.ExtendedInbounds
		updates["agent_proxy_inbounds"] = status.ProxyInbounds
		updates["agent_address_pool_version"] = status.AddressPoolVersion
		updates["agent_website_version"] = status.WebsiteVersion
		if err := tx.Model(&current).Updates(updates).Error; err != nil {
			return err
		}
		// A stored leaf is not proof that this registration has received it.
		if err := tx.Model(&model.NodeCertificateBinding{}).Where(whereNodeID, current.Id).Updates(map[string]interface{}{"state": "pending", "applied_revision": 0, "last_error": ""}).Error; err != nil {
			return err
		}
		if err := synchronizeLiveDomain(tx, current, plan); err != nil {
			return err
		}
		if err := queueNodeStructure(tx, &current); err != nil {
			return err
		}
		if err := database.QueueNodeTasks(tx, []uint{job.NodeId}, "access"); err != nil {
			return err
		}
		if err := database.QueueNodeTasks(tx, []uint{job.NodeId}, "resources"); err != nil {
			return err
		}
		return tx.Model(job).Update("plan", sealed).Error
	})
	if err != nil {
		return err
	}
	invalidateNodeControl(job.NodeId)
	*plan = committed
	job.Plan = sealed
	return nil
}

func liveProvisionReady(id uint) bool {
	db := database.GetDB()
	var n model.Node
	var access model.NodeAccessState
	if db.First(&n, id).Error != nil || db.First(&access, whereNodeID, id).Error != nil {
		return false
	}
	if n.DesiredRevision == 0 || n.DesiredRevision != n.AppliedRevision || n.TemplateTargetVersion != n.AppliedTemplateVersion || access.DesiredRevision == 0 || access.DesiredRevision != access.AppliedRevision || access.LastError != "" || n.LastError != "" || (!n.AgentRunning && n.Enable) {
		return false
	}
	if !liveProvisionCertificatesReady(n.TLSStatus) {
		return false
	}
	if !n.Enable {
		return true
	}
	var domain model.NodeDomainBinding
	if db.First(&domain, whereNodeID, id).Error == nil {
		if domain.State != "ready" {
			return false
		}
		var cert model.NodeCertificateBinding
		if db.First(&cert, whereNodeID, id).Error != nil || cert.State != "installed" {
			return false
		}
	}
	return true
}

func uploadLiveAgent(ctx context.Context, client *ssh.Client, install model.NodeInstallation, path, digest string) error {
	if !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(install.OwnerID) {
		return errors.New("invalid_installation_owner")
	}
	return uploadBootstrapArtifact(ctx, client, install, path, digest, "agent.next")
}

func uploadBootstrapArtifact(ctx context.Context, client *ssh.Client, install model.NodeInstallation, path, digest, target string) error {
	if target != "agent.next" && target != "host.next" {
		return errors.New("invalid_artifact_target")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	slot := fmt.Sprintf("%d-%s", install.NodeId, install.OwnerID[:12])
	script := fmt.Sprintf(`import gzip,hashlib,json,os,sys
from pathlib import Path
folder=Path('/opt/s-ui-nodes/%s')
if folder.parent.is_symlink() or folder.is_symlink():raise SystemExit('unsafe path')
fd=os.open(folder/'%s',os.O_WRONLY|os.O_CREAT|os.O_TRUNC|os.O_NOFOLLOW,0o600);h=hashlib.sha256()
with os.fdopen(fd,'wb') as f,gzip.GzipFile(fileobj=sys.stdin.buffer,mode='rb') as source:
 while True:
  data=source.read(1<<20)
  if not data:break
  f.write(data);h.update(data)
 f.flush();os.fsync(f.fileno())
if h.hexdigest()!='%s':raise SystemExit('checksum mismatch')
print(json.dumps({'verified':True}))`, slot, target, digest)
	return compressedAgentStream(f, func(input io.Reader) error {
		_, err := remoteStream(ctx, client, install.SSHUser, script, input)
		return err
	})
}

// Compression affects transport only; the remote host verifies the original
// artifact digest before it can replace the installed executable.
func compressedAgentStream(input io.Reader, send func(io.Reader) error) error {
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		// io.Pipe forwards every small DEFLATE write separately. Batch them
		// into SSH-sized chunks while keeping backpressure and bounded memory.
		buffer := bufio.NewWriterSize(writer, 32<<10)
		compressed, _ := gzip.NewWriterLevel(buffer, gzip.BestSpeed)
		_, copyErr := io.Copy(compressed, input)
		closeErr := compressed.Close()
		err := errors.Join(copyErr, closeErr, buffer.Flush())
		_ = writer.CloseWithError(err)
		done <- err
	}()
	err := send(reader)
	_ = reader.CloseWithError(err)
	return errors.Join(err, <-done)
}

const liveHostHeader = nodehost.HostHeader

var liveAuthorizeKeyScript = liveHostHeader + `
import pwd,fcntl,stat
account=pwd.getpwnam(p['ssh_user']);folder=Path(account.pw_dir)/'.ssh'
if folder.is_symlink():raise SystemExit('unsafe SSH key path')
folder.mkdir(mode=0o700,exist_ok=True)
sshfd=os.open(folder,os.O_RDONLY|os.O_DIRECTORY|os.O_NOFOLLOW)
os.fchmod(sshfd,0o700);os.fchown(sshfd,account.pw_uid,account.pw_gid)
try:
 keylock=os.open('.s-ui-node-key.lock',os.O_RDWR|os.O_CREAT|os.O_NOFOLLOW,0o600,dir_fd=sshfd)
 with os.fdopen(keylock,'r+') as lock:
  fcntl.flock(lock,fcntl.LOCK_EX)
  try:
   fd=os.open('authorized_keys',os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK,dir_fd=sshfd)
   with os.fdopen(fd) as source:
    metadata=os.fstat(source.fileno())
    if not stat.S_ISREG(metadata.st_mode) or metadata.st_nlink!=1:raise SystemExit('unsafe SSH key file')
    prior=source.read()
  except FileNotFoundError:prior=''
  keymarker='s-ui-managed-node-'+slot
  key=p['authorized_key'].strip();assert '\n' not in key and '\r' not in key
  command='/opt/s-ui-nodes/'+slot+'/host "$SSH_ORIGINAL_COMMAND"'
  if account.pw_uid!=0:command='sudo -n -- '+command
  quoted=command.replace(chr(92),chr(92)*2).replace('"',chr(92)+'"')
  lines=[line for line in prior.splitlines() if not line.endswith(' '+keymarker)]
  lines.append('restrict,command="'+quoted+'" '+key+' '+keymarker)
  temporary='.s-ui-key-'+os.urandom(8).hex()
  fd=os.open(temporary,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600,dir_fd=sshfd)
  try:
   with os.fdopen(fd,'w') as dest:
    dest.write('\n'.join(lines)+'\n');dest.flush();os.fchown(dest.fileno(),account.pw_uid,account.pw_gid);os.fsync(dest.fileno())
   os.rename(temporary,'authorized_keys',src_dir_fd=sshfd,dst_dir_fd=sshfd)
  finally:
   try:os.unlink(temporary,dir_fd=sshfd)
   except FileNotFoundError:pass
finally:os.close(sshfd)
print(json.dumps({'authorized':True}))
`

var liveFenceScript = nodehost.FirewallPython + nodehost.RetirePython

var liveInspectionScript = nodehost.InspectionPython

func prepareLiveControlIdentity(db *gorm.DB, nodeID uint, node model.Node, plan *liveProvisionPlan) error {
	if plan.Target.PrivateKey == "" {
		private, _, err := newSSHKey()
		if err != nil {
			return err
		}
		plan.Target.PrivateKey, err = sealSecret(private)
		if err != nil {
			return err
		}
	}
	candidate := node
	candidate.ControlCA, candidate.ControlCertificate, candidate.ControlKey = plan.Control.CA, plan.Control.Certificate, plan.Control.Key
	if !liveControlValid(candidate, plan.Target) {
		if err := newControlIdentity(&candidate, &plan.Target); err != nil {
			return err
		}
		plan.Control = ControlTLS{candidate.ControlCA, candidate.ControlCertificate, candidate.ControlKey}
	}
	if !plan.Previous.Ready {
		if err := db.Model(&model.NodeInstallation{}).Where("node_id = ? AND owner_id = ? AND ip = ? AND ssh_port = ? AND ssh_user = ? AND ready = false", nodeID, plan.Target.OwnerID, plan.Target.IP, plan.Target.SSHPort, plan.Target.SSHUser).Update("private_key", plan.Target.PrivateKey).Error; err != nil {
			return err
		}
	}
	return nil
}

func pollLiveProvision(ctx context.Context, db *gorm.DB, id uint, job *model.NodeJob) error {
	var domain model.NodeDomainBinding
	domainErr := db.First(&domain, whereNodeID, id).Error
	if domainErr != nil && !errors.Is(domainErr, gorm.ErrRecordNotFound) {
		return errors.New("installation_database_unavailable")
	}
	if domainErr == nil {
		jobStage(job, "certificate", "running", "")
		if resourceErr := ReconcileResources(ctx, id); errors.Is(resourceErr, errV2Rejected) {
			return errors.New("certificate_request_rejected")
		}
	}
	structureErr := Reconcile(ctx, id)
	if errors.Is(structureErr, errListenerOccupied) || errors.Is(structureErr, errListenerReserved) || errors.Is(structureErr, errAutoPortsExhausted) || errors.Is(structureErr, errRealityHandshakeLoop) {
		return structureErr
	}
	if errors.Is(structureErr, errV2Rejected) || (structureErr != nil && structureErr.Error() == "structural_revision_rejected") {
		return errors.New("structural_revision_rejected")
	}
	return nil
}

func markLiveProvisionReady(db *gorm.DB, id uint, plan *liveProvisionPlan) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var current model.Node
		if e := tx.First(&current, id).Error; e != nil {
			return e
		}
		if current.ManagementGeneration != plan.ExpectedGeneration {
			return errors.New("management_target_changed")
		}
		if e := tx.Model(&model.NodeInstallation{}).Where(whereNodeID, id).Update("ready", true).Error; e != nil {
			return e
		}
		return tx.Where("node_id = ? AND host <> ?", id, plan.Target.IP).Delete(&model.NodePortReservation{}).Error
	})
}

func liveProvisionCertificatesReady(raw json.RawMessage) bool {
	var report struct {
		Certificates []struct {
			State string `json:"state"`
		} `json:"certificates"`
	}
	if json.Unmarshal(raw, &report) != nil {
		return false
	}
	for _, c := range report.Certificates {
		if c.State != "ready" && c.State != "not_required" {
			return false
		}
	}
	return true
}

func fenceLiveInstallation(ctx context.Context, client *ssh.Client, job *model.NodeJob, plan *liveProvisionPlan) error {
	if !plan.Fenced {
		if err := stageLiveJob(job, *plan, "retire"); err != nil {
			return err
		}
		if err := retirePreviousLiveHost(ctx, plan); err != nil {
			return err
		}
		// A previous failed attempt may already have a unit on this candidate.
		if _, err := remotePython(ctx, client, plan.Target.SSHUser, liveFenceScript, map[string]interface{}{"id": job.NodeId, "owner": plan.Target.OwnerID}); err != nil {
			return err
		}
		plan.Fenced = true
	}
	return nil
}

func synchronizeLiveDomain(tx *gorm.DB, current model.Node, plan *liveProvisionPlan) error {
	var domain model.NodeDomainBinding
	if tx.First(&domain, whereNodeID, current.Id).Error == nil {
		if domain.ExpectedIP == plan.Previous.IP && domain.ExpectedIP != plan.Target.IP {
			if err := tx.Model(&domain).Updates(map[string]interface{}{"expected_ip": plan.Target.IP, "generation": domain.Generation + 1, "state": "pending", "last_error": ""}).Error; err != nil {
				return err
			}
		}
	} else if err := tx.Model(&current).Update("link_address", plan.Target.IP).Error; err != nil {
		return err
	}
	return nil
}

func retirePreviousLiveHost(ctx context.Context, plan *liveProvisionPlan) error {
	if plan.Previous.IP != "" && (plan.Previous.IP != plan.Target.IP || plan.Previous.SSHPort != plan.Target.SSHPort || plan.Previous.SSHUser != plan.Target.SSHUser) {
		old := plan.Previous
		if old.HostProtocol != 1 {
			return errHostAccessRequired
		}
		oldClient, e := connectSSH(ctx, &old, "")
		if e != nil {
			return errors.New("old_server_retirement_pending")
		}
		_, e = hostOperation(ctx, oldClient, "retire", struct{}{})
		oldClient.Close()
		if e != nil {
			return errors.New("old_server_retirement_pending")
		}
	}
	return nil
}
