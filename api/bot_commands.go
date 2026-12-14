package api

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"net/url"

	"github.com/alireza0/s-ui/botentitlement"
	"github.com/alireza0/s-ui/botintegration"
	"github.com/gin-gonic/gin"
)

type BotCommandService interface {
	Execute(context.Context, string, botentitlement.Request) (botentitlement.Result, error)
	Lookup(context.Context, string, string, string, string) (botentitlement.Result, error)
	Context(context.Context, string, string, string) (botentitlement.Context, error)
}

func RegisterBotCommands(group *gin.RouterGroup, service BotCommandService) {
	group.Use(botIntegrationBoundary())
	handler := botCommandHandler{service: service}
	group.POST("/commands", handler.execute)
	group.GET("/commands/:id", handler.lookup)
	group.GET("/subscriptions/:id/entitlement-context", handler.context)
}

type botCommandHandler struct{ service BotCommandService }

func commandError(c *gin.Context, err error) {
	var code string
	switch {
	case errors.Is(err, botentitlement.ErrConflict):
		code = "operation_conflict"
	case errors.Is(err, botentitlement.ErrAttempt):
		code = "attempt_conflict"
	case errors.Is(err, botentitlement.ErrFinished):
		code = "operation_finished"
	default:
		botReadError(c, err)
		return
	}
	c.JSON(http.StatusConflict, gin.H{"error": gin.H{"code": code, "retryable": false}})
}

func (handler botCommandHandler) execute(c *gin.Context) {
	contentType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || contentType != "application/json" || c.Request.URL.RawQuery != "" {
		commandError(c, botintegration.ErrInput)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 65536)
	request, err := botentitlement.Decode(c.Request.Body)
	if err != nil {
		commandError(c, err)
		return
	}
	result, err := handler.service.Execute(c.Request.Context(), c.GetHeader("Token"), request)
	if err != nil {
		commandError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (handler botCommandHandler) lookup(c *gin.Context) {
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil || !validCommandQuery(query) {
		commandError(c, botintegration.ErrInput)
		return
	}
	result, err := handler.service.Lookup(c.Request.Context(), c.GetHeader("Token"), query.Get("customer_ref"), c.Param("id"), query.Get("attempt_id"))
	if err != nil {
		commandError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func validCommandQuery(query url.Values) bool {
	if len(query["customer_ref"]) != 1 || !botintegration.ValidReference(query.Get("customer_ref")) {
		return false
	}
	for key, values := range query {
		if (key != "customer_ref" && key != "attempt_id") || len(values) != 1 || !botintegration.ValidReference(values[0]) {
			return false
		}
	}
	return true
}

func (handler botCommandHandler) context(c *gin.Context) {
	customer, err := botOwnerParam(c)
	if err != nil {
		commandError(c, err)
		return
	}
	result, err := handler.service.Context(c.Request.Context(), c.GetHeader("Token"), customer, c.Param("id"))
	if err != nil {
		commandError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
