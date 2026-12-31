package controller

import (
	"github.com/gin-gonic/gin"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

func (a *ClientController) registerNextPlanRoutes(g *gin.RouterGroup) {
	g.GET("/nextPlan", func(c *gin.Context) {
		state, err := a.clientService.NextPlan(c.Query("email"))
		jsonObj(c, state, err)
	})
	g.POST("/nextPlan", func(c *gin.Context) {
		var input service.NextPlanRequest
		if err := c.ShouldBindJSON(&input); err != nil {
			jsonObj(c, nil, err)
			return
		}
		err := a.inboundService.ChangeNextPlan(input)
		if err == nil {
			notifyClientsChanged()
		}
		jsonObj(c, nil, err)
	})
}
