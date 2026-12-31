package controller

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/sub"
	"github.com/mhsanaei/3x-ui/v3/internal/web/global"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// Keep the subscription identifier off the URL and out of the response.
// Resolve the current client server-side before any history mutation.
func (a *ClientController) subscriptionDiagnostics(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	var req struct {
		ID        int    `form:"id" json:"id" binding:"required,gt=0"`
		Action    string `form:"action" json:"action" binding:"required,oneof=history enable disable clear preview"`
		UserAgent string `form:"userAgent" json:"userAgent" binding:"max=256"`
	}
	if c.ShouldBind(&req) != nil || (req.Action == "preview" && (strings.TrimSpace(req.UserAgent) == "" || strings.ContainsAny(req.UserAgent, "\r\n"))) {
		pureJsonMsg(c, http.StatusBadRequest, false, "Invalid diagnostic request")
		return
	}
	req.UserAgent = strings.TrimSpace(req.UserAgent)
	ctx, cancel := context.WithTimeout(c.Request.Context(), sub.SubscriptionDownloadTimeout)
	defer cancel()
	server, ok := global.GetSubServer().(*sub.Server)
	if !ok || server == nil {
		writeSubscriptionDownloadError(c, sub.ErrSubscriptionUnavailable)
		return
	}
	client, err := a.clientService.GetByID(req.ID)
	if err != nil || !service.SubIDValid(client.SubID) {
		writeSubscriptionDownloadError(c, sub.ErrSubscriptionNotFound)
		return
	}
	var target sub.SubscriptionDownloadTarget
	if req.Action == "preview" {
		target.ConfiguredURI, target.RequestHost, err = a.subscriptionDownloadTarget(ctx, c, subscriptionFormatStandard)
		if err != nil {
			writeSubscriptionDownloadError(c, err)
			return
		}
	}
	result, err := server.SubscriptionDiagnostics(ctx, client.SubID, req.Action, req.UserAgent, target)
	if errors.Is(err, sub.ErrDiagnosticCapacity) {
		pureJsonMsg(c, http.StatusOK, false, sub.ErrDiagnosticCapacity.Error())
		return
	}
	if err != nil {
		writeSubscriptionDownloadError(c, err)
		return
	}
	jsonObj(c, result, nil)
}
