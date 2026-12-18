package nodes

import "testing"

func TestQuotaBoundaryStopsAgentGrantsAndPublication(t *testing.T) {
	db, node, client := fixture(t)
	confirm(t, db, node)
	requireNodeTestSuccess(t, db.First(&node, node.Id).Error)
	client.Volume, client.Up = 100, 40
	for _, row := range []struct {
		down int64
		want int
	}{{59, 1}, {60, 0}, {61, 0}, {0, 1}} {
		client.Down = row.down
		requireNodeTestSuccess(t, db.Save(&client).Error)
		access, err := compileAccess(db, node, false, false)
		requireNodeTestSuccess(t, err)
		links, err := ClientInbounds(db, client)
		requireNodeTestSuccess(t, err)
		if len(access.Clients) != row.want || len(links) != row.want {
			t.Errorf("down %d: grants=%d links=%d, want %d", row.down, len(access.Clients), len(links), row.want)
		}
	}
}
