package service

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/util/common"
)

const (
	updateScriptName      = "s-ui.sh"
	transactionScriptName = "install-transaction.sh"
	systemdRunName        = "systemd-run"
	systemdProperty       = "--property"
	// The unit install.sh writes. Upgrading in place only makes sense for the
	// installation that unit runs; anything else was set up by hand.
	systemdUnit = "s-ui.service"
	// Well above the size of a release archive, so a broken or hostile answer
	// cannot fill the disk.
	maxArchiveSize = 512 << 20
)

// Only a plain dotted tag reaches a URL or the restart script.
var releaseTagPattern = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+)*$`)

var upgrading atomic.Bool

// updateMethod tells a container, the systemd service install.sh sets up, and
// everything else apart.
func updateMethod() string {
	if runtime.GOOS != "linux" {
		return UpdateManual
	}
	// Only the image runtimes: an LXC or nspawn guest sets $container too, and
	// install.sh inside one runs under systemd like anywhere else.
	switch os.Getenv("container") {
	case "docker", "podman":
		return UpdateDocker
	}
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(marker); err == nil {
			return UpdateDocker
		}
	}
	if runsAsSystemdUnit() {
		exe, err := os.Executable()
		if err != nil {
			return UpdateManual
		}
		exe, err = filepath.EvalSymlinks(exe)
		if err == nil && exe == "/usr/local/s-ui/sui" {
			if _, err := systemExecutable(systemdRunName); err == nil {
				return UpdateSystemd
			}
		}
	}
	return UpdateManual
}

// runsAsSystemdUnit reports whether this process lives in s-ui.service's
// cgroup, which is the one the restart below acts on.
func runsAsSystemdUnit() bool {
	f, err := os.Open("/proc/self/cgroup")
	if err != nil {
		return false
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if strings.HasSuffix(scanner.Text(), "/"+systemdUnit) {
			return true
		}
	}
	return false
}

// releaseArch names the archive built for this binary, as release.yml does.
func releaseArch() (string, error) {
	switch runtime.GOARCH {
	case "amd64", "arm64", "386", "s390x":
		return runtime.GOARCH, nil
	case "arm":
		goarm := "7"
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, s := range info.Settings {
				// Go 1.22 may append ",softfloat" or ",hardfloat".
				if s.Key == "GOARM" && s.Value != "" {
					goarm = s.Value[:1]
				}
			}
		}
		return "armv" + goarm, nil
	}
	return "", common.NewErrorf("no release is built for %s", runtime.GOARCH)
}

// Upgrade verifies a release, then schedules the shared installation transaction
// outside the panel's cgroup so rollback survives stopping the service.
func (s *UpdateService) Upgrade() error {
	info := s.CheckUpdate()
	if info.Method != UpdateSystemd {
		return common.NewError("this installation cannot be updated from the panel")
	}
	if !info.HasUpdate {
		return common.NewError("already on the latest version")
	}
	if !releaseTagPattern.MatchString(info.tag) {
		return common.NewError("unexpected release tag: ", info.tag)
	}
	if !upgrading.CompareAndSwap(false, true) {
		return common.NewError("an update is already running")
	}
	err := s.upgradeTo(info.tag)
	if err != nil {
		upgrading.Store(false)
	}
	return err
}

func (s *UpdateService) upgradeTo(tag string) error {
	arch, err := releaseArch()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if exe != "/usr/local/s-ui/sui" {
		return common.NewError("only the native installation can be updated from the panel")
	}

	// Outside the installation: the transaction renames the entire old tree.
	stage, err := os.MkdirTemp(filepath.Dir(filepath.Dir(exe)), ".s-ui-update-")
	if err != nil {
		return err
	}
	scheduled := false
	defer func() {
		if !scheduled {
			os.RemoveAll(stage)
		}
	}()

	archiveName := "s-ui-linux-" + arch + ".tar.gz"
	base := releaseDownloadURL + tag + "/"
	sums, err := downloadText(base + "SHA256SUMS")
	if err != nil {
		return common.NewError("unable to fetch checksums: ", err)
	}
	expected := checksumFor(sums, archiveName)
	if expected == "" {
		return common.NewError("no checksum published for ", archiveName)
	}
	archive := filepath.Join(stage, archiveName)
	actual, err := downloadFile(base+archiveName, archive)
	if err != nil {
		return common.NewError("unable to download ", archiveName, ": ", err)
	}
	if actual != expected {
		return common.NewError("checksum mismatch for ", archiveName)
	}
	logger.Info("downloaded and verified ", archiveName, " ", tag)

	if err := extractRelease(archive, stage); err != nil {
		return common.NewError("unable to extract ", archiveName, ": ", err)
	}
	newBin := filepath.Join(stage, "sui")
	if err := checkBinary(newBin, strings.TrimPrefix(tag, "v")); err != nil {
		return err
	}
	for _, name := range []string{updateScriptName, systemdUnit, transactionScriptName} {
		if info, err := os.Stat(filepath.Join(stage, name)); err != nil || !info.Mode().IsRegular() {
			return common.NewError("missing release file: ", name)
		}
	}
	if err := nodes.ValidateReleaseAgents(filepath.Join(stage, "agents")); err != nil {
		return common.NewError("invalid node agent bundle: ", err)
	}
	if err := scheduleRestart(stage); err != nil {
		return err
	}
	scheduled = true
	return nil
}

func downloadText(url string) (string, error) {
	client := releaseHTTPClient(30 * time.Second)
	resp, err := client.Get(url)
	if err != nil {
		return "", common.NewError("release download request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", common.NewErrorf("unexpected status code %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return string(body), err
}

// downloadFile saves url to dst and returns its SHA-256.
func downloadFile(url, dst string) (string, error) {
	client := releaseHTTPClient(10 * time.Minute)
	resp, err := client.Get(url)
	if err != nil {
		return "", common.NewError("release download request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", common.NewErrorf("unexpected status code %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxArchiveSize+1))
	if err != nil {
		return "", err
	}
	if n > maxArchiveSize {
		return "", common.NewError("archive is too large")
	}
	return hex.EncodeToString(h.Sum(nil)), f.Close()
}

// checksumFor finds name in a sha256sum listing, with or without the * a
// binary entry carries.
func checksumFor(sums, name string) string {
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			return strings.ToLower(fields[0])
		}
	}
	return ""
}

// extractRelease takes the panel files and the allowlisted node agent bundle
// from s-ui/, ignoring other entries.
func extractRelease(archive, dst string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	wanted := map[string]struct {
		filename string
		mode     os.FileMode
	}{
		"sui":                 {filepath.Join(dst, "sui"), 0755},
		updateScriptName:      {filepath.Join(dst, updateScriptName), 0755},
		transactionScriptName: {filepath.Join(dst, transactionScriptName), 0755},
		systemdUnit:           {filepath.Join(dst, systemdUnit), 0644},
		"SOURCE.txt":          {filepath.Join(dst, "SOURCE.txt"), 0644},
		"SHA256SUMS":          {filepath.Join(dst, "SHA256SUMS"), 0644},
	}
	found := make(map[string]bool)
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		dir, name := path.Split(strings.TrimPrefix(path.Clean(hdr.Name), "./"))
		if dir == "s-ui/agents/" {
			if err := nodes.ExtractReleaseAgent(dst, name, io.LimitReader(tr, maxArchiveSize)); err != nil {
				logger.Warning("update: unable to extract optional node agent: ", err)
			}
			continue
		}
		file, ok := wanted[name]
		if dir != "s-ui/" || !ok {
			continue
		}
		out, err := os.OpenFile(file.filename, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, file.mode)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, io.LimitReader(tr, maxArchiveSize))
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		found[name] = true
	}
	if !found["sui"] {
		return common.NewError("no s-ui/sui in the archive")
	}
	return nil
}

// checkBinary runs the new binary once, so one that cannot start on this host
// never replaces the one that can.
func checkBinary(bin, version string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-v").CombinedOutput()
	if err != nil {
		return common.NewError("the new binary does not run on this server: ", err)
	}
	if parsePanelVersion(string(out)) != version {
		return common.NewError("the new binary reports an unexpected version")
	}
	return nil
}

func parsePanelVersion(output string) string {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "S-UI" && fields[1] == "Panel" {
			return fields[2]
		}
	}
	return ""
}

// scheduleRestart stops the service, migrates the database with the new
// binary and starts it again, from a transient unit: a child of this process
// would be killed with the rest of the service's cgroup on the stop. The pause
// lets the answer to this request reach the panel first.
func scheduleRestart(stage string) error {
	command, err := restartCommand(stage)
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return common.NewError("unable to schedule the update: ", err)
	}
	go func() {
		err := command.Wait()
		// systemd owns stage cleanup. Its client is killed with the old panel
		// during stop and must not remove files the transaction still needs.
		upgrading.Store(false)
		if err != nil {
			logger.Warning("panel update failed; inspect the s-ui-update service journal: ", err)
		}
	}()
	logger.Info("verified update scheduled")
	return nil
}

func restartCommand(stage string) (*exec.Cmd, error) {
	if filepath.Dir(stage) != "/usr/local" || !regexp.MustCompile(`^\.s-ui-update-[a-zA-Z0-9]+$`).MatchString(filepath.Base(stage)) {
		return nil, common.NewError("unsupported update path")
	}
	runner, err := systemExecutable(systemdRunName)
	if err != nil {
		return nil, err
	}
	bash, err := systemExecutable("bash")
	if err != nil {
		return nil, err
	}
	args := []string{
		"--wait", "--collect", "--quiet",
		"--unit", "s-ui-update-" + time.Now().Format("20060102150405.000000000"),
		"--description", "s-ui panel update",
		systemdProperty, "Type=exec",
		systemdProperty, "WorkingDirectory=/",
	}
	if dbFolder, ok := os.LookupEnv("SUI_DB_FOLDER"); ok {
		args = append(args, "--setenv", "SUI_DB_FOLDER="+dbFolder)
	}
	// The unit also cleans its stage when this process is stopped or replaced.
	args = append(args, systemdProperty, "ExecStopPost=/bin/rm -rf -- "+stage)
	args = append(args, bash, filepath.Join(stage, transactionScriptName), stage)
	return exec.Command(runner, args...), nil
}

func systemExecutable(name string) (string, error) {
	switch name {
	case systemdRunName, "bash":
	default:
		return "", common.NewError("unsupported system command")
	}
	for _, directory := range []string{"/usr/bin", "/bin"} {
		filename := filepath.Join(directory, name)
		info, err := os.Stat(filename)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 && info.Mode().Perm()&0022 == 0 {
			return filename, nil
		}
	}
	return "", common.NewError("system command unavailable: ", name)
}
