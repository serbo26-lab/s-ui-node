package core

// TrafficLogin is local to one inbound. An imported login can differ from
// the subscription name or match a different client's login on another port.
type TrafficLogin struct {
	Inbound string
	Login   string
}

type TrafficOwner struct {
	// Agents use an opaque traffic ledger key. The panel uses ID and CreatedAt.
	LedgerID  string
	ID        uint
	CreatedAt int64
	Name      string
}

type TrafficOwners map[TrafficLogin]TrafficOwner

// SetTrafficOwners takes ownership of an immutable index. Existing sessions
// continue writing to the counters selected when they were authenticated.
func (t *SessionTracker) SetTrafficOwners(next TrafficOwners) {
	t.access.Lock()
	defer t.access.Unlock()
	t.owners = next
	t.transitioning = nil
}

// Called with access held. Never guess the owner of an unknown or ambiguous
// panel login from the subscription name. Inbound totals remain available.
func (t *SessionTracker) trafficOwner(session *Session) (TrafficOwner, bool) {
	if session.User == "" {
		return TrafficOwner{}, false
	}
	if t.owners == nil {
		return TrafficOwner{Name: session.User}, true
	}
	owner := t.owners[TrafficLogin{Inbound: session.Inbound, Login: session.User}]
	return owner, owner.ID != 0 || owner.LedgerID != ""
}

// StageTrafficOwners marks only logins whose ownership changes while the
// runtime switches user lists. A new connection cannot span that window
// without an owner. SetTrafficOwners completes either commit or rollback.
func (t *SessionTracker) StageTrafficOwners(next TrafficOwners) TrafficOwners {
	t.access.Lock()
	defer t.access.Unlock()
	changed := make(map[TrafficLogin]struct{})
	for login, owner := range next {
		old, known := t.owners[login]
		if !known || old.LedgerID != owner.LedgerID || old.ID != owner.ID || old.CreatedAt != owner.CreatedAt {
			changed[login] = struct{}{}
		}
	}
	for login := range t.owners {
		if _, known := next[login]; !known {
			changed[login] = struct{}{}
		}
	}
	t.transitioning = changed
	return t.owners
}

// Protocol registries know logins, while the panel selects billing names.
// Keep each alias scoped to its inbound, even when it matches another owner's
// name. A nil result means this standalone core uses native logins directly.
func (t *SessionTracker) protocolLogins(tag string, users map[string]struct{}) map[string]map[string]struct{} {
	t.access.Lock()
	owners := t.owners // immutable after publication
	t.access.Unlock()
	if owners == nil {
		return nil
	}
	selected := make(map[string]map[string]struct{})
	for key, owner := range owners {
		if tag != "" && tag != key.Inbound {
			continue
		}
		if _, ok := users[owner.Name]; !ok || owner.Name == "" {
			continue
		}
		if selected[key.Inbound] == nil {
			selected[key.Inbound] = make(map[string]struct{})
		}
		selected[key.Inbound][key.Login] = struct{}{}
	}
	return selected
}
