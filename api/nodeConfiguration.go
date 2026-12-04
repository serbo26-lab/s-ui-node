package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/service"
	"github.com/gin-gonic/gin"
)

const nodeConfigurationCacheHeader = "Cache-Control"
const nodeConfigurationNoStore = "no-store"

func nodeConfigurationID(c *gin.Context) (uint, error) {
	id, err := strconv.ParseUint(c.Query("id"), 10, 32)
	if err != nil || id == 0 {
		return 0, errors.New("invalid_node_id")
	}
	return uint(id), nil
}

func (a *ApiService) GetNodeConfiguration(c *gin.Context) {
	c.Header(nodeConfigurationCacheHeader, nodeConfigurationNoStore)
	id, err := nodeConfigurationID(c)
	if err != nil {
		jsonObj(c, nil, err)
		return
	}
	value, err := nodes.ReadConfiguration(id)
	jsonObj(c, value, err)
}

func (a *ApiService) GetNodeConfigurationLive(c *gin.Context) {
	c.Header(nodeConfigurationCacheHeader, nodeConfigurationNoStore)
	id, err := nodeConfigurationID(c)
	if err != nil {
		jsonObj(c, nil, err)
		return
	}
	value, err := nodes.ReadLiveConfiguration(c.Request.Context(), id)
	jsonObj(c, value, err)
}

func (a *ApiService) SaveNodeConfiguration(c *gin.Context, actor string) {
	c.Header(nodeConfigurationCacheHeader, nodeConfigurationNoStore)
	// Form encoding expands JSON, and multipart headers add a small envelope.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 3*nodeagent.MaxConfigurationBytes+(64<<10))
	if err := c.Request.ParseMultipartForm(1 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		jsonObj(c, nil, errors.New("node_configuration_too_large"))
		return
	}
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	raw := c.PostForm("data")
	if len(raw) > nodeagent.MaxConfigurationBytes {
		jsonObj(c, nil, errors.New("node_configuration_too_large"))
		return
	}
	value, err := nodes.SaveConfiguration(json.RawMessage(raw), actor)
	if err == nil {
		service.LastUpdate = time.Now().Unix()
	}
	jsonObj(c, value, err)
}
