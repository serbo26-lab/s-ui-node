package service

import (
	"crypto/rand"
	"encoding/json"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	ipcontrol "github.com/alireza0/s-ui/antiabuse/panel"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/util/common"
	"github.com/alireza0/s-ui/warp"
	"gorm.io/gorm"
)

var (
	lastUpdate   atomic.Int64
	changeScope  = rand.Text()
	changeNumber atomic.Uint64
	corePtr      *core.Core

	// Serialises whole start/stop/restart/maintenance sequences, not just a
	// flag: corePtr.IsRunning() is false for the seconds a start takes.
	// Outer lock; core.Core.mu is the inner one.
	lifecycleMu sync.Mutex

	failMu            sync.Mutex
	lastStartFailTime time.Time
	startCooldown     = 15 * time.Second
)

type ConfigService struct {
	ClientService
	TlsService
	SettingService
	InboundService
	OutboundService
	ServicesService
	EndpointService
}

// SingBoxConfig is the shape GetConfig decodes the stored base config into
// before filling in the objects held in the database. Every top-level sing-box
// key has to be listed here: anything missing is silently dropped on the way
// through, even when the operator wrote it by hand.
type SingBoxConfig struct {
	Schema string          `json:"$schema,omitempty"`
	Log    json.RawMessage `json:"log"`
	Dns    json.RawMessage `json:"dns"`
	Ntp    json.RawMessage `json:"ntp"`
	// Global certificate store settings, and the shared certificate providers
	// referenced by tag from a TLS config's certificate_provider. Providers are
	// edited alongside the TLS configs but stored in the base config.
	Certificate          json.RawMessage   `json:"certificate,omitempty"`
	CertificateProviders []json.RawMessage `json:"certificate_providers,omitempty"`
	// Named HTTP clients, referenced by remote rule-sets and by
	// route.default_http_client.
	HTTPClients       []json.RawMessage `json:"http_clients,omitempty"`
	NetworkNamespaces []json.RawMessage `json:"network_namespaces,omitempty"`
	Inbounds          []json.RawMessage `json:"inbounds"`
	Outbounds         []json.RawMessage `json:"outbounds"`
	Services          []json.RawMessage `json:"services"`
	Endpoints         []json.RawMessage `json:"endpoints"`
	Route             json.RawMessage   `json:"route"`
	Experimental      json.RawMessage   `json:"experimental"`
}

func NewConfigService(core *core.Core) *ConfigService {
	corePtr = core
	return &ConfigService{}
}

func (s *ConfigService) GetConfig(data string) (*[]byte, error) {
	var err error
	if len(data) == 0 {
		data, err = s.SettingService.GetConfig()
		if err != nil {
			return nil, err
		}
	}
	singboxConfig := SingBoxConfig{}
	err = json.Unmarshal([]byte(data), &singboxConfig)
	if err != nil {
		return nil, err
	}

	singboxConfig.Inbounds, err = s.InboundService.GetAllConfig(database.GetDB())
	if err != nil {
		return nil, err
	}
	singboxConfig.Outbounds, err = s.OutboundService.GetAllConfig(database.GetDB())
	if err != nil {
		return nil, err
	}
	singboxConfig.Services, err = s.ServicesService.GetAllConfig(database.GetDB())
	if err != nil {
		return nil, err
	}
	singboxConfig.Endpoints, err = s.EndpointService.GetAllConfig(database.GetDB())
	if err != nil {
		return nil, err
	}
	if err = ensureDefaultHTTPClient(&singboxConfig); err != nil {
		return nil, err
	}
	rawConfig, err := json.MarshalIndent(singboxConfig, "", "  ")
	if err != nil {
		return nil, err
	}
	return &rawConfig, nil
}

// defaultHTTPClientTag names the HTTP client remote rule-sets download over
// when the operator has not set one up.
const defaultHTTPClientTag = "default"

// ensureDefaultHTTPClient declares an HTTP client for remote rule-sets that
// name none. Left implicit, sing-box 1.14 downloads them over the default
// outbound and reports that fallback as deprecated; declaring a client with no
// detour says exactly the same thing. It is added to the generated config
// rather than to the stored one, so it also covers rule-sets added later.
//
// An operator who named a default themselves is left alone; one who only
// declared clients still gets a default, since otherwise the rule-sets that
// name none keep falling back.
func ensureDefaultHTTPClient(config *SingBoxConfig) error {
	if len(config.Route) == 0 {
		return nil
	}
	var route map[string]json.RawMessage
	if err := json.Unmarshal(config.Route, &route); err != nil {
		// A route section the panel cannot read is passed through untouched.
		return nil
	}
	if raw, ok := route["default_http_client"]; ok && !isEmptyRawJSON(raw) {
		return nil
	}
	if !hasImplicitHTTPClientRuleSet(route["rule_set"]) {
		return nil
	}

	tagName := unusedHTTPClientTag(config.HTTPClients)
	client, err := json.Marshal(map[string]string{"tag": tagName})
	if err != nil {
		return err
	}
	tag, err := json.Marshal(tagName)
	if err != nil {
		return err
	}
	route["default_http_client"] = tag
	encodedRoute, err := json.Marshal(route)
	if err != nil {
		return err
	}
	config.HTTPClients = append(config.HTTPClients, client)
	config.Route = encodedRoute
	return nil
}

// unusedHTTPClientTag names the added client without colliding with one the
// operator declared.
func unusedHTTPClientTag(clients []json.RawMessage) string {
	taken := make(map[string]struct{}, len(clients))
	for _, client := range clients {
		var fields struct {
			Tag string `json:"tag"`
		}
		if err := json.Unmarshal(client, &fields); err == nil && fields.Tag != "" {
			taken[fields.Tag] = struct{}{}
		}
	}
	tag := defaultHTTPClientTag
	for i := 2; ; i++ {
		if _, exists := taken[tag]; !exists {
			return tag
		}
		tag = defaultHTTPClientTag + "-" + strconv.Itoa(i)
	}
}

// hasImplicitHTTPClientRuleSet reports whether any remote rule-set would fall
// back to the implicit default HTTP client.
func hasImplicitHTTPClientRuleSet(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var ruleSets []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &ruleSets); err != nil {
		return false
	}
	for _, ruleSet := range ruleSets {
		var ruleSetType string
		if err := json.Unmarshal(ruleSet["type"], &ruleSetType); err != nil || ruleSetType != "remote" {
			continue
		}
		if httpClient, ok := ruleSet["http_client"]; !ok || isEmptyRawJSON(httpClient) {
			return true
		}
	}
	return false
}

func isEmptyRawJSON(raw json.RawMessage) bool {
	switch string(raw) {
	case "", "null", `""`, "{}", "[]":
		return true
	}
	return false
}

// inMaintenance reports whether the operator has asked for the core to stay
// stopped. It is checked here rather than at each caller because five different
// paths start the core -- boot, the five-second watchdog, every config save,
// the scheduled traffic reset and a base config change -- and a maintenance
// mode that any one of them could undo would not be one.
func (s *ConfigService) inMaintenance() bool {
	maintenance, err := s.SettingService.GetMaintenance()
	if err != nil {
		logger.Warning("unable to read maintenance setting, assuming off:", err)
		return false
	}
	return maintenance
}

// StartCore starts the core if it is not already running. It does not queue:
// the five-second watchdog calls this, so a caller that finds a sequence in
// flight returns rather than piling up behind it.
func (s *ConfigService) StartCore() error {
	if !lifecycleMu.TryLock() {
		return nil
	}
	defer lifecycleMu.Unlock()
	return s.startCoreLocked(false)
}

// startCoreLocked starts the core. The caller must hold lifecycleMu.
// bypassCooldown is set for operator actions, so a recent failure cannot make
// a button press silently do nothing.
func (s *ConfigService) startCoreLocked(bypassCooldown bool) error {
	// Re-checked under the lock: maintenance can be switched on while this
	// goroutine was waiting.
	if s.inMaintenance() {
		return nil
	}
	if corePtr.IsRunning() {
		return nil
	}
	if !bypassCooldown && coolingDown() {
		logger.Info("start core cooldown ", startCooldown/time.Second, " seconds")
		return nil
	}

	logger.Info("starting core")
	rawConfig, err := s.GetConfig("")
	if err != nil {
		return err
	}
	if err = startPanelCore(*rawConfig); err != nil {
		failMu.Lock()
		lastStartFailTime = time.Now()
		failMu.Unlock()
		logger.Error("start sing-box err:", err.Error())
		return err
	}
	// Cleared on success, or one failure arms the cooldown forever.
	failMu.Lock()
	lastStartFailTime = time.Time{}
	failMu.Unlock()
	logger.Info("sing-box started")
	return nil
}

// coolingDown reports whether a start failed recently enough that the watchdog
// should hold off.
func coolingDown() bool {
	failMu.Lock()
	defer failMu.Unlock()
	return time.Since(lastStartFailTime) < startCooldown
}

// RestartCore stops and starts the core as one sequence. It blocks rather than
// bailing out like StartCore, so an operator action cannot report success with
// the core left down.
func (s *ConfigService) RestartCore() error {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()

	if s.inMaintenance() {
		return common.NewError("core is stopped for maintenance")
	}
	if err := s.stopCoreLocked(); err != nil {
		return err
	}
	return s.startCoreLocked(true)
}

func (s *ConfigService) restartCoreWithConfig(config json.RawMessage) error {
	if !lifecycleMu.TryLock() {
		return nil
	}
	defer lifecycleMu.Unlock()

	if s.inMaintenance() {
		// The config is saved either way; it takes effect when the core is
		// started again.
		return nil
	}

	if corePtr.IsRunning() {
		if err := s.stopCoreLocked(); err != nil {
			logger.Error("restart sing-box err (stop):", err.Error())
			return err
		}
	}
	rawConfig, err := s.GetConfig(string(config))
	if err != nil {
		logger.Error("restart sing-box err (get config):", err.Error())
		return err
	}
	if err := startPanelCore(*rawConfig); err != nil {
		logger.Error("restart sing-box err (start):", err.Error())
		return err
	}
	logger.Info("sing-box restarted with new config")
	return nil
}

// SetMaintenance takes the core out of service, or puts it back. The setting is
// written first so the watchdog will not restart what was just stopped, and the
// blocking lock means an in-flight start has finished before we look at
// IsRunning().
func (s *ConfigService) SetMaintenance(enabled bool) error {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()

	if err := s.SettingService.SetMaintenance(enabled); err != nil {
		return err
	}
	if enabled {
		if !corePtr.IsRunning() {
			return nil
		}
		logger.Warning("maintenance mode on: stopping core, clients cannot connect until it is turned off")
		return s.stopCoreLocked()
	}
	logger.Info("maintenance mode off: starting core")
	return s.startCoreLocked(true)
}

func (s *ConfigService) StopCore() error {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	return s.stopCoreLocked()
}

// stopCoreLocked stops the core. The caller must hold lifecycleMu.
func (s *ConfigService) stopCoreLocked() error {
	box := corePtr.GetInstance()
	err := corePtr.Stop()
	if box != nil {
		age, _ := s.SettingService.GetTrafficAge()
		bucket, _ := s.SettingService.GetStatsBucketSeconds()
		if saveErr := saveTrackerStats(box.SessionTracker(), age > 0, bucket, true); saveErr != nil {
			logger.Warning("failed to commit final traffic sample: ", saveErr)
		}
	}
	if err == nil {
		logger.Info("sing-box stopped")
	}
	return err
}

func (s *ConfigService) CheckOutbound(tag string, link string) core.CheckOutboundResult {
	if tag == "" {
		return core.CheckOutboundResult{Error: "missing query parameter: tag"}
	}
	if corePtr == nil {
		return core.CheckOutboundResult{Error: "core not running"}
	}
	return corePtr.CheckOutbound(tag, link)
}

type configSave struct {
	resourceDelete                         *resourceDelete
	outboundImport                         *outboundImport
	settingsBase                           map[string]string
	clientBase                             map[uint]string
	object, action                         string
	data                                   json.RawMessage
	initUsers, actor, hostname, configBase string
}

func (s *ConfigService) Save(obj, act string, data json.RawMessage, initUsers, loginUser, hostname, configBase string) (objs []string, err error) {
	request := configSave{
		object: obj, action: act, data: data, initUsers: initUsers,
		actor: loginUser, hostname: hostname, configBase: configBase,
	}
	return s.save(request, nil)
}

// A failed hot import removes its own runtime tag before another writer
// or a restart can reuse it. Keep the lock through commit and compensation.
func localCoreSave(object string) bool {
	return object == "clients" || object == "inbounds" || object == "outbounds"
}

func (s *ConfigService) save(request configSave, condition *clientPrecondition) (objs []string, err error) {
	obj, act, data := request.object, request.action, request.data
	initUsers, loginUser := request.initUsers, request.actor
	hostname, configBase := request.hostname, request.configBase
	objs = []string{obj}
	if localCoreSave(obj) {
		lifecycleMu.Lock()
		defer lifecycleMu.Unlock()
	}
	if request.resetsLocalUsage() {
		if err := flushLocalUsage(); err != nil {
			return nil, err
		}
	}
	// Set when the config object changed. The restart waits for the commit, or
	// a later rollback leaves the core running a config that was never saved.
	var restartWith json.RawMessage

	db := database.GetDB()
	tx := db.Begin()
	if tx.Error != nil {
		return nil, tx.Error
	}
	var ownership localOwnerChange
	defer s.finishSave(tx, &objs, &err, &restartWith, &ownership, request.outboundImport)

	if err := request.resourceDelete.check(tx, obj); err != nil {
		return nil, err
	}
	switch obj {
	case "clients":
		var refresh bool
		refresh, err = s.saveClientChanges(tx, &request, condition, &ownership)
		act, data = request.action, request.data
		if refresh {
			objs = append(objs, "inbounds")
		}
	case "tls":
		err = s.TlsService.Save(tx, act, data, hostname)
		objs = append(objs, "clients", "inbounds")
	case "inbounds":
		err = s.InboundService.saveInbound(tx, act, data, initUsers, hostname, &ownership)
		objs = append(objs, "clients")
	case "outbounds":
		err = s.OutboundService.saveOutbound(tx, act, data, request.outboundImport)
	case "services":
		err = s.ServicesService.Save(tx, act, data)
	case "endpoints":
		err = s.EndpointService.Save(tx, act, data)
	case "config":
		if err = s.SettingService.checkConfigBase(tx, configBase); err != nil {
			return nil, err
		}
		err = s.SettingService.SaveConfig(tx, data)
		if err != nil {
			return nil, err
		}
		configData := make(json.RawMessage, len(data))
		copy(configData, data)
		restartWith = configData
	case "settings":
		var rebuild bool
		rebuild, err = s.saveSettingsPatch(tx, request)
		data = redactShadowrocketSettings(data)
		if rebuild {
			objs = append(objs, "clients")
		}
	default:
		return nil, common.NewError("unknown object: ", obj)
	}
	if err != nil {
		return nil, err
	}

	dt := time.Now().Unix()
	err = tx.Create(&model.Changes{
		DateTime: dt,
		Actor:    loginUser,
		Key:      obj,
		Action:   act,
		Obj:      data,
	}).Error
	if err != nil {
		return nil, err
	}

	return objs, nil
}

// A conditional write may replace action and data with the exact change
// applied. Keep the same request for the transaction's change record.
func (s *ConfigService) saveClientChanges(tx *gorm.DB, request *configSave, condition *clientPrecondition, ownership *localOwnerChange) (bool, error) {
	if request.clientBase != nil {
		if err := request.checkEditorClients(tx); err != nil {
			return false, err
		}
	}
	var inboundIDs []uint
	var err error
	if condition == nil {
		inboundIDs, err = s.ClientService.saveClients(tx, request)
	} else {
		inboundIDs, err = s.ClientService.saveIfCurrent(tx, *condition, request)
	}
	if err != nil || len(inboundIDs) == 0 {
		return false, err
	}
	if err := ownership.stage(tx); err != nil {
		return false, err
	}
	if err := s.InboundService.updateInboundsUsers(tx, inboundIDs, ownership); err != nil {
		return false, common.NewErrorf("failed to update users for inbounds: %v", err)
	}
	return true, nil
}

// A change to the remark prefix must rebuild stored links in the same
// transaction. Report whether the client list also needs refreshing.
func (s *ConfigService) saveSettingsPatch(tx *gorm.DB, request configSave) (bool, error) {
	if err := request.checkSettingsBase(tx); err != nil {
		return false, err
	}
	prefix := s.SettingService.SubRemarkPrefix(tx)
	if err := s.SettingService.Save(tx, request.data); err != nil {
		return false, err
	}
	if s.SettingService.SubRemarkPrefix(tx) == prefix {
		return false, nil
	}
	var inbounds []model.Inbound
	if err := tx.Model(model.Inbound{}).Preload("Tls").Find(&inbounds).Error; err != nil {
		return false, err
	}
	return true, s.ClientService.UpdateLinksByInboundChange(tx, &inbounds, request.hostname, "")
}

// MarkChanged preserves the seconds-based last-update contract for older
// clients. New pages compare an opaque process-specific sequence instead.
func MarkChanged(at int64) {
	lastUpdate.Store(at)
	changeNumber.Add(1)
}

func ChangeStamp() string {
	return changeScope + "-" + strconv.FormatUint(changeNumber.Load(), 10)
}

func (s *ConfigService) CheckChanges(lu string) (bool, error) {
	if lu == "" {
		return true, nil
	}
	intLu, err := strconv.ParseInt(lu, 10, 64)
	if err != nil {
		return false, err
	}
	if lastUpdate.CompareAndSwap(0, time.Now().Unix()) {
		// The first poll since this process started. Its page was loaded from
		// an earlier process, whose data may since have been replaced -- by a
		// restore, say, whose changes log says nothing newer than the page
		// (#1374) -- so every page reloads once.
		return true, nil
	}
	return lastUpdate.Load() > intLu, nil
}

func (s *ConfigService) GetChanges(actor string, chngKey string, count string) []model.Changes {
	c, _ := strconv.Atoi(count)
	db := database.GetDB()
	tx := db.Model(model.Changes{}).Where("`id` > 0")
	if len(actor) > 0 {
		tx = tx.Where("`actor` = ?", actor)
	}
	if len(chngKey) > 0 {
		tx = tx.Where("`key` = ?", chngKey)
	}
	var chngs []model.Changes
	err := tx.Order("`id` desc").Limit(c).Scan(&chngs).Error
	if err != nil {
		logger.Warning(err)
	}
	return chngs
}

func (s *ConfigService) finishSave(tx *gorm.DB, objects *[]string, saveError *error, restartWith *json.RawMessage, ownership *localOwnerChange, batch *outboundImport) {
	committed := false
	defer func() {
		ownership.finish(committed)
		if !committed && batch != nil {
			batch.rollback()
		}
		if !committed && ownership.runtimeModified {
			s.recoverRejectedRuntime()
		}
	}()
	// A panic leaves err nil, which would otherwise commit a half-applied
	// transaction while gin tells the operator the save failed.
	if r := recover(); r != nil {
		tx.Rollback()
		panic(r)
	}
	if *saveError != nil {
		tx.Rollback()
		return
	}
	if cErr := tx.Commit().Error; cErr != nil {
		*saveError = cErr
		*objects = nil
		logger.Error("failed to commit config save: ", cErr)
		return
	}
	committed = true
	MarkChanged(time.Now().Unix())
	ipcontrol.Notify()
	if len(*objects) > 0 && (*objects)[0] == "clients" {
		warp.Notify()
	}
	if *restartWith != nil {
		// A restart takes seconds. Run it outside the HTTP handler after commit.
		go s.restartCommittedConfig(*restartWith)
		return
	}
	// Try to start core if it is not running
	if !corePtr.IsRunning() {
		if localCoreSave((*objects)[0]) {
			_ = s.startCoreLocked(false)
		} else {
			_ = s.StartCore()
		}
	}
}

func (s *ConfigService) restartCommittedConfig(config json.RawMessage) {
	// This goroutine is outside Gin's recovery middleware.
	defer func() {
		if r := recover(); r != nil {
			logger.Error("panic while restarting core with new config: ", r)
		}
	}()
	_ = s.restartCoreWithConfig(config)
}

// A partial hot update or deferred constraint left the running users or
// listeners different from the rolled-back database. The lifecycle lock is
// still held. Reopen only from stored data.
func (s *ConfigService) recoverRejectedRuntime() {
	if err := s.stopCoreLocked(); err != nil {
		logger.Error("failed to stop core after rejected local save: ", err)
		return
	}
	if err := s.startCoreLocked(true); err != nil {
		logger.Error("failed to restore core after rejected local save: ", err)
	}
}
