package api

import (
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/gin-gonic/gin"
)

func exportCompatibleBackup(c *gin.Context) bool {
	format := c.Query("format")
	if format != "sui" && format != "sui-report" {
		return false
	}
	body, report, err := database.GetCompatibleBackup(c.Query("exclude"), c.Query("confirm"), format == "sui-report")
	if err != nil || body == nil {
		jsonObj(c, report, err)
		return true
	}
	c.Header(contentTypeHeader, "application/octet-stream")
	c.Header(contentDispositionHeader, "attachment; filename=s-ui-compatible_"+time.Now().Format(backupTimeLayout)+".db")
	c.Writer.Write(body)
	return true
}
