package nodehost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"regexp"
	"time"
)

type Listener struct {
	Network string `json:"network"`
	Port    int    `json:"port"`
}

type ListenersRequest struct {
	Probes        []Listener `json:"probes"`
	FixedTCPPorts []int      `json:"fixed_tcp_ports"`
}

type FirewallRequest struct {
	Listeners   []Listener `json:"listeners"`
	Certificate bool       `json:"certificate"`
	Confirmed   bool       `json:"confirmed"`
	Generation  uint64     `json:"generation"`
	Revision    uint64     `json:"revision"`
	Policy      uint64     `json:"policy"`
}

type UpgradeRequest struct {
	Action string `json:"action"`
	Digest string `json:"sha256"`
}

type CertificateRequest struct {
	CA          string `json:"ca"`
	Certificate string `json:"certificate"`
	Key         string `json:"key"`
}

type RebootRequest struct {
	RequestKey  string `json:"request_key"`
	RequestedAt int64  `json:"requested_at"`
}

func validListeners(rows []Listener) bool {
	if len(rows) > 1024 {
		return false
	}
	for _, row := range rows {
		if row.Port < 1 || row.Port > 65535 || (row.Network != "tcp" && row.Network != "udp") {
			return false
		}
	}
	return true
}

// Selectors are exact tokens, never interpreted as shell commands or flags.
func validOperation(selector string) bool {
	switch selector {
	case Prefix + "control", Prefix + "info", Prefix + "listeners", Prefix + "firewall", Prefix + "upload", Prefix + "upgrade", Prefix + "control-certificate", Prefix + "retire", Prefix + "uninstall", Prefix + "reboot", Prefix + "website":
		return true
	}
	return false
}

func Run(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	if len(args) != 1 || !validOperation(args[0]) || os.Geteuid() != 0 {
		return errScope
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	c, err := loadConfig(executable)
	if err != nil {
		return err
	}
	if args[0] == Prefix+"control" {
		return proxy(ctx, c.ControlPort, input, output)
	}
	operationTimeout := 2 * time.Minute
	if args[0] == Prefix+"website" {
		operationTimeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	stop := context.AfterFunc(ctx, func() {
		if closer, ok := input.(io.Closer); ok {
			_ = closer.Close()
		}
	})
	defer stop()
	unlock, err := lockScope(ctx, c)
	if err != nil {
		return err
	}
	defer unlock()
	return operation(ctx, c, args[0], input, output)
}

func operation(ctx context.Context, c Config, selector string, input io.Reader, output io.Writer) error {
	params := map[string]any{"id": c.NodeID, "owner": c.Owner, "control_port": c.ControlPort, "bootstrap_id": c.BootstrapID, "ssh_uid": c.SSHUID, "authorized_key": c.AuthorizedKey}
	var script string
	switch selector {
	case Prefix + "website":
		if err := decode(input, &struct{}{}); err != nil {
			return err
		}
		script = InstallWebsitePython
	case Prefix + "info":
		if err := decode(input, &struct{}{}); err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(map[string]any{"protocol": 1, "maintenance": 1, "website": 1, "id": c.NodeID, "owner": c.Owner, "control_port": c.ControlPort, "bootstrap_id": c.BootstrapID})
	case Prefix + "reboot":
		if err := rebootParams(input, params); err != nil {
			return err
		}
		script = RebootPython
	case Prefix + "listeners":
		if err := listenersParams(input, params); err != nil {
			return err
		}
		script = InspectionPython
	case Prefix + "firewall":
		if err := firewallParams(c, input, params); err != nil {
			return err
		}
		script = FirewallPython + HostHeader + `
if p['certificate']:name+='-http01'
configure_node_firewall(p['listeners'],name,p['confirmed'],version=p['version'])
print(json.dumps({'configured':True}))
`
	case Prefix + "upgrade":
		if err := upgradeParams(input, params); err != nil {
			return err
		}
		script = UpgradePython
	case Prefix + "upload":
		return upload(c, input, output)
	case Prefix + "control-certificate":
		var r CertificateRequest
		if err := decode(input, &r); err != nil {
			return err
		}
		if err := validCertificate(r); err != nil {
			return err
		}
		return installCertificate(ctx, c, r, output)
	case Prefix + "retire", Prefix + "uninstall":
		if err := decode(input, &struct{}{}); err != nil {
			return err
		}
		script = FirewallPython + RetirePython
		if selector == Prefix+"uninstall" {
			script += UninstallPython
		}
	default:
		return errScope
	}
	return runPython(ctx, script, params, output)
}

type boundedOutput struct{ bytes.Buffer }

func rebootParams(input io.Reader, params map[string]any) error {
	var r RebootRequest
	if err := decode(input, &r); err != nil {
		return err
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9_-]{16,96}$`).MatchString(r.RequestKey) || r.RequestedAt <= 0 {
		return errScope
	}
	params["request_key"], params["requested_at"] = r.RequestKey, r.RequestedAt
	return nil
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 1<<20 {
		return 0, errors.New("host response too large")
	}
	return b.Buffer.Write(p)
}

func runPython(ctx context.Context, script string, params map[string]any, output io.Writer) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-c", script)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8"}
	cmd.Stdin = bytes.NewReader(body)
	var result boundedOutput
	cmd.Stdout = &result
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return errors.New("host operation failed")
	}
	_, err = io.Copy(output, &result)
	return err
}

func proxy(ctx context.Context, port int, input io.Reader, output io.Writer) error {
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	done := make(chan struct{})
	go func() { _, _ = io.Copy(conn, input); _ = conn.(*net.TCPConn).CloseWrite(); close(done) }()
	_, err = io.Copy(output, conn)
	_ = conn.Close()
	// The process owns stdin; closing it also releases the copying goroutine.
	if closer, ok := input.(io.Closer); ok {
		_ = closer.Close()
	}
	<-done
	return err
}

func listenersParams(input io.Reader, params map[string]any) error {
	var r ListenersRequest
	if err := decode(input, &r); err != nil {
		return err
	}
	if !validListeners(r.Probes) || len(r.FixedTCPPorts) > 1024 {
		return errScope
	}
	for _, port := range r.FixedTCPPorts {
		if port < 1 || port > 65535 {
			return errScope
		}
	}
	params["probes"], params["fixed_tcp_ports"] = r.Probes, r.FixedTCPPorts

	return nil
}

func firewallParams(c Config, input io.Reader, params map[string]any) error {
	var r FirewallRequest
	if err := decode(input, &r); err != nil {
		return err
	}
	if !validListeners(r.Listeners) {
		return errScope
	}
	if r.Certificate {
		for _, row := range r.Listeners {
			if row.Port != 80 || row.Network != "tcp" {
				return errScope
			}
		}
	}
	params["listeners"], params["confirmed"], params["certificate"] = r.Listeners, r.Confirmed, r.Certificate
	params["version"] = map[string]any{"operation": c.BootstrapID, "generation": r.Generation, "revision": r.Revision, "policy": r.Policy}

	return nil
}

func upgradeParams(input io.Reader, params map[string]any) error {
	var r UpgradeRequest
	if err := decode(input, &r); err != nil {
		return err
	}
	switch r.Action {
	case "inspect", "activate", "confirm", "rollback":
	default:
		return errScope
	}
	if r.Action != "inspect" && !digestPattern.MatchString(r.Digest) {
		return errScope
	}
	params["action"], params["sha256"] = r.Action, r.Digest

	return nil
}
