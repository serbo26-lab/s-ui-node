package nodeagent

import (
	"bytes"
	"encoding/binary"
	"errors"

	"github.com/alireza0/s-ui/database/model"
)

// Store event times as signed differences to tolerate a clock adjustment
// and multiple session aliases. A transfer normally costs 6-9 bytes instead
// of repeating two 19-digit timestamps and JSON keys per callback.
func encodeUsageHistory(h model.UsageHistory) []byte {
	out := make([]byte, 0, len(h)*8)
	var last int64
	for _, w := range h {
		out = binary.AppendVarint(out, w.First-last)
		out = binary.AppendVarint(out, w.Last-w.First)
		out = binary.AppendVarint(out, w.Up)
		out = binary.AppendVarint(out, w.Down)
		last = w.Last
	}
	return out
}

var errInvalidHistory = errors.New("invalid traffic history")

func decodeUsageHistory(data []byte, total UserTraffic) (model.UsageHistory, error) {
	reader := bytes.NewReader(data)
	var history model.UsageHistory
	var last int64
	for reader.Len() > 0 {
		var values [4]int64
		for i := range values {
			v, err := binary.ReadVarint(reader)
			if err != nil {
				return nil, errInvalidHistory
			}
			values[i] = v
		}
		first := last + values[0]
		last = first + values[1]
		w := model.UsageWindow{First: first, Last: last, Up: values[2], Down: values[3]}
		if len(history) >= model.MaxUsageWindows || first <= 0 || last < first || w.Up < 0 || w.Down < 0 || w.Up > total.Up || w.Down > total.Down {
			return nil, errInvalidHistory
		}
		total.Up -= w.Up
		total.Down -= w.Down
		history = append(history, w)
	}
	return history, nil
}
