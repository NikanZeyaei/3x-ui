package controller

import (
	"github.com/gin-gonic/gin"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"net/http"
)

func (a *ClientController) registerNextPlanRoutes(g *gin.RouterGroup) {
	g.GET("/nextPlan", func(c *gin.Context) {
		state, err := a.clientService.NextPlan(c.Query("email"))
		jsonObj(c, state, err)
	})
	g.POST("/nextPlan", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
		var input service.NextPlanRequest
		if err := c.ShouldBindJSON(&input); err != nil {
			jsonObj(c, nil, err)
			return
		}
		var status service.ClientNodeApplyResponse
		err := a.inboundService.ChangeNextPlanWithStatus(input, &status)
		if err == nil {
			notifyClientsChanged()
		}
		jsonObj(c, status, err)
	})
}
