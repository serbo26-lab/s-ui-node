package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/alireza0/s-ui/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func (a *APIv2Handler) clientForSave(c *gin.Context) {
	id, err := strconv.ParseUint(c.Query("id"), 10, strconv.IntSize)
	if err != nil || id == 0 {
		c.Status(http.StatusBadRequest)
		return
	}
	current, err := a.ConfigService.ReadClientForSave(uint(id))
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.Status(http.StatusNotFound)
	case err != nil:
		c.Status(http.StatusServiceUnavailable)
	default:
		jsonObj(c, current, nil)
	}
}

func (a *APIv2Handler) saveCurrentClient(c *gin.Context, actor string) {
	id, err := strconv.ParseUint(c.Request.FormValue("id"), 10, strconv.IntSize)
	if err != nil || id == 0 || actor == "" {
		c.Status(http.StatusBadRequest)
		return
	}
	action := c.Request.FormValue("action")
	if action != "del" && action != "editbulk" && action != "links" {
		c.Status(http.StatusBadRequest)
		return
	}
	data := json.RawMessage(c.Request.FormValue("data"))
	_, err = a.ConfigService.SaveClientIfCurrent(uint(id), c.Request.FormValue("revision"), action, data, actor, getHostname(c))
	switch {
	case errors.Is(err, service.ErrClientRevision):
		c.Status(http.StatusPreconditionFailed)
	case err != nil:
		c.Status(http.StatusServiceUnavailable)
	default:
		jsonObj(c, true, nil)
	}
}
