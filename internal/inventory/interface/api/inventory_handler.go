package api

import (
	"strconv"
	"strings"
	"time"

	"api-go/internal/inventory/application"
	"api-go/internal/inventory/domain"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type InventoryHandler struct {
	service application.InventoryService
}

func NewInventoryHandler(service application.InventoryService) *InventoryHandler {
	return &InventoryHandler{service: service}
}

func getUserInfo(c fiber.Ctx) (string, string) {
	userID := "1"
	userName := "Sistema"

	if userClaims, ok := c.Locals("user").(jwt.MapClaims); ok {
		if id, ok := userClaims["user_id"].(string); ok && id != "" {
			userID = id
		}
		if email, ok := userClaims["email"].(string); ok && email != "" {
			userName = email
		}
	} else {
		if id, ok := c.Locals("user_id").(string); ok && id != "" {
			userID = id
		}
		if name, ok := c.Locals("user_name").(string); ok && name != "" {
			userName = name
		}
	}

	return userID, userName
}

func parseFlexibleDate(val *string) *time.Time {
	if val == nil || strings.TrimSpace(*val) == "" {
		return nil
	}
	str := strings.TrimSpace(*val)
	if t, err := time.Parse("2006-01-02", str); err == nil {
		return &t
	}
	if t, err := time.Parse(time.RFC3339, str); err == nil {
		return &t
	}
	if t, err := time.Parse("2006-01-02T15:04:05", str); err == nil {
		return &t
	}
	return nil
}

func (h *InventoryHandler) GetBatches(c fiber.Ctx) error {
	filters := &domain.BatchFilters{}

	if productIDStr := c.Query("productId"); productIDStr != "" {
		if parsed, err := uuid.Parse(productIDStr); err == nil {
			filters.ProductID = &parsed
		}
	}
	if supplierIDStr := c.Query("supplierId"); supplierIDStr != "" {
		if parsed, err := uuid.Parse(supplierIDStr); err == nil {
			filters.SupplierID = &parsed
		}
	}
	if statusStr := c.Query("status"); statusStr != "" && statusStr != "all" {
		st := domain.ExpiryStatus(statusStr)
		filters.Status = &st
	}
	if onlyStockStr := c.Query("onlyWithStock"); onlyStockStr == "true" || onlyStockStr == "1" {
		filters.OnlyWithStock = true
	}
	if search := c.Query("search"); search != "" {
		filters.Search = search
	}

	batches, err := h.service.GetBatches(c.Context(), filters)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(batches)
}

func (h *InventoryHandler) GetCriticalStock(c fiber.Ctx) error {
	minStock := 0.0
	if minStr := c.Query("minStock"); minStr != "" {
		if val, err := strconv.ParseFloat(minStr, 64); err == nil && val >= 0 {
			minStock = val
		}
	}

	items, err := h.service.GetCriticalStock(c.Context(), minStock)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(items)
}

func (h *InventoryHandler) GetMetrics(c fiber.Ctx) error {
	metrics, err := h.service.GetMetrics(c.Context())
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(metrics)
}

func (h *InventoryHandler) GetAnalytics(c fiber.Ctx) error {
	days := 30
	if dStr := c.Query("days"); dStr != "" {
		if val, err := strconv.Atoi(dStr); err == nil && val > 0 {
			days = val
		}
	}

	analytics, err := h.service.GetAnalytics(c.Context(), days)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(analytics)
}

func parseLogFilters(c fiber.Ctx) *domain.InventoryFilters {
	filters := &domain.InventoryFilters{}

	if t := c.Query("type"); t != "" {
		logType := domain.InventoryLogType(t)
		filters.Type = &logType
	}
	if pStr := c.Query("productId"); pStr != "" {
		if pID, err := uuid.Parse(pStr); err == nil {
			filters.ProductID = &pID
		}
	}
	if bStr := c.Query("batchId"); bStr != "" {
		if bID, err := uuid.Parse(bStr); err == nil {
			filters.BatchID = &bID
		}
	}
	if uStr := c.Query("userId"); uStr != "" {
		filters.UserID = &uStr
	}
	if rStr := c.Query("reasonType"); rStr != "" {
		filters.ReasonType = &rStr
	}
	if startStr := c.Query("startDate"); startStr != "" {
		if t, err := time.Parse(time.RFC3339, startStr); err == nil {
			filters.StartDate = &t
		} else if t, err := time.Parse("2006-01-02", startStr); err == nil {
			filters.StartDate = &t
		}
	}
	if endStr := c.Query("endDate"); endStr != "" {
		if t, err := time.Parse(time.RFC3339, endStr); err == nil {
			filters.EndDate = &t
		} else if t, err := time.Parse("2006-01-02", endStr); err == nil {
			t = time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 999999999, t.Location())
			filters.EndDate = &t
		}
	}
	if search := c.Query("search"); search != "" {
		filters.Search = search
	}
	if pageStr := c.Query("page"); pageStr != "" {
		if p, err := strconv.Atoi(pageStr); err == nil {
			filters.Page = p
		}
	}
	if limitStr := c.Query("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil {
			filters.Limit = l
		}
	}
	if sortBy := c.Query("sortBy"); sortBy != "" {
		filters.SortBy = sortBy
	}
	if sortOrder := c.Query("sortOrder"); sortOrder != "" {
		filters.SortOrder = sortOrder
	}

	return filters
}

func (h *InventoryHandler) GetLogs(c fiber.Ctx) error {
	filters := parseLogFilters(c)
	result, err := h.service.GetLogs(c.Context(), filters)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(result)
}

func (h *InventoryHandler) GetProductKardex(c fiber.Ctx) error {
	productID, err := uuid.Parse(c.Params("productId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID de producto inválido"})
	}

	filters := parseLogFilters(c)
	result, err := h.service.GetProductKardex(c.Context(), productID, filters)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(result)
}

func (h *InventoryHandler) AdjustStock(c fiber.Ctx) error {
	var req domain.AdjustStockRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos: " + err.Error()})
	}

	userID, userName := getUserInfo(c)
	log, adjustment, err := h.service.AdjustStock(c.Context(), req, userID, userName)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"log":        log,
		"adjustment": adjustment,
	})
}

func (h *InventoryHandler) QuickAdjust(c fiber.Ctx) error {
	var adjustments []domain.QuickAdjustment
	if err := c.Bind().Body(&adjustments); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos: " + err.Error()})
	}

	userID, userName := getUserInfo(c)
	logs, err := h.service.QuickAdjust(c.Context(), adjustments, userID, userName)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(logs)
}

type inboundBodyRequest struct {
	ProductID        uuid.UUID  `json:"productId"`
	VariantID        *uuid.UUID `json:"variantId,omitempty"`
	BatchID          *uuid.UUID `json:"batchId,omitempty"`
	Quantity         float64    `json:"quantity"`
	ConversionFactor *float64   `json:"conversionFactor,omitempty"`
	PresentationName *string    `json:"presentationName,omitempty"`
	Reason           string     `json:"reason"`
	ReasonType       *string    `json:"reasonType,omitempty"`
	Notes            *string    `json:"notes,omitempty"`
	BatchNumber      *string    `json:"batchNumber,omitempty"`
	ExpirationDate   *string    `json:"expirationDate,omitempty"`
	SupplierID       *uuid.UUID `json:"supplierId,omitempty"`
	SupplierName     *string    `json:"supplierName,omitempty"`
	InvoiceNumber    *string    `json:"invoiceNumber,omitempty"`
	Cost             *float64   `json:"cost,omitempty"`
	EstimatedCost    *float64   `json:"estimatedCost,omitempty"`
}

func (h *InventoryHandler) RegisterInbound(c fiber.Ctx) error {
	var req inboundBodyRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos: " + err.Error()})
	}

	op := domain.InboundOperation{
		StockOperation: domain.StockOperation{
			ProductID:        req.ProductID,
			VariantID:        req.VariantID,
			BatchID:          req.BatchID,
			Quantity:         req.Quantity,
			ConversionFactor: req.ConversionFactor,
			PresentationName: req.PresentationName,
			Reason:           req.Reason,
			ReasonType:       req.ReasonType,
			Notes:            req.Notes,
		},
		BatchNumber:    req.BatchNumber,
		ExpirationDate: parseFlexibleDate(req.ExpirationDate),
		SupplierID:     req.SupplierID,
		SupplierName:   req.SupplierName,
		InvoiceNumber:  req.InvoiceNumber,
		Cost:           req.Cost,
		EstimatedCost:  req.EstimatedCost,
	}

	userID, userName := getUserInfo(c)
	log, err := h.service.RegisterInbound(c.Context(), op, userID, userName)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(fiber.StatusCreated).JSON(log)
}

func (h *InventoryHandler) RegisterOutbound(c fiber.Ctx) error {
	var op domain.OutboundOperation
	if err := c.Bind().Body(&op); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos: " + err.Error()})
	}

	userID, userName := getUserInfo(c)
	logs, err := h.service.RegisterOutbound(c.Context(), op, userID, userName)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(fiber.StatusCreated).JSON(logs)
}

func (h *InventoryHandler) RegisterWaste(c fiber.Ctx) error {
	var op domain.WasteOperation
	if err := c.Bind().Body(&op); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos: " + err.Error()})
	}

	userID, userName := getUserInfo(c)
	logs, err := h.service.RegisterWaste(c.Context(), op, userID, userName)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(fiber.StatusCreated).JSON(logs)
}

type customerReturnBodyRequest struct {
	ProductID        uuid.UUID  `json:"productId"`
	BatchID          *uuid.UUID `json:"batchId,omitempty"`
	BatchNumber      *string    `json:"batchNumber,omitempty"`
	ExpirationDate   *string    `json:"expirationDate,omitempty"`
	Quantity         float64    `json:"quantity"`
	ConversionFactor *float64   `json:"conversionFactor,omitempty"`
	SaleID           *uuid.UUID `json:"saleId,omitempty"`
	ReferenceNumber  *string    `json:"referenceNumber,omitempty"`
	Reason           string     `json:"reason"`
	Notes            *string    `json:"notes,omitempty"`
}

func (h *InventoryHandler) RegisterCustomerReturn(c fiber.Ctx) error {
	var req customerReturnBodyRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos: " + err.Error()})
	}

	op := domain.CustomerReturnOperation{
		ProductID:        req.ProductID,
		BatchID:          req.BatchID,
		BatchNumber:      req.BatchNumber,
		ExpirationDate:   parseFlexibleDate(req.ExpirationDate),
		Quantity:         req.Quantity,
		ConversionFactor: req.ConversionFactor,
		SaleID:           req.SaleID,
		ReferenceNumber:  req.ReferenceNumber,
		Reason:           req.Reason,
		Notes:            req.Notes,
	}

	userID, userName := getUserInfo(c)
	log, err := h.service.RegisterCustomerReturn(c.Context(), op, userID, userName)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(fiber.StatusCreated).JSON(log)
}

func (h *InventoryHandler) RegisterSupplierReturn(c fiber.Ctx) error {
	var op domain.SupplierReturnOperation
	if err := c.Bind().Body(&op); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos: " + err.Error()})
	}

	userID, userName := getUserInfo(c)
	logs, err := h.service.RegisterSupplierReturn(c.Context(), op, userID, userName)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(fiber.StatusCreated).JSON(logs)
}

func (h *InventoryHandler) UndoLog(c fiber.Ctx) error {
	logIDStr := c.Params("id")
	logID, err := uuid.Parse(logIDStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID de registro inválido"})
	}

	userID, userName := getUserInfo(c)
	log, err := h.service.UndoLog(c.Context(), logID, userID, userName)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(log)
}
