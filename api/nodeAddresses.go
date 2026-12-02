package api

import (
	"encoding/json"
	"errors"
	"strconv"

	"github.com/alireza0/s-ui/nodes"
	"github.com/gin-gonic/gin"
)

func (a *ApiService) GetNodeAddresses(c *gin.Context) {
	id, err := strconv.ParseUint(c.Query("node_id"), 10, 32)
	if err != nil || id == 0 {
		jsonObj(c, nil, errors.New("invalid_node_id"))
		return
	}
	value, err := nodes.GetNodeAddresses(c.Request.Context(), uint(id), c.Query("refresh") == "1")
	jsonObj(c, value, err)
}

func (a *ApiService) SaveNodeAddresses(c *gin.Context, actor string) {
	body := c.Request.FormValue("data")
	if len(body) > 32<<10 {
		jsonObj(c, nil, errors.New("node_resource_request_too_large"))
		return
	}
	var request nodes.AddressPoolRequest
	if err := json.Unmarshal([]byte(body), &request); err != nil {
		jsonObj(c, nil, err)
		return
	}
	if err := nodes.SaveNodeAddresses(request, actor); err != nil {
		jsonObj(c, nil, err)
		return
	}
	value, err := nodes.GetNodeAddresses(c.Request.Context(), request.NodeID, false)
	jsonObj(c, value, err)
}

func (a *ApiService) SwitchNodeAddress(c *gin.Context, actor string) {
	body := c.Request.FormValue("data")
	if len(body) > 4096 {
		jsonObj(c, nil, errors.New("node_resource_request_too_large"))
		return
	}
	var request nodes.AddressSwitchRequest
	if err := json.Unmarshal([]byte(body), &request); err != nil {
		jsonObj(c, nil, err)
		return
	}
	if err := nodes.SwitchNodeAddress(request, actor); err != nil {
		jsonObj(c, nil, err)
		return
	}
	value, err := nodes.GetNodeAddresses(c.Request.Context(), request.NodeID, false)
	jsonObj(c, value, err)
}
