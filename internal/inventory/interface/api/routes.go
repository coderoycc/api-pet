package api

import (
	"github.com/gofiber/fiber/v3"
)

func RegisterRoutes(router fiber.Router, handler *InventoryHandler, authMiddleware fiber.Handler, roleMiddleware fiber.Handler) {
	inventory := router.Group("/inventory")

	inventory.Use(authMiddleware)

	// Read routes
	inventory.Get("/batches", handler.GetBatches)
	inventory.Get("/critical-stock", handler.GetCriticalStock)
	inventory.Get("/metrics", handler.GetMetrics)
	inventory.Get("/analytics", handler.GetAnalytics)
	inventory.Get("/logs", handler.GetLogs)
	inventory.Get("/kardex/:productId", handler.GetProductKardex)

	// Write / Operation routes
	inventory.Post("/adjust", roleMiddleware, handler.AdjustStock)
	inventory.Post("/quick-adjust", roleMiddleware, handler.QuickAdjust)
	inventory.Post("/inbound", roleMiddleware, handler.RegisterInbound)
	inventory.Post("/outbound", roleMiddleware, handler.RegisterOutbound)
	inventory.Post("/waste", roleMiddleware, handler.RegisterWaste)
	inventory.Post("/customer-return", roleMiddleware, handler.RegisterCustomerReturn)
	inventory.Post("/supplier-return", roleMiddleware, handler.RegisterSupplierReturn)
	inventory.Post("/logs/:id/undo", roleMiddleware, handler.UndoLog)
}
