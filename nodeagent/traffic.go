package nodeagent

import (
	"encoding/json"
	"maps"
	"time"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database/model"
)

// A cumulative sample can be read by multiple controllers without draining
// their data. The process ID distinguishes natural resets after a restart.
type TrafficSample struct {
	PendingSince map[string]int64       `json:"pending_since,omitempty"`
	Receipt      string                 `json:"receipt,omitempty"`
	PeriodCuts   bool                   `json:"period_cuts,omitempty"`
	Process      string                 `json:"process"`
	Up           int64                  `json:"up"`
	Down         int64                  `json:"down"`
	Activity     map[string]int64       `json:"activity,omitempty"`
	Users        map[string]UserTraffic `json:"users,omitempty"`
}

type UserTraffic struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
	At   int64 `json:"at"`
}

func (r *CoreRuntime) collectTraffic() map[string]int64 {
	box := r.core.GetInstance()
	if box == nil || box.SessionTracker() == nil {
		return nil
	}
	rows, pending := box.SessionTracker().GetTimedStats()
	r.accumulateTraffic(*rows)
	return pending
}

func (r *CoreRuntime) accumulateTraffic(rows []model.Stats) {
	for _, row := range rows {
		if row.Traffic <= 0 {
			continue
		}
		r.trafficDirty = true
		if row.Resource == "user" {
			r.accumulateUserTraffic(row)
		}
		if row.Resource != "inbound" {
			continue
		}
		value := &r.traffic.Down
		if row.Direction {
			value = &r.traffic.Up
		}
		*value = model.AddTraffic(*value, row.Traffic)
	}
}

func (r *CoreRuntime) accumulateUserTraffic(row model.Stats) {
	if r.traffic.Activity == nil {
		r.traffic.Activity = map[string]int64{}
	}
	r.traffic.Activity[row.Tag] = max(r.traffic.Activity[row.Tag], row.DateTime)
	id := row.LedgerID
	if id == "" {
		return
	}
	if r.traffic.Users == nil {
		r.traffic.Users = map[string]UserTraffic{}
	}
	counter := r.traffic.Users[id]
	if row.UsageHistory != nil {
		r.addHistory(id, counter, *row.UsageHistory)
	}
	if row.Direction {
		counter.Up = model.AddTraffic(counter.Up, row.Traffic)
	} else {
		counter.Down = model.AddTraffic(counter.Down, row.Traffic)
	}
	counter.At = max(counter.At, row.DateTime)
	r.traffic.Users[id] = counter
}

// GetStats emits the two directions separately. The first row carries
// timing for both. Match the saturation of the cumulative counters.
func (r *CoreRuntime) addHistory(id string, total UserTraffic, events model.UsageHistory) {
	if r.usageHistory == nil {
		r.usageHistory = make(map[string]model.UsageHistory)
	}
	h := r.usageHistory[id]
	for _, w := range events {
		w.Up = model.AddTraffic(total.Up, w.Up) - total.Up
		w.Down = model.AddTraffic(total.Down, w.Down) - total.Down
		total.Up += w.Up
		total.Down += w.Down
		h = h.Add(w)
	}
	r.usageHistory[id] = h
}

func (r *CoreRuntime) Traffic() *TrafficSample {
	return r.trafficSnapshot("")
}

func (r *CoreRuntime) trafficSnapshot(receipt string) *TrafficSample {
	if !r.mu.TryLock() {
		return nil
	}
	defer r.mu.Unlock()
	r.acknowledgeUsage(receipt)
	pending := r.collectTraffic()
	if r.trafficLoadError != nil || r.persistTraffic() != nil {
		return nil
	}
	sample := r.traffic
	sample.PeriodCuts = true
	sample.PendingSince = pending
	sample.Activity = maps.Clone(r.traffic.Activity)
	sample.Users = maps.Clone(r.traffic.Users)
	if len(r.usageHistory) > 0 {
		sample.Receipt = digestV2(r.traffic)
		r.usageReceipt = &TrafficSample{Receipt: sample.Receipt, Users: maps.Clone(sample.Users)}
	}
	return &sample
}

// Sample independently of control requests, including while the panel is offline.
func (r *CoreRuntime) SampleTraffic() {
	if !r.mu.TryLock() {
		return
	}
	defer r.mu.Unlock()
	r.collectTraffic()
	_ = r.persistTraffic()
}

// Use the protocol-specific identities of the effective listeners. The same
// string can be a generated grant name and an unrelated proxy username.
// A session keeps its selected ledger key across later grants and revocations.
func trafficOwners(config []byte, access *AccessSnapshot) core.TrafficOwners {
	if access == nil {
		return nil
	}
	owners := core.TrafficOwners{}
	var effective struct {
		Inbounds []ipInbound `json:"inbounds"`
	}
	if json.Unmarshal(config, &effective) != nil {
		return owners
	}
	// Older agent callers can supply named grants alongside an already
	// composed config, without repeating the named protocols' credentials.
	named := map[string][]string{}
	for _, grant := range access.Clients {
		named[grant.Name] = append(named[grant.Name], grant.TrafficID)
	}
	for _, in := range effective.Inbounds {
		aliases := named
		if UsernameAuth(in.Type) {
			aliases = ipAliases(*access, in.Type, in.Method)
		}
		for _, user := range in.Users {
			login := user.Name
			if UsernameAuth(in.Type) {
				login = user.Username
			}
			if ids := aliases[login]; login != "" && len(ids) == 1 {
				owners[core.TrafficLogin{Inbound: in.Tag, Login: login}] = core.TrafficOwner{LedgerID: ids[0], Name: login}
			}
		}
	}
	return owners
}

func (r *CoreRuntime) SetTrafficAccess(access AccessSnapshot) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.collectTraffic()
	if box := r.core.GetInstance(); box != nil {
		box.SessionTracker().SetTrafficOwners(trafficOwners(r.config, &access))
	}
	r.updateIPControl(access)
}

func (r *CoreRuntime) TrafficAccountingError() string {
	if !r.mu.TryLock() {
		return ""
	}
	defer r.mu.Unlock()
	if r.trafficLoadError != nil || r.trafficWriteError != nil {
		return "traffic_accounting_failed"
	}
	return ""
}

func (r *CoreRuntime) pruneActivity() {
	if len(r.traffic.Activity) == 0 {
		return
	}
	var config struct {
		Inbounds []struct {
			Users []struct {
				Name     string `json:"name"`
				Username string `json:"username"`
			} `json:"users"`
		} `json:"inbounds"`
	}
	if json.Unmarshal(r.config, &config) != nil {
		return
	}
	allowed := map[string]bool{}
	for _, inbound := range config.Inbounds {
		for _, user := range inbound.Users {
			allowed[user.Name], allowed[user.Username] = true, true
		}
	}
	for user, at := range r.traffic.Activity {
		if !allowed[user] || at < time.Now().Add(-7*24*time.Hour).Unix() {
			delete(r.traffic.Activity, user)
		}
	}
}
