package controller

import (
	"github.com/gin-gonic/gin"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"net/http"
)

func (a *ClientController) bulkReview(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	var req struct {
		Emails     []string                `json:"emails"`
		Group      string                  `json:"group"`
		ScopeToken string                  `json:"scopeToken"`
		Patch      service.BulkReviewPatch `json:"patch"`
		Token      string                  `json:"token"`
		Until      int64                   `json:"until"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonObj(c, nil, err)
		return
	}
	scope, err := resolveGroupBulkScope(c, req.Emails, req.Group, req.ScopeToken)
	if err != nil {
		jsonObj(c, nil, err)
		return
	}
	svc := a.clientService.TrackNodeApplies()
	result, restart, err := svc.ReviewBulkEdit(&a.inboundService, req.Emails, scope, req.Patch, req.Token, req.Until)
	if restart {
		a.xrayService.SetToNeedRestart()
	}
	if err == nil && req.Token != "" {
		notifyClientsChanged()
	}
	jsonObj(c, result, err)
}
