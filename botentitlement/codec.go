package botentitlement

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"

	"github.com/alireza0/s-ui/botintegration"
)

func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// Canonical normalizes typed defaults, sorts object keys, retains integer
// precision and uses unescaped UTF-8. Clients can implement the same wire hash.
func Canonical(value any) (string, string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", "", err
	}
	var normalized any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&normalized); err != nil {
		return "", "", err
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(normalized); err != nil {
		return "", "", err
	}
	encoded := string(bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'}))
	return encoded, hash(encoded), nil
}

func Decode(reader io.Reader) (Request, error) {
	var value Request
	if err := strictDecode(reader, &value); err != nil {
		return Request{}, botintegration.ErrInput
	}
	return value, value.Validate()
}

func strictDecode(reader io.Reader, target any) error {
	raw, err := io.ReadAll(io.LimitReader(reader, 65537))
	if err != nil || len(raw) > 65536 {
		return botintegration.ErrInput
	}
	if err := uniqueJSON(json.NewDecoder(bytes.NewReader(raw)), 0); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return botintegration.ErrInput
	}
	return nil
}

func uniqueJSON(decoder *json.Decoder, depth int) error {
	if depth > 32 {
		return botintegration.ErrInput
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, compound := token.(json.Delim)
	if !compound {
		return nil
	}
	if delimiter != '{' && delimiter != '[' {
		return botintegration.ErrInput
	}
	seen := map[string]bool{}
	for decoder.More() {
		if delimiter == '{' {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name, valid := key.(string)
			if !valid || seen[name] {
				return botintegration.ErrInput
			}
			seen[name] = true
		}
		if err := uniqueJSON(decoder, depth+1); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}
