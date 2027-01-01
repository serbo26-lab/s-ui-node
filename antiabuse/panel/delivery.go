package panel

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/antiabuse/wire"
)

type applicationResult struct {
	work      *work
	source    string
	signature string
	err       error
}

func ruleSignature(rules []wire.Rule) string {
	body, _ := json.Marshal(rules)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func (c *Controller) expectRules(rules map[string][]wire.Rule) {
	// A returning node must acknowledge a new decision even when it happens
	// to have the same signature as the last one before the outage.
	for source := range c.expected {
		if _, ok := rules[source]; !ok {
			delete(c.expected, source)
			delete(c.applied, source)
		}
	}
	for source, values := range rules {
		c.expected[source] = ruleSignature(values)
	}
}

func (c *Controller) isApplied(sources []string) bool {
	reporting := false
	for _, source := range sources {
		expected, ok := c.expected[source]
		if !ok {
			continue
		}
		reporting = true
		if c.applied[source] != expected {
			return false
		}
	}
	return reporting
}

func (c *Controller) appliedResult(result applicationResult) {
	w := c.view.Load()
	if w == nil || w != result.work || c.expected[result.source] != result.signature {
		return
	}
	if result.err != nil {
		delete(c.applied, result.source)
	} else {
		c.applied[result.source] = result.signature
	}
	c.evaluate(w)
}

func (c *Controller) recordEvents(w *work, rules map[string][]wire.Rule, view *statusView) {
	if c.lastEvent == nil {
		c.lastEvent = map[string]string{}
	}
	if c.activeExcess == nil {
		active, err := c.store.activeExcesses()
		if err != nil {
			log.Print("IP control: could not load confirmed excesses")
			return
		}
		c.activeExcess = active
	}
	current := appliedRestrictions(w, rules, view)
	events, changes := c.admissionChanges(w, view, current)
	if err := c.store.saveAdmissionEvents(events, changes); err != nil {
		log.Print("IP control: could not store admission events")
		return
	}
	for id, signature := range current {
		c.lastEvent[id] = signature
	}
	for _, value := range changes {
		key := fmt.Sprintf("%d:%d", value.ClientID, value.CreatedAt)
		if value.Active {
			c.activeExcess[key] = true
		} else {
			delete(c.activeExcess, key)
		}
	}
	pruneMissingClients(c.lastEvent, w.clients)
	pruneMissingClients(c.activeExcess, w.clients)
}

func pruneMissingClients[T any](values map[string]T, clients map[string]uint) {
	for id := range values {
		if _, exists := clients[id]; !exists {
			delete(values, id)
		}
	}
}

func (c *Controller) admissionChanges(w *work, view *statusView, current map[string]string) ([]ipmodel.Event, []ipmodel.Excess) {
	var events []ipmodel.Event
	var changes []ipmodel.Excess
	for key, signature := range current {
		row := view.clients[w.clients[key]]
		// An applied denial may be provisional during network handover.
		// Only the engine's settled decision starts or ends an excess episode.
		confirmed := !row.Checking && row.Denied > 0
		changed := !row.Checking && confirmed != c.activeExcess[key]
		if !changed && c.lastEvent[key] == signature {
			continue
		}
		event := admissionEvent(w, view, key, c.now())
		if changed {
			changes = append(changes, ipmodel.Excess{ClientID: event.ClientID, CreatedAt: event.CreatedAt,
				LastExceededAt: event.At, Active: confirmed})
			if confirmed {
				event.Code = ipmodel.ExcessEvent
			}
		}
		events = append(events, event)
	}
	return events, changes
}

func appliedRestrictions(w *work, rules map[string][]wire.Rule, view *statusView) map[string]string {
	current := map[string]string{}
	for _, values := range rules {
		for _, value := range values {
			if !view.clients[w.clients[value.Client]].Applied {
				continue
			}
			if len(value.Denied) == 0 {
				current[value.Client] = ""
				continue
			}
			denied := slices.Clone(value.Denied)
			slices.SortFunc(denied, func(a, b netip.Prefix) int { return a.Addr().Compare(b.Addr()) })
			current[value.Client] = ruleSignature([]wire.Rule{{Denied: denied}})
		}
	}
	return current
}

func identityBirth(key string) int64 {
	_, birth, _ := strings.Cut(key, ":")
	created, _ := strconv.ParseInt(birth, 10, 64)
	return created
}

func admissionEvent(w *work, view *statusView, key string, now time.Time) ipmodel.Event {
	row := view.clients[w.clients[key]]
	return ipmodel.Event{At: now.Unix(), ClientID: w.clients[key], CreatedAt: identityBirth(key),
		Code: "admission_changed", Denied: uint32(row.Denied), ActiveCount: row.ActiveCount,
		Limit: &row.Limit, Checking: &row.Checking}
}
