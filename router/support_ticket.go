package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func registerSupportTicketRoutes(api *gin.RouterGroup) {
	self := controller.SupportTicketController{}
	support := controller.SupportTicketController{Support: true}
	userRoutes := api.Group("/support-tickets", middleware.DisableCache(), middleware.UserAuth())
	staffRoutes := api.Group("/admin/support-tickets", middleware.DisableCache(), middleware.AdminAuth())
	writeLimit := middleware.UserCriticalRateLimit("support-tickets")
	userRoutes.POST("", writeLimit, self.Create)
	userRoutes.GET("/requests", self.ListRequests)
	userRoutes.PATCH("/:id/completion-read", writeLimit, self.ReadCompletion)
	for _, entry := range []struct {
		routes  *gin.RouterGroup
		handler controller.SupportTicketController
	}{{userRoutes, self}, {staffRoutes, support}} {
		entry.routes.GET("", entry.handler.List)
		entry.routes.GET("/counts", entry.handler.CountNeedingAttention)
		entry.routes.GET("/:id", entry.handler.Detail)
		entry.routes.GET("/:id/request", entry.handler.LinkedRequest)
		entry.routes.POST("/:id/messages", writeLimit, entry.handler.Reply)
		entry.routes.PATCH("/:id/status", writeLimit, entry.handler.SetStatus)
	}
}
