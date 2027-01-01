package engine

import (
	"errors"
	"maps"
	"net/netip"
	"slices"
	"sync"
	"time"
)

type Policy struct {
	Limit   uint32
	Sources []string
}

// Observation contains ages measured by the source's monotonic clock. AttemptAge
// is separate: a denied request must not appear as successfully flowing traffic.
type Observation struct {
	Client           string
	Address          netip.Addr
	FirstActivityAge *time.Duration
	ActivityAge      *time.Duration
	AttemptAge       *time.Duration
}

type Snapshot struct {
	Source            string
	Boot              string
	Sequence          uint64
	Complete          bool
	IncompleteClients []string
	Entries           []Observation
}

type Result struct {
	// Sources lists the fresh reports used in this decision. Complete refers
	// to their contents. An empty set cannot authorize a decision.
	Sources  []string
	Limit    uint32
	Complete bool
	Active   int
	Allowed  []netip.Prefix
	Denied   []netip.Prefix
	Checking bool
}

type source struct {
	boot        string
	sequence    uint64
	received    time.Time
	complete    bool
	unavailable bool
	incomplete  map[string]bool
	entries     map[string]map[netip.Prefix]sample
}

type sample struct {
	first    time.Time
	activity time.Time
	attempt  time.Time
}

type candidate struct {
	first    time.Time
	activity time.Time
	attempt  time.Time
}

type clientState struct {
	sources      []string
	known        map[netip.Prefix]candidate
	allowed      map[netip.Prefix]bool
	window       time.Time
	witnesses    map[netip.Prefix]time.Time
	confirmation map[netip.Prefix]time.Time
	restricted   bool
	provisional  netip.Prefix
}

// Engine is owned by the coordinator. It performs no I/O and is never called
// for each forwarded packet. A full snapshot replaces one source's old picture.
type Engine struct {
	mu       sync.Mutex
	profile  Profile
	policies map[string]Policy
	sources  map[string]*source
	clients  map[string]*clientState
}

func New(profile Profile) (*Engine, error) {
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	return &Engine{profile: profile, policies: map[string]Policy{},
		sources: map[string]*source{}, clients: map[string]*clientState{}}, nil
}

func (e *Engine) SetPolicies(policies map[string]Policy) {
	e.mu.Lock()
	defer e.mu.Unlock()
	current := make(map[string]Policy, len(policies))
	for id, policy := range policies {
		policy.Sources = slices.Clone(policy.Sources)
		slices.Sort(policy.Sources)
		policy.Sources = slices.Compact(policy.Sources)
		current[id] = policy
		old, exists := e.policies[id]
		if !exists || !slices.Equal(old.Sources, policy.Sources) {
			delete(e.clients, id)
		} else if old.Limit != policy.Limit {
			e.restartTransition(id)
		}
	}
	for id := range e.clients {
		if _, exists := current[id]; !exists {
			delete(e.clients, id)
		}
	}
	e.policies = current
	e.pruneSources()
}

// Sources no longer covered by any policy have no recoverable state.
func (e *Engine) pruneSources() {
	used := map[string]bool{}
	for _, policy := range e.policies {
		for _, name := range policy.Sources {
			used[name] = true
		}
	}
	maps.DeleteFunc(e.sources, func(name string, _ *source) bool { return !used[name] })
}

// A new limit needs a fresh confirmation, but the same sources can keep
// their admission order. updateClient drops expired addresses before use.
func (e *Engine) restartTransition(id string) {
	if state := e.clients[id]; state != nil {
		e.clients[id] = &clientState{known: state.known, allowed: state.allowed, sources: state.sources}
	}
}

// SetSource is called only after the transport authenticates the current boot.
// It returns true if the caller needs to discard a previous acknowledgement.
func (e *Engine) SetSource(id, boot string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if old := e.sources[id]; old != nil {
		if old.boot == boot {
			return false
		}
		e.forgetSourceClients(id)
	}
	e.sources[id] = &source{boot: boot}
	return true
}

func (e *Engine) RemoveSource(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	// A failed poll invalidates coverage immediately. Keep the watermark
	// to reject replays and bound recovery by the last successful request.
	if s := e.sources[id]; s != nil {
		s.unavailable = true
		s.entries = nil
	}
}

func (e *Engine) forgetSourceClients(source string) {
	// A returning peer must not restart a transition that continued on
	// other sources while the peer was offline.
	for id, state := range e.clients {
		if slices.Contains(state.sources, source) {
			delete(e.clients, id)
		}
	}
}

// Accept uses the request start as its conservative observation time. Response
// transit cannot make old activity look newer. Invalid snapshots change nothing.
func (e *Engine) Accept(snapshot Snapshot, requested, received time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sources[snapshot.Source]
	if s == nil || s.boot == "" || snapshot.Boot != s.boot || snapshot.Sequence == 0 || snapshot.Sequence <= s.sequence {
		return errors.New("unrecognized IP observation sequence")
	}
	if requested.IsZero() || received.Before(requested) || received.Sub(requested) >= e.profile.Freshness {
		return errors.New("expired IP observation response")
	}
	if len(snapshot.Entries) > e.profile.MaxEntries || len(snapshot.IncompleteClients) > e.profile.MaxEntries {
		return errors.New("IP observation limit exceeded")
	}
	entries, incomplete, err := parseSnapshot(snapshot, requested)
	if err != nil {
		return err
	}
	if s.unavailable && !recent(s.received, received, e.profile.Freshness) {
		e.forgetSourceClients(snapshot.Source)
	}
	s.sequence, s.received, s.complete, s.entries = snapshot.Sequence, requested, snapshot.Complete, entries
	s.incomplete, s.unavailable = incomplete, false
	return nil
}

func parseSnapshot(snapshot Snapshot, requested time.Time) (map[string]map[netip.Prefix]sample, map[string]bool, error) {
	entries := make(map[string]map[netip.Prefix]sample)
	incomplete := make(map[string]bool, len(snapshot.IncompleteClients))
	for _, id := range snapshot.IncompleteClients {
		if id == "" {
			return nil, nil, errors.New("invalid incomplete IP observation client")
		}
		incomplete[id] = true
	}
	for _, entry := range snapshot.Entries {
		address, err := Address(entry.Address)
		if err != nil || entry.Client == "" || !entry.validTiming() {
			return nil, nil, errors.New("invalid IP observation")
		}
		if entry.ActivityAge == nil && entry.AttemptAge == nil {
			continue
		}
		storeObservation(entries, entry, address, requested)
	}
	return entries, incomplete, nil
}

func storeObservation(entries map[string]map[netip.Prefix]sample, entry Observation, address netip.Prefix, requested time.Time) {
	client := entries[entry.Client]
	if client == nil {
		client = map[netip.Prefix]sample{}
		entries[entry.Client] = client
	}
	v := client[address]
	if entry.FirstActivityAge != nil {
		v.first = earlier(v.first, requested.Add(-*entry.FirstActivityAge))
	}
	if entry.ActivityAge != nil {
		v.activity = later(v.activity, requested.Add(-*entry.ActivityAge))
	}
	if entry.AttemptAge != nil {
		v.attempt = later(v.attempt, requested.Add(-*entry.AttemptAge))
	}
	client[address] = v
}

func (o Observation) validTiming() bool {
	if !validAge(o.ActivityAge) || !validAge(o.AttemptAge) {
		return false
	}
	return o.FirstActivityAge == nil || o.ActivityAge != nil && *o.FirstActivityAge >= *o.ActivityAge
}

func validAge(age *time.Duration) bool { return age == nil || *age >= 0 }

func earlier(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func recent(at, now time.Time, age time.Duration) bool {
	return !at.IsZero() && !at.After(now) && now.Sub(at) < age
}

func (e *Engine) Evaluate(id string, now time.Time) Result {
	e.mu.Lock()
	defer e.mu.Unlock()
	policy, exists := e.policies[id]
	result := Result{Limit: policy.Limit}
	if !exists || len(policy.Sources) == 0 {
		return result
	}
	result.Sources = e.reportingSources(policy.Sources, now)
	current, complete := e.observations(id, result.Sources, now)
	result.Complete = complete
	for _, value := range current {
		if recent(value.activity, now, e.profile.Activity) {
			result.Active++
		}
	}
	if !complete {
		// No fresh source, or a responding collector explicitly reported
		// incomplete data. Never turn either condition into a confirmed zero.
		if len(result.Sources) > 0 || !e.canResume(id, now) {
			delete(e.clients, id)
		}
		return result
	}
	state := e.updateClient(id, current, now)
	state.sources = append(state.sources[:0], result.Sources...)
	addresses := sortedCandidates(state.known)
	if uint64(result.Active) < uint64(policy.Limit) && uint64(len(addresses)) > uint64(policy.Limit) {
		// Leave vacant slots to runtime admission. Repeated handshakes or
		// denied retries must not hold or refill them without useful traffic.
		addresses = slices.DeleteFunc(addresses, func(addr netip.Prefix) bool {
			return state.known[addr].activity.IsZero()
		})
	}
	limit := int(min(uint64(policy.Limit), uint64(len(addresses))))
	if policy.Limit == 0 {
		limit = len(addresses)
	}
	keep := retainAllowed(state.allowed, addresses, limit)
	if len(addresses) <= limit {
		state.window = time.Time{}
		state.witnesses, state.confirmation = nil, nil
		state.restricted = false
		state.provisional = netip.Prefix{}
		state.allowed = keep
		result.Allowed = prefixKeys(keep)
		return result
	}
	confirmed := e.transition(state, addresses, keep, now)
	return finishDecision(state, addresses, keep, limit, confirmed, result)
}

func (e *Engine) transition(state *clientState, addresses []netip.Prefix, keep map[netip.Prefix]bool, now time.Time) bool {
	if state.window.IsZero() {
		state.window = now
		state.witnesses = activityTimes(state.known)
		for _, addr := range addresses {
			if !keep[addr] {
				state.provisional = addr
				break
			}
		}
	}
	elapsed := now.Sub(state.window)
	if !state.restricted && elapsed >= e.profile.Transition-e.profile.Confirmation {
		state.recordConfirmation()
	}
	confirmed := state.restricted || elapsed >= e.profile.Transition && state.confirmed()
	state.restricted = confirmed
	return confirmed
}

func finishDecision(state *clientState, addresses []netip.Prefix, keep map[netip.Prefix]bool, limit int, confirmed bool, result Result) Result {
	result.Checking = !confirmed
	for _, address := range addresses {
		if keep[address] {
			continue
		}
		if !confirmed && address == state.provisional {
			// One provisional address per incident; retries do not restart it.
			keep[address] = true
			continue
		}
		result.Denied = append(result.Denied, address)
	}
	state.allowed = retainAllowed(state.allowed, addresses, limit)
	result.Allowed = prefixKeys(keep)
	return result
}

// Only transport loss and expired reports reduce the participating set.
// A live report with ambiguous attribution still suspends the affected client.
func (e *Engine) reportingSources(names []string, now time.Time) []string {
	reporting := make([]string, 0, len(names))
	for _, name := range names {
		s := e.sources[name]
		if s != nil && !s.unavailable && recent(s.received, now, e.profile.Freshness) {
			reporting = append(reporting, name)
		}
	}
	return reporting
}

// During a brief gap retain the last usable transition, even if a different
// node was already offline when that transition began.
func (e *Engine) canResume(id string, now time.Time) bool {
	state := e.clients[id]
	if state == nil {
		return false
	}
	for _, name := range state.sources {
		if s := e.sources[name]; s != nil && recent(s.received, now, e.profile.Freshness) {
			return true
		}
	}
	return false
}

func (e *Engine) observations(id string, sources []string, now time.Time) (map[netip.Prefix]sample, bool) {
	current := map[netip.Prefix]sample{}
	complete := len(sources) > 0
	for _, name := range sources {
		s := e.sources[name]
		if !s.complete || s.incomplete[id] {
			complete = false
			continue
		}
		for address, value := range s.entries[id] {
			if !recent(value.activity, now, e.profile.Activity) && !recent(value.attempt, now, e.profile.Activity) {
				continue
			}
			old := current[address]
			if recent(value.activity, now, e.profile.Activity) {
				old.activity = later(old.activity, value.activity)
				old.first = earlier(old.first, value.first)
			}
			old.attempt = later(old.attempt, value.attempt)
			current[address] = old
		}
	}
	return current, complete
}

func (e *Engine) updateClient(id string, current map[netip.Prefix]sample, now time.Time) *clientState {
	state := e.clients[id]
	if state == nil {
		state = &clientState{known: map[netip.Prefix]candidate{}, allowed: map[netip.Prefix]bool{}}
		e.clients[id] = state
	}
	for addr := range state.known {
		if _, ok := current[addr]; !ok {
			delete(state.known, addr)
			delete(state.allowed, addr)
		}
	}
	for addr, value := range current {
		old, exists := state.known[addr]
		newActivity := old.activity.IsZero() && !value.activity.IsZero()
		if !exists || newActivity || value.first.Sub(old.activity) >= e.profile.Activity {
			// A mere attempt cannot establish priority over useful traffic.
			old.first = now
			if !value.first.IsZero() {
				old.first = value.first
			}
			delete(state.allowed, addr)
		}
		if value.activity.IsZero() {
			delete(state.allowed, addr)
		}
		old.activity, old.attempt = value.activity, value.attempt
		state.known[addr] = old
	}
	return state
}

// Polls finish independently. At the start of confirmation some addresses
// may still have the same observation as at the start of the transition.
// Keep each address's first advance and require another one before denial.
func (state *clientState) recordConfirmation() {
	if state.confirmation == nil {
		state.confirmation = make(map[netip.Prefix]time.Time)
	}
	for addr, initial := range state.witnesses {
		activity := state.known[addr].activity
		if state.confirmation[addr].IsZero() && activity.After(initial) {
			state.confirmation[addr] = activity
		}
	}
}

func (state *clientState) confirmed() bool {
	count := 0
	for addr, observed := range state.confirmation {
		if state.known[addr].activity.After(observed) {
			count++
		}
	}
	// An incident can be confirmed only by fresh traffic from more than the
	// number of retained slots; repeated denied attempts are not traffic.
	return count > len(state.allowed)
}

func sortedCandidates(values map[netip.Prefix]candidate) []netip.Prefix {
	keys := slices.Collect(maps.Keys(values))
	slices.SortFunc(keys, func(a, b netip.Prefix) int {
		if values[a].activity.IsZero() != values[b].activity.IsZero() {
			if values[a].activity.IsZero() {
				return 1
			}
			return -1
		}
		if v := values[a].first.Compare(values[b].first); v != 0 {
			return v
		}
		return a.Addr().Compare(b.Addr())
	})
	return keys
}

func activityTimes(values map[netip.Prefix]candidate) map[netip.Prefix]time.Time {
	result := make(map[netip.Prefix]time.Time, len(values))
	for addr, value := range values {
		result[addr] = value.activity
	}
	return result
}

func retainAllowed(old map[netip.Prefix]bool, addresses []netip.Prefix, limit int) map[netip.Prefix]bool {
	keep := map[netip.Prefix]bool{}
	for _, addr := range addresses {
		if old[addr] && len(keep) < limit {
			keep[addr] = true
		}
	}
	for _, addr := range addresses {
		if len(keep) >= limit {
			break
		}
		keep[addr] = true
	}
	return keep
}

func prefixKeys(values map[netip.Prefix]bool) []netip.Prefix {
	keys := slices.Collect(maps.Keys(values))
	slices.SortFunc(keys, func(a, b netip.Prefix) int { return a.Addr().Compare(b.Addr()) })
	return keys
}
