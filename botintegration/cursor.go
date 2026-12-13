package botintegration

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
)

type cursorPosition struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Integration string `json:"integration"`
	Credential  string `json:"credential"`
	Until       int64  `json:"until"`
}

func signature(payload, key string) ([]byte, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(key)
	if err != nil || len(decoded) != 32 {
		return nil, ErrUnavailable
	}
	mac := hmac.New(sha256.New, decoded)
	_, _ = mac.Write([]byte(payload))
	return mac.Sum(nil), nil
}

func encodeCursor(position cursorPosition, key string) (string, error) {
	encoded, err := json.Marshal(position)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(encoded)
	mac, err := signature(payload, key)
	if err != nil {
		return "", err
	}
	value := payload + "." + base64.RawURLEncoding.EncodeToString(mac)
	if len(value) > 2048 {
		return "", ErrUnavailable
	}
	return value, nil
}

func decodeCursor(value, key, integration, credential string, now int64) (cursorPosition, error) {
	var position cursorPosition
	if value == "" {
		return position, nil
	}
	if len(value) > 2048 {
		return position, ErrInput
	}
	payload, encodedMac, found := strings.Cut(value, ".")
	if !found {
		return position, ErrInput
	}
	mac, err := base64.RawURLEncoding.DecodeString(encodedMac)
	if err != nil {
		return position, ErrInput
	}
	expected, err := signature(payload, key)
	if err != nil {
		return position, err
	}
	if !hmac.Equal(mac, expected) {
		return position, ErrInput
	}
	data, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return position, ErrInput
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&position); err != nil {
		return position, ErrInput
	}
	if decoder.Decode(new(any)) != io.EOF || position.ID == "" || position.Name == "" ||
		position.Integration != integration || position.Credential != credential ||
		position.Until <= now || position.Until > now+1800 {
		return position, ErrInput
	}
	return position, nil
}
