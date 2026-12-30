package api

import (
	"encoding/json"
	"net/http"

	"github.com/dlclark/regexp2"
	"github.com/gin-gonic/gin"
)

type clashPattern struct {
	Pattern string `json:"pattern"`
	Filter  bool   `json:"filter"`
}

// Compile only. Neither patterns nor compiler messages belong in logs or responses.
func clashRegex(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	var patterns []clashPattern
	if c.Request.ParseForm() != nil ||
		json.Unmarshal([]byte(c.Request.PostForm.Get("patterns")), &patterns) != nil ||
		len(patterns) == 0 || len(patterns) > 256 {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	invalid := make([]int, 0)
	for i, item := range patterns {
		var flags regexp2.RegexOptions = regexp2.IgnoreCase
		if item.Filter {
			flags = regexp2.None
		}
		if _, err := regexp2.Compile(item.Pattern, flags); err != nil {
			invalid = append(invalid, i)
		}
	}
	jsonObj(c, invalid, nil)
}
