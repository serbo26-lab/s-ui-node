package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type warpTransport func(*http.Request) (*http.Response, error)

func (f warpTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func warpResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func checkWarpRequestKey(t *testing.T, req *http.Request, saved warp.Credentials) {
	t.Helper()
	var request struct {
		Key string `json:"key"`
	}
	if json.NewDecoder(req.Body).Decode(&request) != nil {
		t.Fatal("invalid registration request")
	}
	private, err := wgtypes.ParseKey(saved.PrivateKey)
	if err != nil || private.PublicKey().String() != request.Key {
		t.Fatal("request used a different private key")
	}
}

func checkWarpDetailsRequest(t *testing.T, req *http.Request, saved warp.Credentials) {
	t.Helper()
	if saved.DeviceID != "test-device" || req.URL.Path != "/v0a2158/reg/test-device" || req.Header.Get("Authorization") != "Bearer test-token" {
		t.Fatal("identity not saved before details request")
	}
}

func TestClientWarpResumesAfterDetailFailure(t *testing.T) {
	previousTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })
	var saved warp.Credentials
	posts, gets := 0, 0
	key, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	http.DefaultTransport = warpTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost {
			posts++
			checkWarpRequestKey(t, req, saved)
			return warpResponse(200, `{"id":"test-device","token":"test-token","account":{"license":"test-license"}}`), nil
		}
		gets++
		checkWarpDetailsRequest(t, req, saved)
		if gets == 1 {
			return warpResponse(http.StatusServiceUnavailable, ""), nil
		}
		return warpResponse(200, `{"config":{"client_id":"AQID","interface":{"addresses":{"v4":"192.0.2.2","v6":"2001:db8::2"}},"peers":[{"endpoint":{"host":"example.test:2408"},"public_key":"`+key.PublicKey().String()+`"}]}}`), nil
	})
	save := func(c warp.Credentials) error { saved = c; return nil }
	s := &WarpService{}
	first, err := s.RegisterClient(t.Context(), warp.Credentials{}, save)
	if err == nil || first.DeviceID != saved.DeviceID || first.PrivateKey == "" {
		t.Fatal("detail failure lost the registered identity")
	}
	second, err := s.RegisterClient(t.Context(), saved, save)
	if err != nil || !second.Valid() || posts != 1 || gets != 2 || second.PrivateKey != first.PrivateKey {
		t.Fatal("retry repeated registration or lost credentials", err)
	}
}

func TestClientWarpCheckpointFailureStopsNetwork(t *testing.T) {
	previousTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })
	http.DefaultTransport = warpTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("network request before durable key checkpoint")
		return nil, context.Canceled
	})
	failure := errors.New("test checkpoint failure")
	c, err := (&WarpService{}).RegisterClient(t.Context(), warp.Credentials{}, func(warp.Credentials) error { return failure })
	if !errors.Is(err, failure) || c.PrivateKey == "" {
		t.Fatal("checkpoint failure ignored")
	}
}

func TestWarpRetryAfter(t *testing.T) {
	date := time.Now().Add(5 * time.Minute).UTC().Truncate(time.Second)
	for _, value := range []string{"120", date.Format(http.TimeFormat), "", "invalid", "-1"} {
		before := time.Now()
		err := warpRateLimit(value)
		var limited *warp.RateLimitError
		if !errors.As(err, &limited) || !errors.Is(err, warp.ErrRateLimited) {
			t.Fatal("unrecognized rate limit")
		}
		expected := before.Add(time.Minute)
		if value == "120" {
			expected = before.Add(2 * time.Minute)
		}
		if value == date.Format(http.TimeFormat) {
			expected = date
		}
		if limited.Until.Before(expected) || limited.Until.After(expected.Add(time.Second)) {
			t.Fatal("wrong retry deadline", value)
		}
	}
}

func TestWarpDetailRateLimit(t *testing.T) {
	previousTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })
	http.DefaultTransport = warpTransport(func(*http.Request) (*http.Response, error) {
		r := warpResponse(http.StatusTooManyRequests, "")
		r.Header.Set("Retry-After", "120")
		return r, nil
	})
	_, err := (&WarpService{}).getWarpInfo(t.Context(), "test-device", "test-token")
	var limited *warp.RateLimitError
	if !errors.As(err, &limited) || time.Until(limited.Until) < 119*time.Second {
		t.Fatal("detail request discarded provider retry deadline")
	}
}

func TestWarpProviderDoesNotFollowRedirects(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	for _, details := range []bool{false, true} {
		calls := 0
		http.DefaultTransport = warpTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if calls > 1 {
				return warpResponse(500, ""), nil
			}
			response := warpResponse(http.StatusTemporaryRedirect, "")
			response.Header.Set("Location", "https://unrelated.example.test/other")
			return response, nil
		})
		service := &WarpService{}
		var err error
		if details {
			_, err = service.getWarpInfo(t.Context(), "fixture", "value")
		} else {
			key, keyErr := wgtypes.GeneratePrivateKey()
			if keyErr != nil {
				t.Fatal(keyErr)
			}
			_, err = service.registerIdentity(t.Context(), key)
		}
		if err == nil || calls != 1 {
			t.Errorf("details=%v: followed redirect or accepted it, requests=%d", details, calls)
		}
	}
}

func TestWarpRegistrationUsesOnlyProductName(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = warpTransport(func(req *http.Request) (*http.Response, error) {
		var payload struct{ Name string }
		if json.NewDecoder(req.Body).Decode(&payload) != nil || payload.Name != "s-ui" {
			t.Error("device name should not identify the host running the panel")
		}
		return warpResponse(http.StatusForbidden, ""), nil
	})
	key, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = (&WarpService{}).registerIdentity(t.Context(), key); err == nil {
		t.Fatal("unexpected success")
	}
}

func TestWarpLicenseRejectsUnexpectedHTTPStatus(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = warpTransport(func(req *http.Request) (*http.Response, error) {
		return warpResponse(http.StatusForbidden, "{}"), nil
	})
	ep := &model.Endpoint{Ext: json.RawMessage(`{"device_id":"test-device","license_key":"changed","access_token":"synthetic"}`)}
	if (&WarpService{}).SetWarpLicense("previous", ep) == nil {
		t.Fatal("failed license response was reported as success")
	}
}

func TestClientWarpPartialRegistrationKeepsOneIdentity(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	key, err := wgtypes.GeneratePrivateKey()
	requireNodeTestSuccess(t, err)
	var saved warp.Credentials
	save := func(c warp.Credentials) error { saved = c; return nil }
	posts, gets := 0, 0
	http.DefaultTransport = warpTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost {
			posts++
			checkWarpRequestKey(t, req, saved)
			return warpResponse(200, `{"id":"test-device","token":"test-token","account":{}}`), nil
		}
		gets++
		checkWarpDetailsRequest(t, req, saved)
		switch gets {
		case 1:
			return warpResponse(503, `{}`), nil
		case 2:
			return warpResponse(200, `{"account":{}}`), nil
		case 3:
			return warpResponse(200, `{"id":"other","account":{"license":"test-license"}}`), nil
		default:
			return warpResponse(200, `{"id":"test-device","account":{"license":"test-license"},"config":{"client_id":"AQID","interface":{"addresses":{"v4":"192.0.2.2","v6":"2001:db8::2"}},"peers":[{"endpoint":{"host":"example.test:2408"},"public_key":"`+key.PublicKey().String()+`"}]}}`), nil
		}
	})
	s := &WarpService{}
	for range 3 {
		partial, err := s.RegisterClient(t.Context(), saved, save)
		if err == nil || partial.Valid() || saved.Valid() || saved.DeviceID != "test-device" || saved.Token != "test-token" || saved.PrivateKey == "" || posts != 1 {
			t.Fatal("incomplete identity was lost, repeated or published")
		}
	}
	original := saved.PrivateKey
	complete, err := s.RegisterClient(t.Context(), saved, save)
	if err != nil || !complete.Valid() || !saved.Valid() || saved.PrivateKey != original || saved.License != "test-license" || posts != 1 || gets != 4 {
		t.Fatal("retry failed to complete the original WARP registration")
	}
}

func TestClientWarpPartialCheckpointFailureStopsDetails(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = warpTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost {
			t.Fatal("details fetched before checkpoint")
		}
		return warpResponse(200, `{"id":"test-device","token":"test-token"}`), nil
	})
	failure := errors.New("checkpoint failure")
	result, err := (&WarpService{}).RegisterClient(t.Context(), warp.Credentials{}, func(c warp.Credentials) error {
		if c.DeviceID != "" {
			return failure
		}
		return nil
	})
	if !errors.Is(err, failure) || result.DeviceID != "test-device" || result.Valid() {
		t.Fatal("checkpoint failure ignored")
	}
}

func TestClientWarpRetryCheckpointsBeforePost(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	key, err := wgtypes.GeneratePrivateKey()
	requireNodeTestSuccess(t, err)
	pending := warp.Credentials{PrivateKey: key.String()}
	for _, status := range []int{200, 400, 408, 429, 503} {
		saved := false
		http.DefaultTransport = warpTransport(func(req *http.Request) (*http.Response, error) {
			if !saved || req.Method != http.MethodPost {
				t.Fatal("request without an attempt checkpoint")
			}
			checkWarpRequestKey(t, req, pending)
			return warpResponse(status, "{}"), nil
		})
		_, err = (&WarpService{}).RegisterClient(t.Context(), pending, func(c warp.Credentials) error {
			saved = c.PrivateKey == pending.PrivateKey && c.DeviceID == ""
			return nil
		})
		if err == nil || errors.Is(err, warp.ErrRegistrationRejected) != (status == 400) || errors.Is(err, warp.ErrRateLimited) != (status == 429) {
			t.Fatal("wrong registration outcome", status)
		}
	}
}

func TestRevokeClientRegistration(t *testing.T) {
	previous := warpHTTPClient
	t.Cleanup(func() { warpHTTPClient = previous })
	for _, tc := range []struct {
		codes []int
		ok    bool
	}{
		{[]int{204}, true}, {[]int{404, 404}, true}, {[]int{404, 200}, false}, {[]int{403}, false}, {[]int{429}, false}, {[]int{503}, false},
	} {
		calls := 0
		warpHTTPClient = &http.Client{Transport: warpTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host != "api.cloudflareclient.com" || req.URL.Path != "/v0a2158/reg/temporary" || req.Header.Get("Authorization") != "Bearer fixture" {
				t.Fatal("wrong provider or identity")
			}
			if req.Method != []string{"DELETE", "GET"}[calls] {
				t.Fatal("wrong method")
			}
			code := tc.codes[calls]
			calls++
			return warpResponse(code, ""), nil
		})}
		err := (&WarpService{}).RevokeClient(t.Context(), "temporary", "fixture")
		if (err == nil) != tc.ok || calls != len(tc.codes) {
			t.Fatal("wrong revocation result", tc.codes)
		}
	}
}
