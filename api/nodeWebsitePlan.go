package api

import (
	"github.com/alireza0/s-ui/nodes"
	"github.com/gin-gonic/gin"
)

func (a *ApiService) GetNodeWebsitePlan(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := nodeConfigurationID(c)
	if err != nil {
		jsonObj(c, nil, err)
		return
	}
	value, err := nodes.ReadWebsitePlan(id)
	jsonObj(c, value, err)
}
