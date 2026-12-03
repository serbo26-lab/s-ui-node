package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/alireza0/s-ui/nodes"
	"github.com/gin-gonic/gin"
)

func (a *ApiService) ProbeNodeSSHHostKey(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var request nodes.SSHHostKeyRequest
	data := c.Request.FormValue("data")
	if len(data) == 0 || len(data) > 4096 || json.Unmarshal([]byte(data), &request) != nil {
		jsonObj(c, nil, errors.New("invalid_ssh_access"))
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	key, err := nodes.ProbeSSHHostKey(ctx, request)
	jsonObj(c, key, err)
}

func (a *ApiService) ProvisionNode(c *gin.Context, actor string) {
	data := c.Request.FormValue("data")
	if len(data) > 64<<10 {
		jsonObj(c, nil, errors.New("invalid_install_request"))
		return
	}
	var request nodes.ProvisionRequest
	if json.Unmarshal([]byte(data), &request) != nil {
		jsonObj(c, nil, errors.New("invalid_install_request"))
		return
	}
	job, err := nodes.StartProvision(request, actor)
	jsonObj(c, job, err)
}

func (a *ApiService) UpdateNodeAgent(c *gin.Context, actor string) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var request nodes.AgentUpdateRequest
	data := c.Request.FormValue("data")
	if len(data) == 0 || len(data) > 4096 || json.Unmarshal([]byte(data), &request) != nil {
		jsonObj(c, nil, errors.New("agent_update_conflict"))
		return
	}
	task, err := nodes.RequestAgentUpdate(request, actor)
	jsonObj(c, task, err)
}

func (a *ApiService) RebootNode(c *gin.Context, actor string) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var request nodes.NodeRebootRequest
	data := c.Request.FormValue("data")
	if len(data) == 0 || len(data) > 4096 || json.Unmarshal([]byte(data), &request) != nil {
		jsonObj(c, nil, errors.New("node_reboot_conflict"))
		return
	}
	jsonObj(c, nil, nodes.RebootNode(c.Request.Context(), request, actor))
}
