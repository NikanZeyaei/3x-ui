package controller

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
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
	// Only acknowledge a deferred apply once the policy is durable. Small
	// changes still return their exact per-node outcomes and validation errors.
	committed := make(chan struct{})
	done := make(chan struct{})
	var result *service.BundleResult
	err := errors.New("bundle application interrupted")
	common.GoRecover("inbound-bundles", func() {
		defer close(done)
		result, err = service.ApplyInboundBundle(change, func() { close(committed) })
		if err == nil {
			notifyClientsChanged()
		}
	})
	select {
	case <-done:
	case <-c.Request.Context().Done():
		return
	case <-committed:
		select {
		case <-done:
		case <-c.Request.Context().Done():
			return
		case <-time.After(2 * time.Second):
			jsonObj(c, &service.BundleResult{Deferred: true, Errors: []string{}}, nil)
			return
		}
	}
	jsonObj(c, result, err)
}
