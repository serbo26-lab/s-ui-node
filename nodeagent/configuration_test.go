package nodeagent

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type configurationRuntime struct{ safeFake }

func (r *configurationRuntime) RuntimeConfiguration() (json.RawMessage, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.body) == 0 {
		return nil, false
	}
	// Simulate a runtime transform which is deliberately absent from the
	// manager's composed cache, such as a private website backend listener.
	var value map[string]interface{}
	_ = json.Unmarshal(r.body, &value)
	value["runtime_transform"] = true
	body, _ := json.Marshal(value)
	return body, true
}

func configurationFixture(t *testing.T) (*ManagerV2, Structure, AccessSnapshot) {
	t.Helper()
	m := NewManagerV2(7, FileStoreV2{Directory: t.TempDir()}, &configurationRuntime{})
	m.clock = func() time.Time { return time.Unix(100, 0) }
	if err := m.Restore(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	spec, access := vlessState(m.Status().Epoch, 14443)
	access.Revision = 1
	if err := m.ApplyStructure(spec); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyAccess(access); err != nil {
		t.Fatal(err)
	}
	return m, spec, access
}

func TestConfigurationSnapshotReadsTransformedRuntimeAndOwnsItsBytes(t *testing.T) {
	m, spec, access := configurationFixture(t)
	value, err := m.Configuration()
	if err != nil {
		t.Fatal(err)
	}
	if value.NodeID != spec.NodeID || value.Epoch != spec.Epoch || value.SpecRevision != spec.Revision || value.SpecDigest != spec.Digest() ||
		value.AppliedAccessRevision != access.Revision || value.AppliedAccessDigest != access.Digest() || value.AccessRevision != access.Revision ||
		value.AccessDigest != access.Digest() || !value.Running || value.CapturedAt != 100 {
		t.Fatal("runtime configuration and applied identity differ", value)
	}
	if !bytes.Contains(value.Config, []byte(`"runtime_transform":true`)) || bytes.Contains(m.effective, []byte(`"runtime_transform"`)) {
		t.Fatal("snapshot used the pre-transform cache")
	}
	value.Config[0] = '!'
	next, err := m.Configuration()
	if err != nil || !json.Valid(next.Config) {
		t.Fatal("snapshot exposed a writable runtime buffer", err)
	}
}

func TestConfigurationReadMethodAndUnavailableRuntime(t *testing.T) {
	m, _, _ := configurationFixture(t)
	if m.Status().ConfigurationVersion != 1 {
		t.Fatal("runtime configuration capability was not advertised")
	}
	handler := HandlerV2(m)
	request := httptest.NewRequest(http.MethodGet, "/v2/configuration", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("configuration response was not a noncached observation", response.Code)
	}
	var value ConfigurationSnapshot
	if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil || !value.Running {
		t.Fatal("configuration response was invalid", err)
	}
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v2/configuration", strings.NewReader(`{}`)))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatal("configuration endpoint accepted a write", response.Code)
	}
	other, _, _, _, _ := v2Fixture(t)
	t.Cleanup(func() { _ = other.Close() })
	if other.Status().ConfigurationVersion != 0 {
		t.Fatal("a runtime without configuration support advertised the capability")
	}
	response = httptest.NewRecorder()
	HandlerV2(other).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v2/configuration", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatal("a runtime without configuration support returned a fabricated snapshot", response.Code)
	}
}

func TestConfigurationSnapshotDoesNotMixConcurrentAccessRevision(t *testing.T) {
	m, _, access := configurationFixture(t)
	grants := append([]Grant(nil), access.Clients...)
	done := make(chan error, 1)
	defer func() { requireNodeTestSuccess(t, <-done) }()
	go func() {
		for revision := uint64(2); revision <= 40; revision++ {
			next := access
			next.Revision = revision
			if revision%2 == 0 {
				next.Clients = []Grant{}
			} else {
				next.Clients = grants
			}
			if err := m.ApplyAccess(next); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for i := 0; i < 80; i++ {
		value, err := m.Configuration()
		if err != nil {
			t.Fatal(err)
		}
		expected := access
		expected.Revision = value.AppliedAccessRevision
		if expected.Revision%2 == 0 {
			expected.Clients = []Grant{}
		}
		// Durable intent can advance before the apply gate is acquired. The
		// runtime must match applied access, while intent may already be newer.
		if value.AccessRevision < value.AppliedAccessRevision || expected.Digest() != value.AppliedAccessDigest {
			t.Fatal("snapshot mixed revisions with applied runtime")
		}
		hasUser := bytes.Contains(value.Config, []byte("11111111"))
		if hasUser != (value.AppliedAccessRevision%2 == 1) {
			t.Fatal("snapshot combined access ACK and another runtime's users", value.AppliedAccessRevision)
		}
	}
}
