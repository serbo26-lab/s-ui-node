package personalwg

import (
	"regexp"
	"strconv"
	"strings"
)

// Only options with an existing Shadowrocket YAML projection are admitted.
// No WARP presets are looked up while importing a personal profile.
var awgFields = map[string]string{
	"jc": "jc", "jmin": "jmin", "jmax": "jmax", "i1": "i1", "version": "version",
	"contentpaddingaddition": "content-padding-addition", "rekeyaftertime": "rekey-after-time",
	"rekeytimeout": "rekey-timeout", "rejectaftertime": "reject-after-time",
	"keepalivetimeout": "keepalive-timeout", "maxhandshakeattempts": "max-handshake-attempts",
	"randomtrailers": "random-trailers", "disablecookies": "disable-cookies",
}

var unsupportedAWG = regexp.MustCompile(`^([shi][0-9]+|headerprotectionkey|awgversion)$`)
var initial = regexp.MustCompile(`^<b 0x([0-9a-fA-F]{2})+>$`)

func awgOptions(fields map[string]string) (map[string]any, error) {
	options := map[string]any{}
	if version, ok := fields["version"]; ok && version != "3" {
		return nil, errUnsupportedAWG
	}
	for key, value := range fields {
		if err := setAWGOption(options, awgFields[key], value); err != nil {
			return nil, err
		}
	}
	if fields["version"] != "" && options["version"] == nil {
		return nil, errUnsupportedAWG
	}
	if !noiseComplete(options) {
		return nil, errAWG
	}
	return options, nil
}

func setAWGOption(options map[string]any, k, value string) error {
	switch k {
	case "version":
		// Only meaningful in the presence of a 3.x option.
	case "jc", "jmin", "jmax":
		n, err := strconv.ParseUint(value, 10, 31)
		if err != nil || k != "jc" && n > 65507 {
			return errAWG
		}
		options[k] = int(n)
	case "i1":
		if !initial.MatchString(value) {
			return errUnsupportedAWG
		}
		options[k] = value
	case "random-trailers", "disable-cookies":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return errAWG
		}
		options[k], options["version"] = b, 3
	default:
		r, ok := timingRange(value)
		if !ok {
			return errAWG
		}
		options[k], options["version"] = r, 3
	}
	return nil
}

func noiseComplete(o map[string]any) bool {
	n, count := o["jc"].(int)
	lo, minSet := o["jmin"].(int)
	hi, maxSet := o["jmax"].(int)
	if !minSet && !maxSet {
		return !count || n == 0
	}
	return count && minSet && maxSet && lo <= hi
}

// The existing YAML dialect expresses a fixed interval as a one-point range.
func timingRange(value string) (string, bool) {
	a, b, pair := strings.Cut(value, "-")
	if !pair {
		b = a
	}
	lo, e1 := strconv.ParseUint(a, 10, 31)
	hi, e2 := strconv.ParseUint(b, 10, 31)
	return a + "-" + b, e1 == nil && e2 == nil && lo <= hi
}
