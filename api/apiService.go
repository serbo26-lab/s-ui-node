package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"runtime"
	"strconv"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/util"
	"github.com/alireza0/s-ui/util/common"

	"github.com/gin-gonic/gin"
)

type ApiService struct {
	browserClients bool
	service.SettingService
	service.UserService
	service.ConfigService
	service.ClientService
	service.TlsService
	service.InboundService
	service.OutboundService
	service.EndpointService
	service.ServicesService
	service.PanelService
	service.StatsService
	service.ServerService
	service.UpdateService
}

func (a *ApiService) clients(id string) (any, error) {
	if a.browserClients {
		return a.ClientService.EditorClients(id)
	}
	return a.ClientService.Get(id)
}

func (a *ApiService) LoadData(c *gin.Context) {
	data, err := a.getData(c)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, data, nil)
}

func (a *ApiService) getData(c *gin.Context) (interface{}, error) {
	data := make(map[string]interface{}, 0)
	// Capture before reading. A commit during a full load must cause
	// another refresh, even if it landed in the very same second.
	stamp := service.ChangeStamp()
	isUpdated, current, err := a.ConfigService.CheckUpdateTime(c.Query("lu"))
	if previous := c.Query("changeStamp"); previous != "" {
		isUpdated = previous != stamp
		err = nil
	}
	if err != nil {
		return "", err
	}
	data["time"] = current
	onlines, err := a.StatsService.GetOnlines()

	// Carried on every poll so the panel can keep saying the core is down on
	// purpose, wherever the operator happens to be looking.
	maintenance, mErr := a.SettingService.GetMaintenance()
	if mErr != nil {
		logger.Warning("unable to read maintenance setting:", mErr)
	}
	data["maintenance"] = maintenance

	sysInfo := a.ServerService.GetSingboxInfo()
	// A core stopped on purpose is not a failure to report; without this the
	// panel raises the last log as an error on every poll of a quiet system.
	if sysInfo["running"] == false && !maintenance {
		logs := a.ServerService.GetLogs("1", "debug")
		if len(logs) > 0 {
			data["lastLog"] = logs[0]
		}
	}

	if err != nil {
		return "", err
	}
	data["onlines"] = onlines
	if !isUpdated && a.browserClients && c.Query("clientUsage") == "1" {
		rows, err := a.ClientService.EditorCounters()
		if err != nil {
			return nil, err
		}
		data["clientUsage"] = rows
	}
	if isUpdated {
		config, err := a.SettingService.GetConfig()
		if err != nil {
			return "", err
		}
		clients, err := a.clients("")
		if err != nil {
			return "", err
		}
		tlsConfigs, err := a.TlsService.GetAll()
		if err != nil {
			return "", err
		}
		inbounds, err := a.InboundService.GetAll()
		if err != nil {
			return "", err
		}
		outbounds, err := a.OutboundService.GetAll()
		if err != nil {
			return "", err
		}
		endpoints, err := a.EndpointService.GetAll()
		if err != nil {
			return "", err
		}
		services, err := a.ServicesService.GetAll()
		if err != nil {
			return "", err
		}
		rules, err := a.RouteRuleService.GetAll()
		if err != nil {
			return "", err
		}
		dnsServers, err := a.DnsServerService.GetAll()
		if err != nil {
			return "", err
		}
		dnsRules, err := a.DnsRuleService.GetAll()
		if err != nil {
			return "", err
		}
		subURI, err := a.SettingService.GetFinalSubURI(getHostname(c))
		if err != nil {
			return "", err
		}
		trafficAge, err := a.SettingService.GetTrafficAge()
		if err != nil {
			return "", err
		}
		data["config"] = json.RawMessage(config)
		data["configStamp"] = service.ConfigStamp(config)
		data["changeStamp"] = stamp
		data["clients"] = clients
		data["tls"] = tlsConfigs
		data["inbounds"] = inbounds
		data["outbounds"] = outbounds
		data["endpoints"] = endpoints
		data["services"] = services
		data["rules"] = rules
		data["dnsservers"] = dnsServers
		data["dnsrules"] = dnsRules
		data["subURI"] = subURI
		data["subImportFormats"] = a.SettingService.ImportFormats()
		data["subDeliveryFormats"] = a.SettingService.DeliveryFormats()
		data["enableTraffic"] = trafficAge > 0
		data["os"] = runtime.GOOS
	}

	return data, nil
}

func (a *ApiService) LoadPartialData(c *gin.Context, objs []string) error {
	return a.loadPartial(c, objs, map[string]interface{}{})
}

// loadPartial adds the objects to data and sends it.
func (a *ApiService) loadPartial(c *gin.Context, objs []string, data map[string]interface{}) error {
	id := c.Query("id")

	for _, obj := range objs {
		switch obj {
		case "inbounds":
			inbounds, err := a.InboundService.Get(id)
			if err != nil {
				return err
			}
			data[obj] = inbounds
			data["localCredentialTypes"] = service.LocalCredentialTypes()
		case "outbounds":
			outbounds, err := a.OutboundService.GetAll()
			if err != nil {
				return err
			}
			data[obj] = outbounds
		case "endpoints":
			endpoints, err := a.EndpointService.GetAll()
			if err != nil {
				return err
			}
			data[obj] = endpoints
		case "services":
			services, err := a.ServicesService.GetAll()
			if err != nil {
				return err
			}
			data[obj] = services
		case "rules":
			rules, err := a.RouteRuleService.GetAll()
			if err != nil {
				return err
			}
			data[obj] = rules
		case "dnsservers":
			servers, err := a.DnsServerService.GetAll()
			if err != nil {
				return err
			}
			data[obj] = servers
		case "dnsrules":
			rules, err := a.DnsRuleService.GetAll()
			if err != nil {
				return err
			}
			data[obj] = rules
		case "tls":
			tlsConfigs, err := a.TlsService.GetAll()
			if err != nil {
				return err
			}
			data[obj] = tlsConfigs
		case "clients":
			clients, err := a.clients(id)
			if err != nil {
				return err
			}
			data[obj] = clients
		case "config":
			config, err := a.SettingService.GetConfig()
			if err != nil {
				return err
			}
			data[obj] = json.RawMessage(config)
			data["configStamp"] = service.ConfigStamp(config)
		case "settings":
			settings, err := a.SettingService.GetAllSetting()
			if err != nil {
				return err
			}
			data[obj] = settings
			if _, guarded := c.GetPostForm("settingsBase"); a.browserClients && guarded {
				addSettingsEditorData(data, *settings)
			}
		}
	}

	jsonObj(c, data, nil)
	return nil
}

func (a *ApiService) GetUsers(c *gin.Context) {
	users, err := a.UserService.GetUsers()
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, *users, nil)
}

func addSettingsEditorData(data map[string]any, settings map[string]string) {
	// Stamp the original values before adapting this response's copy for editing.
	data["settingsBase"] = service.SettingsBase(settings)
	data["subImportDefaults"] = service.DefaultImportApps()
	settings["subImportApps"] = service.EditorImportApps(settings["subImportApps"])
}

func (a *ApiService) GetSettings(c *gin.Context) {
	data, err := a.SettingService.GetAllSetting()
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	c.Header("Cache-Control", "no-store")
	// Token clients opt into raw values and version stamps independently
	// of the browser editor's import-catalog transformation.
	if !a.browserClients && c.Query("settingsBase") == "1" {
		jsonObj(c, gin.H{"settings": data, "settingsBase": service.SettingsBase(*data)}, nil)
		return
	}
	if a.browserClients && c.Query("editor") == "1" {
		reply := gin.H{"settings": data}
		addSettingsEditorData(reply, *data)
		jsonObj(c, reply, nil)
		return
	}
	jsonObj(c, data, nil)
}

func (a *ApiService) GetStats(c *gin.Context) {
	resource := c.Query("resource")
	if resource == "user" && c.Query("includeNodes") == "1" {
		resource = "client"
	}
	tag := c.Query("tag")
	limit, err := strconv.Atoi(c.Query("limit"))
	if err != nil {
		limit = 100
	}
	start, _ := strconv.ParseInt(c.Query("start"), 10, 64)
	end, _ := strconv.ParseInt(c.Query("end"), 10, 64)
	data, err := a.StatsService.GetStats(resource, tag, limit, start, end)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, data, err)
}

func (a *ApiService) GetStatus(c *gin.Context) {
	request := c.Query("r")
	result := a.ServerService.GetStatus(request)
	// A core that is down on purpose looks exactly like a core that crashed,
	// and the panel has to tell the operator which one it is looking at.
	if sbd, ok := (*result)["sbd"].(map[string]interface{}); ok {
		maintenance, err := a.SettingService.GetMaintenance()
		if err != nil {
			logger.Warning("unable to read maintenance setting:", err)
		}
		sbd["maintenance"] = maintenance
	}
	jsonObj(c, result, nil)
}

func (a *ApiService) GetOnlines(c *gin.Context) {
	onlines, err := a.StatsService.GetOnlines()
	jsonObj(c, onlines, err)
}

func (a *ApiService) GetSessions(c *gin.Context) {
	resource := c.Query("resource")
	if resource == "" {
		resource = "user"
	}
	sessions, err := a.StatsService.GetSessions(resource, c.Query("tag"))
	jsonObj(c, sessions, err)
}

func (a *ApiService) CloseSessions(c *gin.Context) {
	user := c.PostForm("u")
	if user == "" {
		user = c.Query("u")
	}
	err := a.StatsService.CloseUserSessions(user)
	jsonMsg(c, "closeSessions", err)
}

func (a *ApiService) GetLogs(c *gin.Context) {
	count := c.Query("c")
	level := c.Query("l")
	logs := a.ServerService.GetLogs(count, level)
	jsonObj(c, logs, nil)
}

func (a *ApiService) CheckChanges(c *gin.Context) {
	actor := c.Query("a")
	chngKey := c.Query("k")
	count := c.Query("c")
	changes := a.ConfigService.GetChanges(actor, chngKey, count)
	jsonObj(c, changes, nil)
}

func (a *ApiService) DelChanges(c *gin.Context) {
	err := a.ConfigService.DelChanges()
	jsonMsg(c, "", err)
}

func (a *ApiService) GetKeypairs(c *gin.Context) {
	kType := c.Query("k")
	options := c.Query("o")
	if c.Request.Method == http.MethodPost {
		kType, options = c.PostForm("k"), c.PostForm("o")
	}
	keypair := a.ServerService.GenKeypair(kType, options)
	jsonObj(c, keypair, nil)
}

func (a *ApiService) CheckUpdate(c *gin.Context) {
	jsonObj(c, a.UpdateService.CheckUpdate(), nil)
}

func (a *ApiService) Upgrade(c *gin.Context) {
	err := a.UpdateService.Upgrade()
	jsonMsg(c, "update", err)
}

func (a *ApiService) GetDb(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if exportCompatibleBackup(c) {
		return
	}
	exclude := c.Query("exclude")
	if c.Query("format") == "archive" {
		body, err := database.GetFullBackup(exclude)
		if err != nil {
			jsonMsg(c, "", err)
			return
		}
		c.Header(contentTypeHeader, "application/zip")
		c.Header(contentDispositionHeader, "attachment; filename=s-ui_"+time.Now().Format(backupTimeLayout)+".zip")
		c.Writer.Write(body)
		return
	}
	db, err := database.GetDb(exclude)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	c.Header(contentTypeHeader, "application/octet-stream")
	c.Header(contentDispositionHeader, "attachment; filename=s-ui_"+time.Now().Format(backupTimeLayout)+".db")
	c.Writer.Write(db)
}

func (a *ApiService) postActions(c *gin.Context) (string, json.RawMessage, error) {
	var data map[string]json.RawMessage
	err := c.ShouldBind(&data)
	if err != nil {
		return "", nil, err
	}
	return string(data["action"]), data["data"], nil
}

// maxLoginBody bounds the login form: a user name and a password fit in it
// many times over.
const maxLoginBody = 64 << 10

func (a *ApiService) Login(c *gin.Context) {
	// This is the only body the panel parses before a session exists, and
	// FormValue consumes the whole of it ahead of the lockout check. Left
	// alone, a multipart form is unbounded: its values pile up in memory and
	// a file part is written to a temp file without any size limit.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxLoginBody)
	remoteIP := getRemoteIp(c)
	loginUser, err := a.UserService.Login(c.Request.FormValue("user"), c.Request.FormValue("pass"), remoteIP)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}

	sessionMaxAge, err := a.SettingService.GetSessionMaxAge()
	if err != nil {
		logger.Infof("Unable to get session's max age from DB")
	}

	if err = SetLoginUser(c, loginUser, sessionMaxAge); err != nil {
		// Reported, not logged and swallowed: the old code answered "success"
		// with no cookie set, so the panel bounced straight back to the login
		// form with nothing to explain why.
		logger.Warning("login failed to start a session: ", err)
		jsonMsg(c, "", err)
		return
	}
	logger.Info("user ", loginUser.Username, " login success")

	jsonMsg(c, "", nil)
}

func (a *ApiService) ChangePass(c *gin.Context) bool {
	current := authenticatedUser(c)
	oldPass := c.Request.FormValue("oldPass")
	newUsername := c.Request.FormValue("newUsername")
	newPass := c.Request.FormValue("newPass")
	updated, err := a.UserService.ChangePass(current, oldPass, newUsername, newPass)
	if err != nil {
		logger.Warning("change user credentials failed:", err)
		jsonMsg(c, "", err)
		return false
	}
	maxAge, err := a.SettingService.GetSessionMaxAge()
	if err != nil || SetLoginUser(c, updated, maxAge) != nil {
		// The credentials are already committed. A fresh login can recover
		// from a cookie write failure without repeating the change.
		ClearSession(c)
		logger.Warning("credentials changed, sign in again to start a new session")
	}
	logger.Info("change user credentials success")
	jsonMsg(c, "save", nil)
	return current.Username != updated.Username
}

func (a *ApiService) Save(c *gin.Context, loginUser string) {
	hostname := getHostname(c)
	obj := c.Request.FormValue("object")
	act := c.Request.FormValue("action")
	data := c.Request.FormValue("data")
	initUsers := c.Request.FormValue("initUsers")
	if saveNodeObject(c, obj, act, json.RawMessage(data), loginUser) {
		return
	}
	// Use a distinct browser action. Older servers reject it rather than
	// accepting an automatic group without checking its members.
	if a.browserClients && obj == "outbounds" && act == "import" {
		revision, err := a.ConfigService.ImportOutbound(json.RawMessage(data), c.Request.FormValue("memberRevisions"), loginUser)
		if err != nil {
			jsonMsg(c, "save", err)
			return
		}
		jsonObj(c, gin.H{"outboundRevision": revision}, nil)
		return
	}
	configBase := c.Request.FormValue("configBase")
	var objs []string
	var err error
	base, guarded := c.GetPostForm("settingsBase")
	switch {
	case a.browserClients && act == "deleteIfCurrent":
		objs, err = a.ConfigService.DeleteEditorResource(obj, json.RawMessage(data), loginUser, hostname)
	case obj == "settings" && act == "set" && guarded:
		objs, err = a.ConfigService.SaveEditorSettings(json.RawMessage(data), base, loginUser, hostname)
	case a.browserClients && obj == "clients" && act != "new" && act != "addbulk":
		objs, err = a.ConfigService.SaveEditorClients(act, json.RawMessage(data), c.Request.FormValue("clientBase"), loginUser, hostname)
	default:
		objs, err = a.ConfigService.Save(obj, act, json.RawMessage(data), initUsers, loginUser, hostname, configBase)
	}
	if err != nil {
		if (a.browserClients || obj == "settings") && editorConflict(c, err) {
			return
		}
		jsonMsg(c, "save", err)
		return
	}
	answer := map[string]interface{}{}
	if seen, ok := a.ConfigService.SeenAfterSave(c.Request.FormValue("lu")); ok {
		answer["time"] = seen
	}
	err = a.loadPartial(c, objs, answer)
	if err != nil {
		savedWithoutRefresh(c)
	}
}

func editorConflict(c *gin.Context, err error) bool {
	var reason string
	switch {
	case errors.Is(err, service.ErrResourceConflict):
		reason = "resource_conflict"
	case errors.Is(err, service.ErrSettingsChanged):
		reason = "settings_conflict"
	case errors.Is(err, service.ErrClientRevision):
		reason = "client_conflict"
	default:
		return false
	}
	c.JSON(http.StatusPreconditionFailed, Msg{Success: false, Msg: reason})
	return true
}

// The transaction has committed. A failed read must never invite a second
// write or cause a caller to discard its reconciliation record.
func savedWithoutRefresh(c *gin.Context) {
	logger.Warning("saved changes, but could not reload the updated data")
	jsonMsgObj(c, "saved_refresh_required", gin.H{"reloadRequired": true}, nil)
}

func (a *ApiService) RestartApp(c *gin.Context) {
	err := a.PanelService.RestartPanel(3 * time.Second)
	jsonMsg(c, "restartApp", err)
}

func (a *ApiService) RestartSb(c *gin.Context) {
	err := a.ConfigService.RestartCore()
	jsonMsg(c, "restartSb", err)
}

// SetMaintenance stops the core and keeps it stopped, or starts it again. The
// five-second watchdog would undo a plain stop, so this is the only way to hold
// the core down from the panel.
func (a *ApiService) SetMaintenance(c *gin.Context) {
	enabled, err := strconv.ParseBool(c.Request.FormValue("enable"))
	if err != nil {
		jsonMsg(c, "maintenance", common.NewError("missing or invalid parameter: enable"))
		return
	}
	err = a.ConfigService.SetMaintenance(enabled)
	jsonMsg(c, "maintenance", err)
}

func (a *ApiService) ResetTraffic(c *gin.Context) {
	inboundIds, err := a.ClientService.ResetAllClientsTraffic()
	if err != nil {
		jsonMsg(c, "resetTraffic", err)
		return
	}
	if len(inboundIds) > 0 {
		err = a.InboundService.SyncInboundsUsers(inboundIds)
	}
	jsonMsg(c, "resetTraffic", err)
}

func (a *ApiService) LinkConvert(c *gin.Context) {
	link := c.Request.FormValue("link")
	result, _, err := util.GetOutbound(link, 0)
	jsonObj(c, result, err)
}

func (a *ApiService) SubConvert(c *gin.Context) {
	link := c.Request.FormValue("link")
	result, err := util.GetExternalSub(link)
	jsonObj(c, result, err)
}

func (a *ApiService) ImportDb(c *gin.Context) {
	file, _, err := c.Request.FormFile("db")
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	defer file.Close()
	before, beforeErr := a.panelAddress()
	// clearedTls names the cert/key settings the import emptied because this
	// server cannot load them; the panel comes back on HTTP for those.
	cleared, err := importNodeDB(file)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	if cleared == nil {
		cleared = []string{}
	}
	// Every open page now holds data the restore replaced: make their next
	// poll fetch it all again. The restart keeps this process (#1374).
	service.MarkChanged(time.Now().Unix())
	result := gin.H{"clearedTls": cleared}
	// The backup brings its own port, path, domain and certificates, so after
	// the restart the panel may answer somewhere else. Say where, so the page
	// can follow it instead of reloading an address nothing listens on.
	if after, afterErr := a.panelAddress(); afterErr == nil {
		result["panel"] = after
		result["panelMoved"] = beforeErr == nil && before != after
	}
	jsonObj(c, result, nil)
}

// panelAddress is where the web server listens, as the settings describe it.
type panelAddress struct {
	Domain string `json:"domain"`
	Port   int    `json:"port"`
	Path   string `json:"path"`
	TLS    bool   `json:"tls"`
}

func (a *ApiService) panelAddress() (panelAddress, error) {
	var addr panelAddress
	var err error
	if addr.Domain, err = a.SettingService.GetWebDomain(); err != nil {
		return addr, err
	}
	if addr.Port, err = a.SettingService.GetPort(); err != nil {
		return addr, err
	}
	if addr.Path, err = a.SettingService.GetWebPath(); err != nil {
		return addr, err
	}
	certFile, err := a.SettingService.GetCertFile()
	if err != nil {
		return addr, err
	}
	keyFile, err := a.SettingService.GetKeyFile()
	if err != nil {
		return addr, err
	}
	addr.TLS = certFile != "" && keyFile != ""
	return addr, nil
}

func (a *ApiService) Logout(c *gin.Context) {
	loginUser := GetLoginUser(c)
	if loginUser != "" {
		logger.Infof("user %s logout", loginUser)
	}
	jsonMsg(c, "", ClearSession(c))
}

func (a *ApiService) LoadTokens() ([]byte, error) {
	return a.UserService.LoadTokens()
}

func (a *ApiService) GetTokens(c *gin.Context) {
	loginUser := GetLoginUser(c)
	tokens, err := a.UserService.GetUserTokens(loginUser)
	jsonObj(c, tokens, err)
}

func (a *ApiService) AddToken(c *gin.Context) {
	loginUser := GetLoginUser(c)
	expiry := c.Request.FormValue("expiry")
	expiryInt, err := strconv.ParseInt(expiry, 10, 64)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	desc := c.Request.FormValue("desc")
	token, err := a.UserService.AddToken(loginUser, expiryInt, desc)
	jsonObj(c, token, err)
}

func (a *ApiService) DeleteToken(c *gin.Context) {
	loginUser := GetLoginUser(c)
	tokenId := c.Request.FormValue("id")
	err := a.UserService.DeleteToken(loginUser, tokenId)
	jsonMsg(c, "", err)
}

func (a *ApiService) GetSingboxConfig(c *gin.Context) {
	rawConfig, err := a.ConfigService.GetConfig()
	if err != nil {
		c.Status(400)
		c.Writer.WriteString(err.Error())
		return
	}
	c.Header(contentTypeHeader, "application/json")
	c.Header(contentDispositionHeader, "attachment; filename=config_"+time.Now().Format(backupTimeLayout)+".json")
	c.Writer.Write(*rawConfig)
}

func (a *ApiService) GetCheckOutbound(c *gin.Context) {
	tag := c.Query("tag")
	link := c.Query("link")
	result := a.ConfigService.CheckOutbound(tag, link)
	jsonObj(c, result, nil)
}

func (a *ApiService) GetCertPing(c *gin.Context) {
	domain := c.PostForm("domain")
	port := c.PostForm("port")
	tlsPing, err := util.GetTlsPing(domain, port)
	jsonObj(c, tlsPing, err)
}
