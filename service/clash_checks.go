package service

import (
	"encoding/json"
	"errors"
	"strings"
)

// One editor stamp covers the whole schedule, including the timeout/interval
// constraint. A stale partial save cannot combine values from different tabs.
const ClashChecksKey = "subClashSharedChecks"
const defaultClashChecks = `{"enabled":false,"interval":60,"timeout":5000}`

type ClashChecks struct {
	Enabled  bool `json:"enabled"`
	Interval int  `json:"interval"`
	Timeout  int  `json:"timeout"`
}

func parseClashChecks(raw string) (ClashChecks, error) {
	var value struct {
		Enabled  *bool `json:"enabled"`
		Interval int   `json:"interval"`
		Timeout  int   `json:"timeout"`
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if !json.Valid([]byte(raw)) || dec.Decode(&value) != nil || value.Enabled == nil ||
		value.Interval < 1 || value.Interval > 86400 || value.Timeout < 1 || value.Timeout >= value.Interval*1000 {
		return ClashChecks{}, errors.New("invalid Clash check schedule")
	}
	return ClashChecks{*value.Enabled, value.Interval, value.Timeout}, nil
}

func (s *SettingService) GetClashChecks() ClashChecks {
	raw, err := s.getString(ClashChecksKey)
	if err != nil {
		return ClashChecks{}
	}
	checks, _ := parseClashChecks(raw)
	return checks
}
