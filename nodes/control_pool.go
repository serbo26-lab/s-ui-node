package nodes

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
)

var errControlStopped = errors.New("node_control_stopped")
var errControlBackoff = errors.New("node_control_backoff")

type controlIdentity struct {
	database *gorm.DB
	digest   [32]byte
}
type controlFailure struct {
	identity controlIdentity
	attempts uint
	until    time.Time
}
type pooledControl struct {
	identity   controlIdentity
	ready      chan struct{}
	cancel     context.CancelFunc
	ssh        *ssh.Client
	client     *http.Client
	transport  *http.Transport
	err        error
	connected  time.Time
	generation uint64
}
type controlPool struct {
	mu          sync.Mutex
	entries     map[uint]*pooledControl
	failures    map[uint]controlFailure
	closed      bool
	newLifetime func() (context.Context, context.CancelFunc)
	dial        func(context.Context, *model.NodeInstallation, string) (*ssh.Client, error)
}

func newControlPool(parent context.Context, dial func(context.Context, *model.NodeInstallation, string) (*ssh.Client, error)) *controlPool {
	return &controlPool{entries: map[uint]*pooledControl{}, failures: map[uint]controlFailure{}, dial: dial,
		newLifetime: func() (context.Context, context.CancelFunc) { return context.WithCancel(parent) }}
}

func connectionIdentity(node model.Node, install model.NodeInstallation) controlIdentity {
	// This hash is never logged. Include every credential/target boundary, not
	// the draft protocol settings that can change over the same connection.
	body, _ := json.Marshal([]string{fmt.Sprint(node.Id, node.ManagementGeneration), node.Address, node.ControlEpoch,
		node.ControlCA, node.ControlCertificate, node.ControlKey, install.IP, fmt.Sprint(install.SSHPort), install.SSHUser,
		install.HostKey, install.PrivateKey, install.OwnerID, install.BootstrapID, fmt.Sprint(install.ControlPort, install.HostProtocol), install.RemovalState})
	return controlIdentity{database: database.GetDB(), digest: sha256.Sum256(body)}
}

func (p *controlPool) get(ctx context.Context, node model.Node, install model.NodeInstallation) (*pooledControl, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if install.RemovalState != "" {
		p.invalidate(node.Id)
		return nil, errors.New("node_removal_pending")
	}
	identity := connectionIdentity(node, install)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errControlStopped
	}
	e := p.entries[node.Id]
	if e != nil && e.identity.database == identity.database && e.generation > node.ManagementGeneration {
		p.mu.Unlock()
		return nil, errors.New("management_target_changed")
	}
	if e != nil && e.identity != identity {
		delete(p.entries, node.Id)
		e.stop()
		e = nil
	}
	if e == nil {
		if f := p.failures[node.Id]; f.identity == identity && time.Now().Before(f.until) {
			p.mu.Unlock()
			return nil, errControlBackoff
		}
		lifetime, cancel := p.newLifetime()
		e = &pooledControl{identity: identity, generation: node.ManagementGeneration, ready: make(chan struct{}), cancel: cancel}
		p.entries[node.Id] = e
		go p.open(lifetime, node, install, e)
	}
	p.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-e.ready:
	}
	if e.err != nil {
		return nil, e.err
	}
	p.mu.Lock()
	current := !p.closed && p.entries[node.Id] == e
	p.mu.Unlock()
	if !current {
		return nil, errControlStopped
	}
	return e, nil
}

func managedControlEntry(ctx context.Context, node model.Node) (*pooledControl, *model.NodeInstallation, error) {
	db := database.GetDB()
	var current model.Node
	if err := db.Select("id", "address", "management_generation", "control_epoch", "control_ca", "control_certificate", "control_key").First(&current, node.Id).Error; err != nil {
		return nil, nil, err
	}
	if current.ManagementGeneration != node.ManagementGeneration || current.ControlEpoch != node.ControlEpoch || current.Address != node.Address || current.ControlCA != node.ControlCA || current.ControlCertificate != node.ControlCertificate || current.ControlKey != node.ControlKey {
		return nil, nil, errors.New("management_target_changed")
	}
	var install model.NodeInstallation
	if err := db.First(&install, whereNodeID, node.Id).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, err
	}
	if install.PrivateKey != "" && install.HostProtocol != 1 {
		return nil, nil, errHostAccessRequired
	}
	pool, err := currentControlPool()
	if err != nil {
		return nil, nil, err
	}
	entry, err := pool.get(ctx, node, install)
	return entry, &install, err
}

func (p *controlPool) open(ctx context.Context, node model.Node, install model.NodeInstallation, e *pooledControl) {
	e.client, e.transport, e.err = newControlHTTP(ctx, node)
	if e.err == nil && install.PrivateKey != "" {
		e.ssh, e.err = p.dial(ctx, &install, "")
		if e.err == nil {
			e.transport.DialContext = hostControlDial(e.ssh)
		}
	}
	if e.err == nil {
		e.err = ctx.Err()
	}
	if e.err != nil {
		p.failed(node.Id, e)
		close(e.ready)
		e.close()
		return
	}
	stop := context.AfterFunc(ctx, e.close)
	e.connected = time.Now()
	close(e.ready)
	if e.ssh == nil {
		return
	}
	go func() { _ = e.ssh.Wait(); p.failed(node.Id, e); e.cancel(); stop() }()
	keepControlSSH(ctx, e.ssh)
}

func newControlHTTP(lifetime context.Context, node model.Node) (*http.Client, *http.Transport, error) {
	cert, err := tls.X509KeyPair([]byte(node.ControlCertificate), []byte(node.ControlKey))
	if err != nil {
		return nil, nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(node.ControlCA)) {
		return nil, nil, errors.New("invalid_control_ca")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{cert}},
		TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 90 * time.Second, MaxIdleConns: 16, MaxIdleConnsPerHost: 4, MaxConnsPerHost: 4}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if err := lifetime.Err(); err != nil {
			return nil, err
		}
		dialCtx, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(lifetime, cancel)
		defer func() { stop(); cancel() }()
		conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(dialCtx, network, address)
		if err != nil {
			return nil, err
		}
		return &lifetimeConnection{Conn: conn, stop: context.AfterFunc(lifetime, func() { _ = conn.Close() })}, nil
	}
	guard := &controlRoundTripper{lifetimeErr: lifetime.Err, transport: transport}
	client := &http.Client{Transport: guard, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return client, transport, nil
}

type controlRoundTripper struct {
	lifetimeErr  func() error
	transport    http.RoundTripper
	usageReceipt atomic.Pointer[string]
}

func (c *controlRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	if err := c.lifetimeErr(); err != nil {
		return nil, err
	}
	return c.transport.RoundTrip(request)
}

type lifetimeConnection struct {
	net.Conn
	stop func() bool
}

func (c *lifetimeConnection) Close() error { c.stop(); return c.Conn.Close() }

func (e *pooledControl) close() {
	if e.transport != nil {
		e.transport.CloseIdleConnections()
	}
	if e.ssh != nil {
		_ = e.ssh.Close()
	}
}

func (e *pooledControl) stop() {
	e.cancel()
	select {
	case <-e.ready:
		e.close()
	default:
	}
}

func (p *controlPool) failed(id uint, e *pooledControl) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries[id] != e {
		return
	}
	delete(p.entries, id)
	f := p.failures[id]
	if f.identity != e.identity || (!e.connected.IsZero() && time.Since(e.connected) > time.Minute) {
		f = controlFailure{identity: e.identity}
	}
	f.attempts++
	f.until = time.Now().Add(time.Second * time.Duration(1<<min(f.attempts-1, 5)))
	p.failures[id] = f
}

func (p *controlPool) invalidate(id uint) {
	p.mu.Lock()
	e := p.entries[id]
	delete(p.entries, id)
	delete(p.failures, id)
	p.mu.Unlock()
	if e != nil {
		e.stop()
	}
}

func (p *controlPool) close() {
	p.mu.Lock()
	p.closed = true
	entries := p.entries
	p.entries = map[uint]*pooledControl{}
	p.failures = map[uint]controlFailure{}
	p.mu.Unlock()
	for _, e := range entries {
		e.stop()
	}
}

func keepControlSSH(ctx context.Context, client *ssh.Client) {
	defer client.Close()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		reply := make(chan error, 1)
		go func() { _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); reply <- err }()
		timer := time.NewTimer(10 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			return
		case err := <-reply:
			timer.Stop()
			if err != nil {
				return
			}
		}
	}
}
