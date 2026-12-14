package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/gin-gonic/gin"
)

type BotReadService interface {
	Capabilities(context.Context, string) (botintegration.Capabilities, error)
	Profiles(context.Context, string, int, string) (botintegration.Page, error)
	Profile(context.Context, string, string) (botintegration.Profile, error)
	Subscriptions(context.Context, string, string, int, string) (botintegration.SubscriptionPage, error)
	Subscription(context.Context, string, string, string) (botintegration.Subscription, error)
}

// RegisterBotReads receives a separate router group: ordinary apiv2 administrator
// middleware must never authenticate or expand an integration credential.
func RegisterBotReads(group *gin.RouterGroup, service BotReadService) {
	handler := botReadHandler{service: service}
	group.Use(botIntegrationBoundary())
	group.GET("/capabilities", handler.capabilities)
	group.GET("/access-profiles", handler.profiles)
	group.GET("/access-profiles/:id", handler.profile)
	group.GET("/customers/:customer/subscriptions", handler.subscriptions)
	group.GET("/subscriptions/:id", handler.subscription)
}

func botIntegrationBoundary() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		if len(c.Request.Header.Values("Token")) != 1 || c.GetHeader("Token") == "" {
			botReadError(c, botintegration.ErrUnauthorized)
			c.Abort()
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// UnsupportedBotRead keeps the integration namespace out of SPA/login fallback.
func UnsupportedBotRead(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"code": "read_not_supported", "retryable": false}})
}

type botReadHandler struct{ service BotReadService }

func botReadError(c *gin.Context, err error) {
	status, code, retryable := http.StatusServiceUnavailable, "integration_unavailable", true
	switch {
	case errors.Is(err, botintegration.ErrUnauthorized):
		status, code, retryable = http.StatusUnauthorized, "integration_unauthorized", false
	case errors.Is(err, botintegration.ErrCommandDenied):
		status, code, retryable = http.StatusForbidden, "command_not_allowed", false
	case errors.Is(err, botintegration.ErrInput):
		status, code, retryable = http.StatusBadRequest, "invalid_request", false
	case errors.Is(err, botintegration.ErrUnavailable):
		status, code, retryable = http.StatusNotFound, "resource_unavailable", false
	case errors.Is(err, botintegration.ErrProjection):
		code, retryable = "projection_unavailable", false
	}
	c.JSON(status, gin.H{"error": gin.H{"code": code, "retryable": retryable}})
}

func (handler botReadHandler) capabilities(c *gin.Context) {
	if c.Request.URL.RawQuery != "" {
		botReadError(c, botintegration.ErrInput)
		return
	}
	value, err := handler.service.Capabilities(c.Request.Context(), c.GetHeader("Token"))
	if err != nil {
		botReadError(c, err)
		return
	}
	c.JSON(http.StatusOK, value)
}

func (handler botReadHandler) profiles(c *gin.Context) {
	limit, cursor, err := botPageParams(c)
	if err != nil {
		botReadError(c, err)
		return
	}
	value, err := handler.service.Profiles(c.Request.Context(), c.GetHeader("Token"), limit, cursor)
	if err != nil {
		botReadError(c, err)
		return
	}
	c.JSON(http.StatusOK, value)
}

func (handler botReadHandler) subscriptions(c *gin.Context) {
	limit, cursor, err := botPageParams(c)
	if err != nil {
		botReadError(c, err)
		return
	}
	value, err := handler.service.Subscriptions(c.Request.Context(), c.GetHeader("Token"), c.Param("customer"), limit, cursor)
	if err != nil {
		botReadError(c, err)
		return
	}
	c.JSON(http.StatusOK, value)
}

func (handler botReadHandler) subscription(c *gin.Context) {
	customer, err := botOwnerParam(c)
	if err != nil {
		botReadError(c, err)
		return
	}
	value, err := handler.service.Subscription(c.Request.Context(), c.GetHeader("Token"), customer, c.Param("id"))
	if err != nil {
		botReadError(c, err)
		return
	}
	c.JSON(http.StatusOK, value)
}

func (handler botReadHandler) profile(c *gin.Context) {
	if len(c.Param("id")) > 128 || c.Request.URL.RawQuery != "" {
		botReadError(c, botintegration.ErrInput)
		return
	}
	value, err := handler.service.Profile(c.Request.Context(), c.GetHeader("Token"), c.Param("id"))
	if err != nil {
		botReadError(c, err)
		return
	}
	c.JSON(http.StatusOK, value)
}
