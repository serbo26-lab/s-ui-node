package sub

import (
	"maps"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
)

const srPersonalPrefix = "personal."

// The record is already bound to this generation of this client. Its
// approval must not carry over to another client with the very same file.
// Never pass these rows through the external feed or WARP relay paths.
func (l *shadowrocketList) publishPersonal(client *model.Client) {
	f := l.filter
	for _, row := range l.personal {
		p := maps.Clone(row.Proxy)
		srProtectExitName(p)
		// Do not displace earlier named HOPs or EXITs. Reserve even a
		// filtered name, so a later duplicate cannot inherit its selector.
		l.reserveName(p)
		if !f.allowPersonal(client, row, p) {
			l.exclude("personal", srFilterDenied)
			continue
		}
		if p["amnezia-wg-option"] != nil && !l.personalAWG {
			l.personalAWG = true
			if f == nil || f.preview == nil {
				l.note("personal", "experimentalAWG")
			}
		}
		l.Proxies = append(l.Proxies, p)
	}
}

func (f *srFilterRun) allowPersonal(client *model.Client, row service.PersonalWGProxy, p map[string]any) bool {
	if !f.active() {
		return true
	}
	source := srPersonalPrefix + f.digest("personal-wg-v1", client.Id, client.CreatedAt, row.ID)
	r := f.rule(source, "direct", 0, p)
	// Bind both the operator's label and the effective selector. A
	// duplicate suffix may change without an edit to this profile.
	if row.Proxy["name"] != p["name"] {
		r.Signature = f.digest("personal-label", row.Proxy["name"], r.Signature)
	}
	allowed := f.permits(r) && !(f.enabled && f.restricted[r.Endpoint])
	f.record(r, p, srDecision(allowed), row.ID)
	return allowed
}

// A credential change, assignment, or removal need not touch the client
// or filter rows. Validate the snapshot last, even with filtering off.
func (l *shadowrocketList) personalCurrent(client *model.Client) bool {
	return service.PersonalWGCurrent(database.GetDB(), client, l.personal)
}
