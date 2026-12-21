package api

import (
	"strconv"

	"github.com/alireza0/s-ui/sub"
	"github.com/gin-gonic/gin"
)

func shadowrocketLinks(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	id, err := strconv.ParseUint(c.Query("id"), 10, 32)
	if err != nil || id == 0 {
		jsonObj(c, sub.ShadowrocketInfo{Problem: "access"}, nil)
		return
	}
	jsonObj(c, sub.ShadowrocketPreview(uint(id)), nil)
}
