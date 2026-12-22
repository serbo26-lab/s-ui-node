package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodecert"
)

type PanelRequest struct {
	Domain, Zone, Panel, Subscription, IP, Action string
	Profile                                       uint
}
type PanelCertificate struct {
	Domain, Zone, Cert, Key, Issuer, Failure string
	Profile                                  uint
	Issued, Expires, Next, Attempt           int64
	Auto, Pending                            bool
}

var panelLock sync.Mutex
var panelWake = make(chan struct{}, 1)
var errPanelState = errors.New("panel_certificate_invalid")

func panelRoot() string { return filepath.Join(config.GetDBFolderPath(), "panel-certificates") }

func panelDomain(domain string) bool {
	name, err := canonicalDomain(domain)
	return err == nil && name == domain && !strings.ContainsAny(name, "/\\:")
}

func readPanel(domain string) (PanelCertificate, error) {
	var item PanelCertificate
	if !panelDomain(domain) {
		return item, errPanelState
	}
	root, err := os.OpenRoot(panelRoot())
	if err != nil {
		return item, err
	}
	defer root.Close()
	b, err := root.ReadFile(domain + ".json")
	if err != nil {
		return item, err
	}
	if json.Unmarshal(b, &item) != nil || item.Domain != domain || !validZoneId(item.Zone) || item.Profile == 0 {
		return item, errPanelState
	}
	return item, nil
}

func PanelCertificates() ([]PanelCertificate, error) {
	rows := []PanelCertificate{}
	entries, err := os.ReadDir(panelRoot())
	if errors.Is(err, os.ErrNotExist) {
		return rows, nil
	}
	if err != nil {
		return nil, errPanelState
	}
	var stateErr error
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !panelDomain(name) {
			continue
		}
		row, err := readPanel(name)
		if err != nil {
			stateErr = errPanelState
			continue
		}
		rows = append(rows, row)
	}
	return rows, stateErr
}

func (p PanelCertificate) save() error {
	return nodecert.WriteJSON(panelRoot(), p.Domain+".json", p)
}

func activePanelZone(id uint, zone string) bool {
	rows, err := PanelCertificates()
	if err != nil {
		return true
	}
	for _, row := range rows {
		if (row.Auto || row.Pending) && row.Profile == id && (zone == "" || zone == row.Zone) {
			return true
		}
	}
	return false
}

func (p PanelCertificate) solver(ctx context.Context) (*panelSolver, error) {
	var profile model.NodeDNSProfile
	if err := database.GetDB().First(&profile, p.Profile).Error; err != nil {
		return nil, errPanelState
	}
	zone, err := profileZone(profile, p.Zone, p.Domain)
	if err != nil || zone.Name != p.Domain {
		return nil, errPanelState
	}
	if err := verifyResourceZone(ctx, profile, p.Zone, p.Domain); err != nil {
		return nil, err
	}
	return &panelSolver{resourceDNSSolver: resourceDNSSolver{profile: profile, zone: p.Zone}}, nil
}

func PanelOperation(ctx context.Context, r PanelRequest) error {
	if !panelLock.TryLock() {
		return errors.New("panel_certificate_busy")
	}
	defer panelLock.Unlock()
	if !panelDomain(r.Domain) || !validZoneId(r.Zone) || r.Profile == 0 {
		return errPanelState
	}
	if err := nodecert.PrivateDirectory(panelRoot(), "."); err != nil {
		return errPanelState
	}
	p, err := readPanel(r.Domain)
	if errors.Is(err, os.ErrNotExist) && r.Action == "issue" {
		p = PanelCertificate{Domain: r.Domain, Zone: r.Zone, Profile: r.Profile}
	} else if err != nil || p.Pending || p.Zone != r.Zone || (p.Profile != r.Profile && (p.Auto || r.Action != "enable")) {
		return errPanelState
	}
	if err := p.change(ctx, r); err != nil {
		return err
	}
	if p.save() != nil {
		return errPanelState
	}
	select {
	case panelWake <- struct{}{}:
	default:
	}
	return nil
}

func (p *PanelCertificate) change(ctx context.Context, r PanelRequest) error {
	switch r.Action {
	case "enable", "disable":
		p.Auto = r.Action == "enable"
		if p.Auto {
			p.Profile = r.Profile
			if _, err := p.solver(ctx); err != nil {
				return errors.New("panel_certificate_dns")
			}
		}
	case "issue", "renew":
		if (r.Action == "issue") != (p.Cert == "") || p.Attempt+300 > time.Now().Unix() {
			return errPanelState
		}
		if r.Action == "issue" {
			rows, err := panelAddresses(r)
			if err != nil {
				return err
			}
			solver, err := p.solver(ctx)
			if err != nil {
				return errors.New("panel_certificate_dns")
			}
			if err = solver.addresses(ctx, rows); err != nil {
				return errPanelDNS
			}
			p.Auto = true
		}
		p.Pending = true
		p.Failure = ""
	default:
		return errPanelState
	}
	return nil
}

func RunPanelCertificates(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		processPanelCertificates(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-panelWake:
		}
	}
}
func processPanelCertificates(ctx context.Context) {
	if !panelLock.TryLock() {
		return
	}
	defer panelLock.Unlock()
	items, _ := PanelCertificates()
	for _, p := range items {
		now := time.Now().Unix()
		if ctx.Err() != nil {
			return
		}
		if !p.Pending && (!p.Auto || p.Next > now) {
			continue
		}
		// Persist the retry deadline before contacting the CA, including across restarts.
		if p.Pending && p.Attempt+300 > now {
			continue
		}
		p.Pending = true
		p.Attempt = now
		p.Next = now + 21600
		if p.save() != nil {
			continue
		}
		p.Failure = p.issue(ctx)
		p.Pending = false
		if p.save() != nil {
			return
		}
	}
}

func panelAccount() (string, error) {
	path := filepath.Join(panelRoot(), "account.key")
	data, err := os.ReadFile(path)
	if !errors.Is(err, os.ErrNotExist) {
		var k string
		if err == nil {
			err = json.Unmarshal(data, &k)
		}
		return k, err
	}
	key, err := nodecert.NewAccountKey()
	if err != nil {
		return "", err
	}
	return key, nodecert.WriteJSON(panelRoot(), "account.key", key)
}

func (p *PanelCertificate) issue(parent context.Context) string {
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	solver, err := p.solver(ctx)
	if err != nil {
		return "dns"
	}
	key, err := panelAccount()
	if err != nil {
		return "storage"
	}
	bundle, err := nodecert.IssueWildcard(ctx, key, p.Domain, solver)
	if err != nil {
		return "acme"
	}
	leaf, err := nodecert.LeafPEM(bundle)
	if err != nil || !slices.Contains(leaf.DNSNames, "*."+p.Domain) {
		return "invalid"
	}
	meta, err := nodecert.Install(panelRoot(), bundle, p.Domain, nil)
	if err != nil {
		return "invalid"
	}
	if p.publish(meta) != nil {
		return "storage"
	}
	p.Issuer = leaf.Issuer.CommonName
	return ""
}

func (p *PanelCertificate) publish(meta nodecert.Metadata) error {
	root, err := filepath.Abs(panelRoot())
	if err != nil {
		return err
	}
	link := filepath.Join(root, p.Domain+".current")
	temp, err := os.MkdirTemp(root, ".switch-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	next := filepath.Join(temp, "next")
	if err = os.Symlink(filepath.Dir(meta.CertificatePath), next); err != nil {
		return err
	}
	if err = os.Rename(next, link); err != nil {
		return err
	}
	p.Cert = filepath.Join(link, filepath.Base(meta.CertificatePath))
	p.Key = filepath.Join(link, filepath.Base(meta.KeyPath))
	p.Issued, p.Expires = meta.NotBefore, meta.NotAfter
	p.Next = p.Expires - (p.Expires-p.Issued)/3
	return nil
}
