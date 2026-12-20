package nodeagent

import (
	"encoding/json"
	"net/http"

	"github.com/alireza0/s-ui/database/model"
)

// The panel requests only the first crossing of a new quota period. History
// stays local: neither routine status responses nor ACL digests grow with it.
type TrafficCutRequest struct {
	Process string           `json:"process"`
	Starts  map[string]int64 `json:"starts"`
}

type TrafficCuts struct {
	Process string                `json:"process"`
	Users   map[string]TrafficCut `json:"users"`
}

// Up/Down are the absolute counters before StartNS, including any bytes
// whose period cannot be proven. The panel subtracts its committed cursor.
type TrafficCut struct {
	StartNS   int64 `json:"start_ns"`
	Up        int64 `json:"up"`
	Down      int64 `json:"down"`
	Uncertain bool  `json:"uncertain,omitempty"`
}

func closedUsage(total UserTraffic, history model.UsageHistory, start int64) TrafficCut {
	cut := TrafficCut{StartNS: start, Up: total.Up, Down: total.Down}
	var knownUp, knownDown int64
	for _, w := range history {
		knownUp += w.Up
		knownDown += w.Down
		if w.First >= start {
			cut.Up -= w.Up
			cut.Down -= w.Down
		} else if w.Last >= start {
			cut.Uncertain = true
		}
	}
	// A ledger written by an older agent has no timing for its prefix.
	if knownUp != total.Up || knownDown != total.Down {
		cut.Uncertain = true
	}
	return cut
}

func (r *CoreRuntime) TrafficCuts(req TrafficCutRequest) (TrafficCuts, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var result TrafficCuts
	if req.Process == "" || req.Process != r.traffic.Process || r.trafficLoadError != nil || r.trafficWriteError != nil {
		return result, false
	}
	result.Process = req.Process
	result.Users = make(map[string]TrafficCut, len(req.Starts))
	for key, start := range req.Starts {
		total, ok := r.traffic.Users[key]
		if !ok || start <= 0 {
			return TrafficCuts{}, false
		}
		result.Users[key] = closedUsage(total, r.usageHistory[key], start)
	}
	return result, true
}

func trafficCutsV2(manager *ManagerV2, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, methodNotAllowed, http.StatusMethodNotAllowed)
		return
	}
	runtime, ok := manager.runtime.(interface {
		TrafficCuts(TrafficCutRequest) (TrafficCuts, bool)
	})
	if !ok {
		http.Error(w, "traffic_history_unavailable", http.StatusNotImplemented)
		return
	}
	var req TrafficCutRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req) != nil || len(req.Starts) == 0 {
		http.Error(w, "invalid_traffic_request", http.StatusBadRequest)
		return
	}
	cuts, ok := runtime.TrafficCuts(req)
	if !ok {
		http.Error(w, "traffic_history_changed", http.StatusConflict)
		return
	}
	w.Header().Set(contentTypeHeader, jsonContentType)
	_ = json.NewEncoder(w).Encode(cuts)
}
