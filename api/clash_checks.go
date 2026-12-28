package api

import (
	"strconv"

	"github.com/alireza0/s-ui/sub"
	"github.com/gin-gonic/gin"
)

func clashChecks(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	id, err := strconv.ParseUint(c.Query("id"), 10, 32)
	if err != nil || id == 0 {
		jsonObj(c, sub.ClashCheckReport{Status: "unavailable"}, nil)
		return
	}
	jsonObj(c, sub.PreviewClashChecks(uint(id)), nil)
}
