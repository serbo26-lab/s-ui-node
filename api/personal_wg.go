package api

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/personalwg"
	"github.com/alireza0/s-ui/service"
	"github.com/gin-gonic/gin"
)

const personalWGPath = "/shadowrocket/wg"

// checkLogin caches the authenticated user at the beginning of a request.
// Verify that a logout during a file upload also cancels this write.
func personalWGSession(c *gin.Context) string {
	if state := currentLogin(c); state != nil {
		state.checked, state.user, state.err = false, nil, nil
	}
	return GetLoginUser(c)
}

func registerPersonalWG(g *gin.RouterGroup, actor func(*gin.Context) string) {
	g.GET(personalWGPath, func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		query, err := url.ParseQuery(c.Request.URL.RawQuery)
		id, e := strconv.ParseUint(query.Get("id"), 10, 32)
		if err != nil || e != nil || id == 0 || len(query) != 1 || len(query["id"]) != 1 {
			pureJsonMsg(c, false, "wgRequest")
			return
		}
		list, err := service.ListPersonalWG(database.GetDB(), uint(id))
		personalWGReply(c, list, err)
	})
	g.POST(personalWGPath, func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4*personalwg.MaxConfigBytes)
		if c.Request.URL.RawQuery != "" || !parsePreviewForm(c) {
			pureJsonMsg(c, false, "wgRequest")
			return
		}
		// The token may have expired or been revoked during the upload.
		change, ok := readWGChange(c.Request.PostForm)
		change.Actor = actor(c)
		if !ok || change.Actor == "" {
			pureJsonMsg(c, false, "wgRequest")
			return
		}
		list, err := service.SavePersonalWG(database.GetDB(), change)
		personalWGReply(c, list, err)
	})
}

func readWGChange(form url.Values) (service.PersonalWGChange, bool) {
	var v service.PersonalWGChange
	for key, vs := range form {
		if len(vs) != 1 {
			return v, false
		}
		switch key {
		case "id", "profileId", "owner", "revision", "action", "name", "config":
		default:
			return v, false
		}
	}
	id, err := strconv.ParseUint(form.Get("id"), 10, 32)
	profile, e := strconv.ParseUint(form.Get("profileId"), 10, 32)
	if err != nil || e != nil || id == 0 || form.Get("owner") == "" || !form.Has("revision") || (profile == 0) != (form.Get("revision") == "") {
		return v, false
	}
	v = service.PersonalWGChange{ID: uint(id), ProfileID: uint(profile), Owner: form.Get("owner"), Revision: form.Get("revision"), Action: form.Get("action"), Name: form.Get("name"), Config: form.Get("config")}
	switch v.Action {
	case "save":
		return v, form.Has("name") && (!form.Has("config") || v.Config != "") && (profile != 0 || form.Has("config"))
	case "delete":
		return v, profile != 0 && !form.Has("name") && !form.Has("config")
	default:
		return v, false
	}
}

// Only fixed parser/service codes cross this boundary. In particular never
// echo a malformed request, multipart exception, or raw database error.
func personalWGReply(c *gin.Context, list service.PersonalWGList, err error) {
	if err != nil {
		pureJsonMsg(c, false, err.Error())
		return
	}
	jsonObj(c, list, nil)
}
