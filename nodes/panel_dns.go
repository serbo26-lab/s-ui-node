package nodes

import (
	"context"
	"errors"
	"net/netip"
	"net/url"

	"strings"
	"sync"
	"time"

	"github.com/mholt/acmez/v3/acme"
)

var errPanelDNS = errors.New("panel_dns_conflict")

type panelSolver struct {
	resourceDNSSolver
	mu      sync.Mutex
	created map[string]resourceRecord
}

func (s *panelSolver) path() string { return cloudflareZonesPath + s.zone + "/dns_records" }

func (s *panelSolver) create(ctx context.Context, r resourceRecord) (resourceRecord, error) {
	var ack resourceRecord
	body := map[string]any{"name": r.Name, "type": r.Type, "content": r.Content, "ttl": 60, "proxied": false}
	if err := cfResource(ctx, s.profile, "POST", s.path(), body, &ack); err != nil {
		return ack, err
	}
	if !validZoneId(ack.Id) || ack.Name != r.Name || ack.Type != r.Type || strings.Trim(ack.Content, "\"") != r.Content {
		return ack, errPanelDNS
	}
	return ack, nil
}

// The apex and wildcard challenges can share one TXT name. Never replace
// existing records and remove only the ID created for this token.
func (s *panelSolver) Present(ctx context.Context, c acme.Challenge) error {
	name := c.DNS01TXTRecordName()
	if _, err := profileZone(s.profile, s.zone, strings.TrimPrefix(name, "_acme-challenge.")); err != nil {
		return err
	}
	ack, err := s.create(ctx, resourceRecord{Name: name, Type: "TXT", Content: c.DNS01KeyAuthorization()})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.created == nil {
		s.created = map[string]resourceRecord{}
	}
	s.created[c.Token] = ack
	return nil
}

func (s *panelSolver) CleanUp(ctx context.Context, c acme.Challenge) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.created[c.Token]
	if !ok {
		return nil
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	path := s.path() + "/" + record.Id
	var current resourceRecord
	err := cfResource(cleanup, s.profile, "GET", path, nil, &current)
	if errors.Is(err, errDNSRecordMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.Name != record.Name || current.Content != record.Content || current.Type != "TXT" {
		return errPanelDNS
	}
	return cfResource(cleanup, s.profile, "DELETE", path, nil, nil)
}

func panelAddresses(req PanelRequest) ([]resourceRecord, error) {
	var rows []resourceRecord
	for _, label := range []string{req.Panel, req.Subscription} {
		if label == "" {
			continue
		}
		ip, err := netip.ParseAddr(req.IP)
		if !validNodeDNSLabel(label) || len(label)+len(req.Domain) > 252 || err != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() {
			return nil, errPanelDNS
		}
		kind := "A"
		if ip.Is6() {
			kind = "AAAA"
		}
		name := strings.ToLower(label) + "." + req.Domain
		if len(rows) == 0 || rows[0].Name != name {
			rows = append(rows, resourceRecord{Name: name, Type: kind, Content: ip.String()})
		}
	}
	return rows, nil
}

func (s *panelSolver) addresses(ctx context.Context, rows []resourceRecord) error {
	var missing []resourceRecord
	for _, row := range rows {
		var existing []resourceRecord
		if err := cfResource(ctx, s.profile, "GET", s.path()+"?name="+url.QueryEscape(row.Name), nil, &existing); err != nil {
			return err
		}
		if len(existing) == 0 {
			missing = append(missing, row)
			continue
		}
		if len(existing) != 1 || existing[0].Type != row.Type || existing[0].Content != row.Content {
			return errPanelDNS
		}
	}
	for _, row := range missing {
		if _, err := s.create(ctx, row); err != nil {
			return err
		}
	}
	return nil
}
