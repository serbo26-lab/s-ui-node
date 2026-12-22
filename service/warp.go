package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/util/common"
	"github.com/alireza0/s-ui/warp"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type WarpService struct{}

// The provider has a fixed origin. A redirect must never forward registration
// data, bearer tokens or license changes to another handler.
var warpHTTPClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

const (
	warpBearerPrefix     = "Bearer "
	warpRetryAfterHeader = "Retry-After"
)

var warpDeviceID = regexp.MustCompile(`^[a-zA-Z0-9-]{1,128}$`)

// A lost DELETE response can leave the local record pending after the
// provider removed it. Confirm absence before completing that retry.
func (s *WarpService) RevokeClient(ctx context.Context, device, token string) error {
	if !warpDeviceID.MatchString(device) || token == "" {
		return common.NewError("invalid WARP identity")
	}
	url := "https://api.cloudflareclient.com/v0a2158/reg/" + device
	for _, method := range []string{http.MethodDelete, http.MethodGet} {
		req, err := http.NewRequestWithContext(ctx, method, url, nil)
		if err != nil {
			return common.NewError("invalid WARP request")
		}
		req.Header.Set("Authorization", warpBearerPrefix+token)
		req.Header.Set("CF-Client-Version", "a-7.21-0721")
		resp, err := warpHTTPClient.Do(req)
		if err != nil {
			return common.NewError("WARP revocation unavailable")
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests {
			return warpRateLimit(resp.Header.Get(warpRetryAfterHeader))
		}
		if method == http.MethodDelete && resp.StatusCode == http.StatusNoContent {
			return nil
		}
		if resp.StatusCode != http.StatusNotFound {
			return common.NewErrorf("WARP revocation: HTTP %d", resp.StatusCode)
		}
	}
	return nil
}

func (s *WarpService) getWarpInfo(ctx context.Context, deviceId, accessToken string) ([]byte, error) {
	url := fmt.Sprintf("https://api.cloudflareclient.com/v0a2158/reg/%s", deviceId)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", warpBearerPrefix+accessToken)

	resp, err := warpHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, warpRateLimit(resp.Header.Get(warpRetryAfterHeader))
	}
	if resp.StatusCode != 200 {
		return nil, common.NewErrorf("warp: unexpected status code %d", resp.StatusCode)
	}
	buffer := bytes.NewBuffer(make([]byte, 8192))
	buffer.Reset()
	_, err = buffer.ReadFrom(resp.Body)
	if err != nil {
		return nil, err
	}

	return buffer.Bytes(), nil
}

func (s *WarpService) RegisterWarp(ep *model.Endpoint) error {
	return s.register(context.Background(), ep)
}

func (s *WarpService) register(ctx context.Context, ep *model.Endpoint) error {
	privateKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		return err
	}
	c, err := s.registerIdentity(ctx, privateKey)
	if err != nil {
		return err
	}
	return s.completeRegistration(ctx, ep, c)
}

func warpRateLimit(header string) error {
	until := time.Now().Add(time.Minute)
	if seconds, err := strconv.ParseInt(header, 10, 32); err == nil && seconds > 0 {
		until = time.Now().Add(time.Duration(seconds) * time.Second)
	} else if date, err := http.ParseTime(header); err == nil && date.After(time.Now()) {
		until = date
	}
	return &warp.RateLimitError{Until: until}
}

func (s *WarpService) registerIdentity(ctx context.Context, privateKey wgtypes.Key) (warp.Credentials, error) {
	var c warp.Credentials
	tos := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	publicKey := privateKey.PublicKey().String()

	data := fmt.Sprintf(`{"key":"%s","tos":"%s","type": "PC","model": "s-ui", "name": "s-ui"}`, publicKey, tos)
	url := "https://api.cloudflareclient.com/v0a2158/reg"

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer([]byte(data)))
	if err != nil {
		return c, err
	}

	req.Header.Add("CF-Client-Version", "a-7.21-0721")
	req.Header.Add("Content-Type", "application/json")

	resp, err := warpHTTPClient.Do(req)
	if err != nil {
		return c, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return c, warpRateLimit(resp.Header.Get(warpRetryAfterHeader))
	}
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusRequestTimeout {
		return c, fmt.Errorf("%w with status code %d", warp.ErrRegistrationRejected, resp.StatusCode)
	}
	if resp.StatusCode != 200 {
		return c, common.NewErrorf("warp: registration failed with status code %d", resp.StatusCode)
	}
	buffer := bytes.NewBuffer(make([]byte, 8192))
	buffer.Reset()
	_, err = buffer.ReadFrom(resp.Body)
	if err != nil {
		return c, err
	}
	var rspData map[string]interface{}
	err = json.Unmarshal(buffer.Bytes(), &rspData)
	if err != nil {
		return c, err
	}

	deviceID, _ := rspData["id"].(string)
	token, _ := rspData["token"].(string)
	if strings.TrimSpace(deviceID) == "" || strings.TrimSpace(token) == "" {
		return c, common.NewError("warp: incomplete registration identity")
	}
	// The provider may already have created a device even if its account
	// details are missing. Let RegisterClient checkpoint this identity before
	// fetching details, so a retry uses GET instead of registering again.
	account, _ := rspData["account"].(map[string]interface{})
	license, _ := account["license"].(string)
	return warp.Credentials{DeviceID: deviceID, Token: token, License: license, PrivateKey: privateKey.String()}, nil
}

func (s *WarpService) completeRegistration(ctx context.Context, ep *model.Endpoint, c warp.Credentials) error {
	warpInfo, err := s.getWarpInfo(ctx, c.DeviceID, c.Token)
	if err != nil {
		return err
	}

	var warpDetails map[string]interface{}
	err = json.Unmarshal(warpInfo, &warpDetails)
	if err != nil {
		return err
	}

	if deviceID, exists := warpDetails["id"]; exists && deviceID != c.DeviceID {
		return common.NewError("warp: mismatched device details")
	}
	if strings.TrimSpace(c.License) == "" {
		account, _ := warpDetails["account"].(map[string]interface{})
		c.License, _ = account["license"].(string)
		if strings.TrimSpace(c.License) == "" {
			return common.NewError("warp: missing account license")
		}
	}
	warpConfig, _ := warpDetails["config"].(map[string]interface{})
	clientId, _ := warpConfig["client_id"].(string)
	reserved := s.getReserved(clientId)
	interfaceConfig, _ := warpConfig["interface"].(map[string]interface{})
	addresses, _ := interfaceConfig["addresses"].(map[string]interface{})
	v4, _ := addresses["v4"].(string)
	v6, _ := addresses["v6"].(string)
	peerList, _ := warpConfig["peers"].([]interface{})
	if len(peerList) == 0 {
		return common.NewError("warp: error accessing peers value")
	}
	peer, _ := peerList[0].(map[string]interface{})
	endpoint, _ := peer["endpoint"].(map[string]interface{})
	peerEndpoint, ok := endpoint["host"].(string)
	if !ok {
		return common.NewError("warp: error accessing peer endpoint value")
	}
	peerEpAddress, peerEpPort, err := net.SplitHostPort(peerEndpoint)
	if err != nil {
		return err
	}
	peerPublicKey, _ := peer["public_key"].(string)
	peerPort, _ := strconv.Atoi(peerEpPort)

	peers := []map[string]interface{}{
		{
			"address":     peerEpAddress,
			"port":        peerPort,
			"public_key":  peerPublicKey,
			"allowed_ips": []string{"0.0.0.0/0", "::/0"},
			"reserved":    reserved,
		},
	}

	warpData := map[string]interface{}{
		"access_token": c.Token,
		"device_id":    c.DeviceID,
		"license_key":  c.License,
	}

	ep.Ext, err = json.MarshalIndent(warpData, "", "  ")
	if err != nil {
		return err
	}

	var epOptions map[string]interface{}
	err = json.Unmarshal(ep.Options, &epOptions)
	if err != nil {
		return err
	}
	epOptions["private_key"] = c.PrivateKey
	epOptions["address"] = []string{fmt.Sprintf("%s/32", v4), fmt.Sprintf("%s/128", v6)}
	epOptions["listen_port"] = 0
	epOptions["peers"] = peers

	ep.Options, err = json.MarshalIndent(epOptions, "", "  ")
	return err
}

func (s *WarpService) getReserved(clientID string) []int {
	var reserved []int
	decoded, err := base64.StdEncoding.DecodeString(clientID)
	if err != nil {
		return nil
	}

	hexString := ""
	for _, char := range decoded {
		hex := fmt.Sprintf("%02x", char)
		hexString += hex
	}

	for i := 0; i < len(hexString); i += 2 {
		hexByte := hexString[i : i+2]
		decValue, err := strconv.ParseInt(hexByte, 16, 32)
		if err != nil {
			return nil
		}
		reserved = append(reserved, int(decValue))
	}

	return reserved
}

func (s *WarpService) SetWarpLicense(old_license string, ep *model.Endpoint) error {
	var warpData map[string]string
	err := json.Unmarshal(ep.Ext, &warpData)
	if err != nil {
		return err
	}

	if warpData["license_key"] == old_license {
		return nil
	}

	url := fmt.Sprintf("https://api.cloudflareclient.com/v0a2158/reg/%s/account", warpData["device_id"])
	data := fmt.Sprintf(`{"license": "%s"}`, warpData["license_key"])

	req, err := http.NewRequest("PUT", url, bytes.NewBuffer([]byte(data)))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", warpBearerPrefix+warpData["access_token"])

	resp, err := warpHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return common.NewErrorf("warp: license update failed with status code %d", resp.StatusCode)
	}
	buffer := bytes.NewBuffer(make([]byte, 8192))
	buffer.Reset()
	_, err = buffer.ReadFrom(resp.Body)
	if err != nil {
		return err
	}
	var response map[string]interface{}
	err = json.Unmarshal(buffer.Bytes(), &response)
	if err != nil {
		return err
	}

	if success, ok := response["success"].(bool); ok && success == false {
		errorArr, _ := response["errors"].([]interface{})
		if len(errorArr) > 0 {
			if errorObj, ok := errorArr[0].(map[string]interface{}); ok {
				return common.NewError(errorObj["code"], errorObj["message"])
			}
		}
		return common.NewError("warp: request failed without an error detail")
	}

	return nil
}
