package service

import (
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/util/common"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type onlines struct {
	Inbound  []string `json:"inbound,omitempty"`
	User     []string `json:"user,omitempty"`
	Outbound []string `json:"outbound,omitempty"`
}

var (
	// Guards both values below: SaveStats runs on the ten-second cron while
	// GetOnlines is read from a gin handler.
	saveStatsMu     sync.Mutex
	statsMu         sync.Mutex
	onlineResources = &onlines{}
	// Early counter drains belong to the next regular online sample.
	sinceTick onlines

	// Traffic drained from the core that has not reached the database yet.
	// GetStats is destructive (it Swap(0)s every counter), so without this a
	// single SQLITE_BUSY loses the whole ten-second window for every user.
	pendingStats []model.Stats
)

type StatsService struct {
}

func currentTracker() *core.SessionTracker {
	var tracker *core.SessionTracker
	if corePtr != nil {
		if box := corePtr.GetInstance(); box != nil {
			tracker = box.SessionTracker()
		}
	}
	return tracker
}

func (s *StatsService) SaveStats(enableTraffic bool, bucketSeconds int64) error {
	return saveTrackerStats(currentTracker(), enableTraffic, bucketSeconds, true)
}

func includeTags(tags, extra []string) []string {
	if len(extra) == 0 {
		return tags
	}
	tags = append(tags, extra...)
	slices.Sort(tags)
	return slices.Compact(tags)
}

// Keep the ten-second online window independent of how often operators
// reset counters. Only a regular tick or a final stop publishes a new list.
// Caller holds statsMu.
func recordActivity(sample *onlines, publish bool) {
	sample.User = includeTags(sample.User, sinceTick.User)
	sample.Inbound = includeTags(sample.Inbound, sinceTick.Inbound)
	sample.Outbound = includeTags(sample.Outbound, sinceTick.Outbound)
	if publish {
		onlineResources = sample
		sinceTick = onlines{}
	} else {
		sinceTick = *sample
	}
}

// The final drain after a clean stop uses the same commit and retry policy
// as a periodic sample. A stopped core may still have pending writes.
func saveTrackerStats(tracker *core.SessionTracker, enableTraffic bool, bucketSeconds int64, publish bool) (err error) {
	saveStatsMu.Lock()
	defer saveStatsMu.Unlock()
	var drained []model.Stats
	if tracker != nil {
		drained = *tracker.GetStats()
	}
	if corePtr != nil {
		drained = append(drained, corePtr.DrainFailedStats()...)
	}

	statsMu.Lock()
	// Anything a previous cycle could not commit goes in ahead of this one,
	// folded so a run of failed cycles cannot grow it without bound (#1294).
	batch := mergeStats(append(pendingStats, drained...))
	pendingStats = nil
	online := &onlines{}
	statsMu.Unlock()

	if len(batch) == 0 {
		statsMu.Lock()
		recordActivity(online, publish)
		statsMu.Unlock()
		return nil
	}

	db := database.GetDB()
	tx := db.Begin()
	uncertain := 0
	defer func() {
		if err == nil {
			if cErr := tx.Commit().Error; cErr != nil {
				err = cErr
			}
		} else {
			tx.Rollback()
		}
		if err == nil && uncertain > 0 && logger.GetLogger() != nil {
			logger.Warningf("local traffic period uncertain for %d accounts, unclassified bytes included only in lifetime totals", uncertain)
		}
		statsMu.Lock()
		if err != nil {
			// Hold the drained traffic for the next cycle rather than dropping
			// it on the floor.
			pendingStats = batch
		} else {
			recordActivity(online, publish)
		}
		statsMu.Unlock()
	}()

	current, accounts, err := currentTrafficNames(tx, batch)
	if err != nil {
		return err
	}
	batch = current
	if len(batch) == 0 {
		return nil
	}
	now := time.Now().Unix()

	userTraffic := aggregateTraffic(batch, online)
	uncertain, err = chargeUserTraffic(tx, userTraffic, accounts, now)
	if err != nil {
		return err
	}
	if !enableTraffic {
		return nil
	}
	return saveTrafficChart(tx, batch, now, bucketSeconds)
}

func saveTrafficChart(tx *gorm.DB, batch []model.Stats, now, bucketSeconds int64) error {
	// A settings save may have disabled history since the collector started.
	if enabled, err := database.TrafficHistoryEnabled(tx); err != nil || !enabled {
		return err
	}
	// Round each sample down to its bucket and upsert, so all 10s cycles within
	// the same bucket accumulate into one row per (resource, tag, direction).
	if bucketSeconds < 1 {
		bucketSeconds = 1
	}
	bucket := now - (now % bucketSeconds)
	chart := slices.Clone(batch)
	for i := range chart {
		chart[i].Id = 0
		chart[i].DateTime = bucket
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "resource"}, {Name: "tag"}, {Name: "date_time"}, {Name: "direction"}},
		DoUpdates: clause.Assignments(map[string]interface{}{"traffic": gorm.Expr(model.StatsAddSQL)}),
	}).CreateInBatches(&chart, statsInsertBatch).Error
}

type clientUsage struct {
	up, down, at int64
	history      *model.UsageHistory
}

func appendOnlineTag(tags []string, seen map[string]bool, tag string) []string {
	if seen[tag] {
		return tags
	}
	seen[tag] = true
	return append(tags, tag)
}

func aggregateTraffic(batch []model.Stats, online *onlines) map[core.TrafficOwner]*clientUsage {
	// Aggregate per-resource so each active inbound/outbound/user is reported
	// online once (a tag may now appear in both directions), and each user's
	// up+down collapse into a single UPDATE.
	userTraffic := map[core.TrafficOwner]*clientUsage{}
	seenInbound := map[string]bool{}
	seenOutbound := map[string]bool{}
	for _, stat := range batch {
		switch stat.Resource {
		case "inbound":
			online.Inbound = appendOnlineTag(online.Inbound, seenInbound, stat.Tag)
		case "outbound":
			online.Outbound = appendOnlineTag(online.Outbound, seenOutbound, stat.Tag)
		case "user":
			owner := core.TrafficOwner{ID: stat.OwnerID, CreatedAt: stat.OwnerCreated, Name: stat.Tag}
			t, ok := userTraffic[owner]
			if !ok {
				t = &clientUsage{}
				userTraffic[owner] = t
				online.User = append(online.User, stat.Tag)
			}
			t.at = max(t.at, stat.DateTime)
			t.history = mergeUsageHistory(t.history, stat.UsageHistory)
			if stat.Direction {
				t.up = model.AddTraffic(t.up, stat.Traffic)
			} else {
				t.down = model.AddTraffic(t.down, stat.Traffic)
			}
		}
	}

	return userTraffic
}

func chargeUserTraffic(tx *gorm.DB, userTraffic map[core.TrafficOwner]*clientUsage, accounts map[uint]model.Client, now int64) (int, error) {
	uncertain := 0
	for owner, t := range userTraffic {
		update := map[string]interface{}{"online_at": gorm.Expr("MAX(COALESCE(online_at, 0), ?)", min(t.at, now))}
		if t.localCharges(accounts[owner.ID], now, update) {
			uncertain++
		}
		err := tx.Model(model.Client{}).Where("id = ? AND COALESCE(created_at, 0) = ?", owner.ID, owner.CreatedAt).Updates(update).Error
		if err != nil {
			return 0, err
		}
	}

	return uncertain, nil
}

// Rows per INSERT, well under SQLite's 32766 bound variables at 5 per row, so
// a server with thousands of active users still saves in one cycle.
const statsInsertBatch = 1000

// mergeStats folds rows of the same (resource, tag, direction) into one. Every
// row is stamped with the current bucket before the insert, so nothing is lost.
func mergeStats(rows []model.Stats) []model.Stats {
	type key struct {
		resource     string
		tag          string
		direction    bool
		ownerID      uint
		ownerCreated int64
	}
	index := make(map[key]int, len(rows))
	merged := make([]model.Stats, 0, len(rows))
	for _, row := range rows {
		if row.Traffic <= 0 {
			continue
		}
		k := key{row.Resource, row.Tag, row.Direction, row.OwnerID, row.OwnerCreated}
		if i, ok := index[k]; ok {
			merged[i].Traffic = model.AddTraffic(merged[i].Traffic, row.Traffic)
			merged[i].DateTime = max(merged[i].DateTime, row.DateTime)
			merged[i].UsageHistory = mergeUsageHistory(merged[i].UsageHistory, row.UsageHistory)
			continue
		}
		index[k] = len(merged)
		merged = append(merged, row)
	}
	return merged
}

func (s *StatsService) GetStats(resource string, tag string, limit int, start int64, end int64) (any, error) {
	var err error
	var result []model.Stats

	// Custom range when both start and end are provided, otherwise the last
	// `limit` hours up to now.
	var startTime, endTime int64
	if start > 0 && end > start {
		startTime, endTime = start, end
	} else {
		endTime = time.Now().Unix()
		startTime = endTime - (int64(limit) * 3600)
	}

	db := database.GetDB()
	resources := []string{resource}
	switch resource {
	case "client":
		resources = []string{"user", "node_user"}
	case "endpoint":
		resources = []string{"inbound", "outbound"}
	}
	err = db.Model(model.Stats{}).Where("resource in ? AND tag = ? AND date_time > ? AND date_time <= ?", resources, tag, startTime, endTime).Order("date_time ASC").Scan(&result).Error
	if err != nil {
		return nil, err
	}

	bucketSeconds := chartInterval(resource, result)
	numBuckets := 360
	if maxBuckets := (endTime - startTime) / bucketSeconds; maxBuckets < int64(numBuckets) {
		numBuckets = int(maxBuckets)
	}
	if numBuckets < 1 {
		numBuckets = 1
	}

	return s.downsampleStats(result, startTime, endTime, numBuckets), nil
}

// Keep full local resolution if this client only has local samples in range.
func chartInterval(resource string, rows []model.Stats) int64 {
	settings := &SettingService{}
	if resource == "node" || resource == "node_user" {
		seconds, _ := settings.GetNodeStatsBucketSeconds()
		return max(1, seconds)
	}
	seconds, _ := settings.GetStatsBucketSeconds()
	if resource == "client" && slices.ContainsFunc(rows, func(row model.Stats) bool { return row.Resource == "node_user" }) {
		remote, _ := settings.GetNodeStatsBucketSeconds()
		if !slices.ContainsFunc(rows, func(row model.Stats) bool { return row.Resource == "user" }) {
			return max(1, remote)
		}
		seconds = max(seconds, remote)
	}
	return max(1, seconds)
}

func (s *StatsService) downsampleStats(stats []model.Stats, startTime, endTime int64, numBuckets int) any {
	result := make(map[int64][]int64)
	bucketSpan := (endTime - startTime) / int64(numBuckets)
	if bucketSpan == 0 {
		bucketSpan = 1
	}

	for _, r := range stats {
		bucket := (r.DateTime - startTime) / bucketSpan
		if bucket < 0 {
			bucket = 0
		}
		if bucket >= int64(numBuckets) {
			bucket = int64(numBuckets) - 1
		}
		if _, ok := result[bucket]; !ok {
			result[bucket] = []int64{0, 0}
		}
		if r.Direction {
			result[bucket][0] = model.AddTraffic(result[bucket][0], r.Traffic)
		} else {
			result[bucket][1] = model.AddTraffic(result[bucket][1], r.Traffic)
		}
	}

	return map[string]any{"stats": result, "startTime": startTime, "bucketSpan": bucketSpan, "numBuckets": numBuckets}
}

func (s *StatsService) GetOnlines() (onlines, error) {
	statsMu.Lock()
	defer statsMu.Unlock()
	// Copied: the caller must not hold slices the next cron tick replaces.
	return onlines{
		Inbound:  append([]string(nil), onlineResources.Inbound...),
		User:     append([]string(nil), onlineResources.User...),
		Outbound: append([]string(nil), onlineResources.Outbound...),
	}, nil
}

// GetSessions lists the live routed connections, narrowed to one user, inbound
// or outbound. Sorted newest first so the panel shows fresh connections on top.
func (s *StatsService) GetSessions(resource string, tag string) ([]core.SessionInfo, error) {
	if corePtr == nil || !corePtr.IsRunning() {
		return []core.SessionInfo{}, nil
	}
	box := corePtr.GetInstance()
	if box == nil {
		return []core.SessionInfo{}, nil
	}
	sessions := box.SessionTracker().Sessions()
	if tag != "" {
		var match func(core.SessionInfo) bool
		switch resource {
		case "user":
			match = func(session core.SessionInfo) bool { return session.User == tag }
		case "inbound":
			match = func(session core.SessionInfo) bool { return session.Inbound == tag }
		case "outbound":
			match = func(session core.SessionInfo) bool { return session.Outbound == tag }
		case "endpoint":
			// An endpoint can serve either side, so it is matched on both.
			match = func(session core.SessionInfo) bool {
				return session.Inbound == tag || session.Outbound == tag
			}
		default:
			return nil, common.NewError("unknown resource: ", resource)
		}
		filtered := sessions[:0]
		for _, session := range sessions {
			if match(session) {
				filtered = append(filtered, session)
			}
		}
		sessions = filtered
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].CreatedAt > sessions[j].CreatedAt
	})
	return sessions, nil
}

// CloseUserSessions disconnects a user: every routed connection of theirs is
// closed, and so is every protocol-level session that has one of its own, which
// is what a multiplex or QUIC client would otherwise keep using. The user stays
// enabled, so nothing stops them from connecting again.
func (s *StatsService) CloseUserSessions(user string) error {
	if user == "" {
		return common.NewError("empty user name")
	}
	if corePtr == nil || !corePtr.IsRunning() {
		return common.NewError("core is not running")
	}
	box := corePtr.GetInstance()
	if box == nil {
		return common.NewError("core is not running")
	}
	box.SessionTracker().CloseByUser(user)
	corePtr.KickUserSessions(user)
	return nil
}

// delOldStatsChunk caps how many rows one DELETE removes, so the write lock is
// released between chunks.
const delOldStatsChunk = 5000

// DelOldStats drops stats older than the retention window, in bounded chunks.
// One unbounded DELETE held the write lock past the busy timeout, which made
// the daily cleanup itself a cause of lost traffic accounting.
func (s *StatsService) DelOldStats(days int) error {
	oldTime := time.Now().AddDate(0, 0, -(days)).Unix()
	db := database.GetDB()
	for {
		res := db.Where("id IN (?)",
			db.Model(model.Stats{}).Select("id").Where("date_time < ?", oldTime).Limit(delOldStatsChunk),
		).Delete(model.Stats{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected < delOldStatsChunk {
			return nil
		}
	}
}
