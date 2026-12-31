package controller

import (
	"github.com/gin-gonic/gin"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"net/http"
)

func (a *GroupController) inboundBundles(c *gin.Context) {
	state, err := service.ListInboundBundles()
	jsonObj(c, state, err)
}

func (a *GroupController) previewInboundBundle(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	var change service.BundleChange
	if err := c.ShouldBindJSON(&change); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	plan, err := service.PreviewInboundBundle(change)
	jsonObj(c, plan, err)
}

func (a *GroupController) applyInboundBundle(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	var change service.BundleChange
	if err := c.ShouldBindJSON(&change); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	result, err := service.ApplyInboundBundle(change)
	jsonObj(c, result, err)
	if err == nil {
		notifyClientsChanged()
	}
}
