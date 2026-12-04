package nodeagent

import (
	"encoding/json"
	"errors"
	"net/http"
)

const MaxConfigurationBytes = 8 << 20

type configurationReader interface {
	RuntimeConfiguration() (json.RawMessage, bool)
}

func configurationVersion(runtime SafeRuntime) uint32 {
	if _, ok := runtime.(configurationReader); ok {
		return 1
	}
	return 0
}

// ConfigurationSnapshot is the running core's transformed configuration. It is
// deliberately separate from Structure and the manager's pre-transform cache.
type ConfigurationSnapshot struct {
	NodeID                uint64          `json:"node_id"`
	Epoch                 string          `json:"epoch"`
	SpecRevision          uint64          `json:"spec_revision"`
	SpecDigest            string          `json:"spec_digest"`
	AccessRevision        uint64          `json:"access_revision"`
	AccessDigest          string          `json:"access_digest"`
	AppliedAccessRevision uint64          `json:"applied_access_revision"`
	AppliedAccessDigest   string          `json:"applied_access_digest"`
	Running               bool            `json:"running"`
	CapturedAt            int64           `json:"captured_at"`
	Config                json.RawMessage `json:"config"`
}

// RuntimeConfiguration takes the same lock as apply, so callers cannot observe
// a mixture of the previous config and a partially transformed candidate.
func (r *CoreRuntime) RuntimeConfiguration() (json.RawMessage, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append(json.RawMessage(nil), r.config...), r.Running()
}

func (m *ManagerV2) Configuration() (ConfigurationSnapshot, error) {
	m.gate.Lock()
	defer m.gate.Unlock()
	reader, ok := m.runtime.(configurationReader)
	if !ok {
		return ConfigurationSnapshot{}, errors.New("runtime_configuration_unavailable")
	}
	body, running := reader.RuntimeConfiguration()
	if len(body) > MaxConfigurationBytes {
		return ConfigurationSnapshot{}, errors.New("runtime_configuration_too_large")
	}
	if len(body) == 0 {
		body = json.RawMessage(`null`)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	value := ConfigurationSnapshot{NodeID: m.nodeID, Epoch: m.state.Epoch,
		AccessRevision: m.state.Access.Revision, AccessDigest: m.state.Access.Digest(),
		Running: running, CapturedAt: m.clock().Unix(), Config: body}
	if m.state.Spec != nil {
		value.SpecRevision, value.SpecDigest = m.state.Spec.Revision, m.state.Spec.Digest()
	}
	if m.state.AppliedAccess != nil {
		value.AppliedAccessRevision, value.AppliedAccessDigest = m.state.AppliedAccess.Revision, m.state.AppliedAccess.Digest()
	}
	return value, nil
}

func configurationV2(manager *ManagerV2, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, methodNotAllowed, http.StatusMethodNotAllowed)
		return
	}
	value, err := manager.Configuration()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set(contentTypeHeader, jsonContentType)
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(value)
}
