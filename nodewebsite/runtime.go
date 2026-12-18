package nodewebsite

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const nginxCandidateConfig = "candidate.conf"
const generationPlaceholder = "@website-generation@"

type Runtime struct {
	mu      sync.Mutex
	root    string
	ports   map[string]uint16
	public  map[uint16]bool
	command *exec.Cmd
	done    chan struct{}
	digest  string
	ready   atomic.Bool
	enabled atomic.Bool
}

func NewRuntime(root string) *Runtime {
	return &Runtime{root: filepath.Join(root, "website"), ports: map[string]uint16{}}
}

func (r *Runtime) Prepare(config []byte) ([]byte, *Plan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var current struct {
		Inbounds []struct {
			Port uint16 `json:"listen_port"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(config, &current); err != nil {
		return nil, nil, err
	}
	r.public = make(map[uint16]bool, len(current.Inbounds))
	for _, in := range current.Inbounds {
		r.public[in.Port] = true
	}
	if settings, err := SettingsFromConfig(config); err != nil {
		return nil, nil, err
	} else if settings != nil && settings.PublicPort != 0 {
		r.public[settings.PublicPort] = true
		r.public[settings.udpPort()] = true
	}
	return Build(config, r.port)
}

func (r *Runtime) port(key string) (uint16, error) {
	if port := r.ports[key]; port != 0 && !r.public[port] {
		return port, nil
	}
	for attempt := 0; attempt < 16; attempt++ {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		port := uint16(listener.Addr().(*net.TCPAddr).Port)
		listener.Close()
		occupied := r.public[port]
		for _, previous := range r.ports {
			occupied = occupied || port == previous
		}
		if !occupied {
			r.ports[key] = port
			return port, nil
		}
	}
	return 0, errors.New("node_website_port_conflict")
}

func nginxBinary() (string, error) {
	for _, name := range []string{"/usr/sbin/nginx", "/usr/bin/nginx", "/sbin/nginx"} {
		info, err := os.Stat(name)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return name, nil
		}
	}
	return "", errors.New("node_website_nginx_missing")
}

func (r *Runtime) Ready() bool { return !r.enabled.Load() || r.ready.Load() }

func (r *Runtime) Apply(plan *Plan) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if plan == nil {
		r.enabled.Store(false)
		return r.stop()
	}
	binary, err := nginxBinary()
	if err != nil {
		return err
	}
	configuration, err := r.stage(*plan)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(configuration))
	digest := hex.EncodeToString(sum[:])
	if digest == r.digest && r.ready.Load() {
		return nil
	}
	// The no-op digest covers the template. Each real start, reload and
	// rollback needs its own proof, even when reapplying an older template.
	challenge := rand.Text()
	configuration = strings.Replace(configuration, generationPlaceholder, challenge, 1)
	if err := writePrivate(filepath.Join(r.root, nginxCandidateConfig), []byte(configuration)); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	test := exec.CommandContext(ctx, binary, "-p", r.root+string(filepath.Separator), "-c", nginxCandidateConfig, "-t")
	test.Stderr = os.Stderr
	if err := test.Run(); err != nil {
		return errors.New("node_website_nginx_config_invalid")
	}
	if err := os.Rename(filepath.Join(r.root, nginxCandidateConfig), filepath.Join(r.root, "nginx.conf")); err != nil {
		return err
	}
	r.ready.Store(false)
	r.enabled.Store(true)
	if r.command == nil {
		command := exec.Command(binary, "-p", r.root+string(filepath.Separator), "-c", "nginx.conf")
		if err := r.startMaster(command); err != nil {
			return err
		}
	} else if err := r.command.Process.Signal(syscall.SIGHUP); err != nil {
		return errors.New("node_website_nginx_reload_failed")
	}
	if err := confirmWebsite(ctx, *plan, challenge); err != nil {
		return err
	}
	r.digest = digest
	r.ready.Store(true)
	return nil
}

// startMaster runs under r.mu. The waiter must close done before taking
// r.mu because stop holds it while waiting for the whole group to exit.
func (r *Runtime) startMaster(command *exec.Cmd) error {
	isolateProcess(command)
	command.Stderr = os.Stderr
	started := make(chan error)
	done := make(chan struct{})
	go func() {
		release := superviseMaster(command)
		defer release()
		err := command.Start()
		started <- err
		if err != nil {
			return
		}
		_ = command.Wait()
		_ = killProcess(command)
		close(done)
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.command == command {
			r.command = nil
			r.ready.Store(false)
		}
	}()
	if err := <-started; err != nil {
		return errors.New("node_website_nginx_start_failed")
	}
	r.command, r.done = command, done
	return nil
}

func (r *Runtime) stage(plan Plan) (string, error) {
	for _, directory := range []string{r.root, filepath.Join(r.root, "html")} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return "", err
		}
	}
	certificate, err := os.ReadFile(plan.Settings.CertificatePath)
	if err != nil {
		return "", errors.New("node_website_certificate_unavailable")
	}
	key, err := os.ReadFile(plan.Settings.KeyPath)
	if err != nil {
		return "", errors.New("node_website_certificate_unavailable")
	}
	pair, err := tls.X509KeyPair(certificate, key)
	if err != nil || len(pair.Certificate) == 0 {
		return "", errors.New("node_website_certificate_invalid")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || leaf.VerifyHostname(plan.Settings.Domain) != nil || time.Now().After(leaf.NotAfter) || time.Now().Before(leaf.NotBefore) {
		return "", errors.New("node_website_certificate_invalid")
	}
	digest := sha256.Sum256(append(append([]byte(nil), certificate...), key...))
	name := hex.EncodeToString(digest[:])
	for file, body := range map[string][]byte{name + ".cert.pem": certificate, name + ".key.pem": key, "html/index.html": []byte(ComingSoon)} {
		if err := writePrivate(filepath.Join(r.root, file), body); err != nil {
			return "", err
		}
	}
	configuration, err := render(plan, generationPlaceholder)
	if err != nil {
		return "", err
	}
	configuration = strings.ReplaceAll(configuration, " cert.pem;", " "+name+".cert.pem;")
	configuration = strings.ReplaceAll(configuration, " key.pem;", " "+name+".key.pem;")
	return configuration, nil
}

func writePrivate(path string, body []byte) error {
	if previous, err := os.ReadFile(path); err == nil && bytes.Equal(previous, body) {
		return nil
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".website-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(body); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (r *Runtime) stop() error {
	if r.command == nil {
		r.ready.Store(false)
		r.digest = ""
		return nil
	}
	command := r.command
	r.command = nil
	r.ready.Store(false)
	r.digest = ""
	if err := command.Process.Signal(syscall.SIGQUIT); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	select {
	case <-r.done:
		return nil
	case <-time.After(5 * time.Second):
		_ = killProcess(command)
		select {
		case <-r.done:
			return nil
		case <-time.After(time.Second):
			return errors.New("node_website_nginx_stop_failed")
		}
	}
}

func (r *Runtime) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.enabled.Store(false)
	return r.stop()
}

// SettingsFromConfig lets the agent resolve managed certificate paths before
// handing the private plan to nginx, without leaking website metadata to core.
func SettingsFromConfig(config []byte) (*Settings, error) {
	var value map[string]json.RawMessage
	if err := json.Unmarshal(config, &value); err != nil {
		return nil, err
	}
	if _, ok := value[ConfigKey]; !ok {
		return nil, nil
	}
	var settings Settings
	if err := json.Unmarshal(value[ConfigKey], &settings); err != nil {
		return nil, err
	}
	return &settings, settings.Validate()
}
