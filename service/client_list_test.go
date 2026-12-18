package service

import (
	"encoding/json"
	"testing"
)

func TestClientListEncodesEmptyResultsAsArrays(t *testing.T) {
	clientTestDB(t)
	for _, filter := range []string{"", "17", "17,18"} {
		clients, err := (&ClientService{}).Get(filter)
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(clients)
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != "[]" {
			t.Errorf("filter %q: empty client response must be a JSON array", filter)
		}
	}
}
