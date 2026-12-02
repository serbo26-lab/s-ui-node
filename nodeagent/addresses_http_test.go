package nodeagent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAddressInventoryHTTPIdentityAndMethod(t *testing.T) {
	m := NewManagerV2(7, FileStoreV2{Directory: t.TempDir()}, &safeFake{})
	if err := m.Restore(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.addresses.load = func() ([]InterfaceAddress, error) {
		return []InterfaceAddress{{IP: "192.0.2.1", Interface: "fixture", Up: true}}, nil
	}
	r := httptest.NewRecorder()
	HandlerV2(m).ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/v2/addresses", nil))
	var report AddressInventory
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &report) != nil || report.NodeID != 7 || report.Epoch != m.Status().Epoch || len(report.Addresses) != 1 {
		t.Fatal("inventory lost authenticated agent identity")
	}
	r = httptest.NewRecorder()
	HandlerV2(m).ServeHTTP(r, httptest.NewRequest(http.MethodPost, "/v2/addresses", nil))
	if r.Code != http.StatusMethodNotAllowed {
		t.Fatal("inventory accepted mutation")
	}
}

func TestHTTP01AcceptsOnlyExplicitPoolAddresses(t *testing.T) {
	r := &CertificateManager{lookup: func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.2")}}, nil
	}}
	request := CertificateRequest{Domain: "node.example", ExpectedIP: "192.0.2.1", ExpectedIPs: []string{"192.0.2.1", "192.0.2.2"}}
	if err := r.verifyHTTP01Address(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	request.ExpectedIPs = nil
	if err := r.verifyHTTP01Address(context.Background(), request); err == nil {
		t.Fatal("single-address contract was widened")
	}
	request.ExpectedIPs = []string{"192.0.2.1", "192.0.2.3"}
	if err := r.verifyHTTP01Address(context.Background(), request); err == nil {
		t.Fatal("unapproved address accepted")
	}
}
