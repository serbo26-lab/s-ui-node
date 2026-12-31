package nodes

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
)

// Never hold a SQLite transaction open during an RPC. On the first crossing
// per client, fetch all missing prefixes in one request. A lost response
// leaves these clients' cursors untouched for the next ordinary poll.
func reconcileClientTraffic(ctx context.Context, client *http.Client, node model.Node, sample *nodeagent.TrafficSample, started time.Time) error {
	db := database.GetDB()
	traffic, _ := ctx.Value(trafficConfigKey{}).(TrafficConfig)
	delivery := newUsageDelivery(started, traffic)
	if sample == nil || !sample.PeriodCuts {
		return delivery.store(db, node, sample)
	}
	delivery.pending = make(map[string]int64)
	if err := delivery.store(db, node, sample); err != nil {
		return err
	}
	if len(delivery.pending) > 0 {
		request := nodeagent.TrafficCutRequest{Process: sample.Process, Starts: delivery.pending}
		cuts, err := fetchTrafficCuts(ctx, client, node, request)
		if err != nil {
			return err
		}
		delivery.cuts = cuts.Users
		if err := delivery.store(db, node, sample); err != nil {
			return err
		}
	}
	if !delivery.deferred && len(sample.Receipt) == 64 {
		if _, err := hex.DecodeString(sample.Receipt); err != nil {
			return errTrafficAccounting
		}
		if control, ok := client.Transport.(*controlRoundTripper); ok {
			receipt := sample.Receipt
			control.usageReceipt.Store(&receipt)
		}
	}
	return nil
}

func fetchTrafficCuts(ctx context.Context, client *http.Client, node model.Node, request nodeagent.TrafficCutRequest) (nodeagent.TrafficCuts, error) {
	var cuts nodeagent.TrafficCuts
	data, err := json.Marshal(request)
	if err != nil {
		return cuts, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, node.Address+"/v2/traffic-cuts", bytes.NewReader(data))
	if err != nil {
		return cuts, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return cuts, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&cuts) != nil || cuts.Process != request.Process {
		return cuts, errTrafficAccounting
	}
	for id, start := range request.Starts {
		cut, ok := cuts.Users[id]
		if !ok || cut.StartNS != start || cut.Up < 0 || cut.Down < 0 {
			return cuts, errTrafficAccounting
		}
	}
	return cuts, nil
}
