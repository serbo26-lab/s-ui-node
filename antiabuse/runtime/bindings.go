package runtime

import "maps"

// Flow identity is immutable. A reassigned login with older live flows cannot
// prove which account authenticated during the configuration handover.
func (r *Runtime) retainBinding(identity Identity, client string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bound[identity] == nil {
		r.bound[identity] = map[string]int{}
	}
	r.bound[identity][client]++
}

func (r *Runtime) releaseBinding(identity Identity, client string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	clients := r.bound[identity]
	clients[client]--
	if clients[client] == 0 {
		delete(clients, client)
	}
	if len(clients) == 0 {
		delete(r.bound, identity)
	}
}

// Called under r.mu, alongside the observation snapshot.
func (r *Runtime) conflictingBindings(incomplete []string) []string {
	users := r.users.Load().users
	for identity, clients := range r.bound {
		current := users[identity]
		if current == "" {
			continue
		}
		for client := range clients {
			if client != current {
				incomplete = append(incomplete, current)
				if client != "" {
					incomplete = append(incomplete, client)
				}
			}
		}
	}
	return incomplete
}

func changedBindings(before, after map[Identity]string) map[string]bool {
	changed := map[string]bool{}
	for key, id := range before {
		if after[key] != id {
			changed[id] = true
		}
	}
	for key, id := range after {
		if before[key] != id {
			changed[id] = true
		}
	}
	return changed
}

// Called under r.mu. Old flows remain bound to their authenticated client.
// A reissued login must establish fresh activity before taking a slot.
func (r *Runtime) forgetActivity(changed map[string]bool) {
	for key, value := range r.entries {
		if changed[key.client] {
			value.activityMu.Lock()
			value.first, value.activity = 0, 0
			value.activityMu.Unlock()
			value.attempt.Store(0)
		}
	}
}

// Clone the immutable table without renewing its deadline or reservations.
// Every pending response must be sampled again under the new bindings.
func (r *Runtime) invalidateClients(changed map[string]bool) {
	r.challenge = ""
	for key := range r.reservations {
		if changed[key.client] {
			delete(r.reservations, key)
		}
	}
	if table := r.table.Load(); table != nil {
		next := *table
		next.rules = maps.Clone(table.rules)
		for id := range changed {
			delete(next.rules, id)
		}
		r.table.Store(&next)
	}
}
