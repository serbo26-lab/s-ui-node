package api

import (
	"net/url"
	"strconv"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/gin-gonic/gin"
)

func botPageParams(c *gin.Context) (int, string, error) {
	limit, cursor := 20, ""
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		return 0, "", botintegration.ErrInput
	}
	for key, values := range query {
		if len(values) != 1 || values[0] == "" {
			return 0, "", botintegration.ErrInput
		}
		switch key {
		case "limit":
			limit, err = strconv.Atoi(values[0])
			if err != nil || limit < 1 || limit > 100 {
				return 0, "", botintegration.ErrInput
			}
		case "cursor":
			if len(values[0]) > 2048 {
				return 0, "", botintegration.ErrInput
			}
			cursor = values[0]
		default:
			return 0, "", botintegration.ErrInput
		}
	}
	return limit, cursor, nil
}

func botOwnerParam(c *gin.Context) (string, error) {
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["customer_ref"]) != 1 || query.Get("customer_ref") == "" {
		return "", botintegration.ErrInput
	}
	return query.Get("customer_ref"), nil
}
