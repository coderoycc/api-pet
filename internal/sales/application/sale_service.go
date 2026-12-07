package application

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	auditDomain "api-go/internal/audit/domain"
	inventoryDomain "api-go/internal/inventory/domain"
	productDomain "api-go/internal/products/domain"
	"api-go/internal/sales/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type SaleService struct {
	repo          domain.SaleRepository
	productRepo   productDomain.ProductRepository
	inventoryRepo inventoryDomain.InventoryRepository
	auditService  auditDomain.AuditService
	db            *gorm.DB
}

func NewSaleService(
	repo domain.SaleRepository,
	productRepo productDomain.ProductRepository,
	inventoryRepo inventoryDomain.InventoryRepository,
	auditService auditDomain.AuditService,
	db *gorm.DB,
) *SaleService {
	return &SaleService{
		repo:          repo,
		productRepo:   productRepo,
		inventoryRepo: inventoryRepo,
		auditService:  auditService,
		db:            db,
	}
}

type lockedProductRow struct {
	ID       uuid.UUID
	Quantity float64
	Cost     float64
	Name     string
	SKU      string
	Unit     string
}

type lockedBatchRow struct {
	ID          uuid.UUID
	BatchNumber string
	Quantity    float64
}

type txInventoryLogRow struct {
	ID              uuid.UUID  `gorm:"column:id"`
	ProductID       uuid.UUID  `gorm:"column:product_id"`
	ProductName     string     `gorm:"column:product_name"`
	Unit            string     `gorm:"column:unit"`
	BatchID         *uuid.UUID `gorm:"column:batch_id"`
	BatchNumber     *string    `gorm:"column:batch_number"`
	SKU             string     `gorm:"column:sku"`
	Type            string     `gorm:"column:type"`
	Quantity        float64    `gorm:"column:quantity"`
	PreviousStock   float64    `gorm:"column:previous_stock"`
	NewStock        float64    `gorm:"column:new_stock"`
	UnitCost        float64    `gorm:"column:unit_cost"`
	TotalCost       float64    `gorm:"column:total_cost"`
	BalanceCost     float64    `gorm:"column:balance_cost"`
	ReferenceID     *uuid.UUID `gorm:"column:reference_id"`
	ReferenceType   *string    `gorm:"column:reference_type"`
	ReferenceNumber *string    `gorm:"column:reference_number"`
	Reason          string     `gorm:"column:reason"`
	ReasonType      *string    `gorm:"column:reason_type"`
	UserID          string     `gorm:"column:user_id"`
	UserName        string     `gorm:"column:user_name"`
	Notes           *string    `gorm:"column:notes"`
	CreatedAt       time.Time  `gorm:"column:created_at"`
	Undoable        bool       `gorm:"column:undoable"`
}

func (txInventoryLogRow) TableName() string {
	return "inventory_logs"
}

func isValidPaymentMethod(m domain.PaymentMethod) bool {
	switch m {
	case domain.PaymentMethodCash, domain.PaymentMethodCard, domain.PaymentMethodQR, domain.PaymentMethodTransfer:
		return true
	default:
		return false
	}
}

func roundStock(v float64) float64 {
	r := math.Round(v*1000) / 1000
	if r < 0 && math.Abs(r) < 1e-6 {
		return 0
	}
	return r
}

func (s *SaleService) ProcessSale(ctx context.Context, dto *SaleCreateDto, userID uuid.UUID, userName string) (*SaleResponse, error) {
	if len(dto.Items) == 0 {
		return nil, domain.ErrEmptyCart
	}

	paymentMethod := domain.PaymentMethod(strings.TrimSpace(dto.PaymentMethod))
	if paymentMethod == "" {
		paymentMethod = domain.PaymentMethodCash
	}
	if !isValidPaymentMethod(paymentMethod) {
		return nil, fmt.Errorf("%w: %s", domain.ErrInvalidPaymentMethod, dto.PaymentMethod)
	}

	now := time.Now()
	var totalAmount float64
	var saleItems []domain.SaleItem

	// Acumular stock base requerido por producto (controla múltiples presentaciones del mismo producto)
	requiredByProduct := make(map[uuid.UUID]float64)
	productsCache := make(map[uuid.UUID]*productDomain.Product)

	// Preparar y validar ítems contra el catálogo real en BD
	for _, itemDto := range dto.Items {
		prodID, err := uuid.Parse(itemDto.ProductID)
		if err != nil {
			return nil, fmt.Errorf("%w: ID de producto inválido (%s)", domain.ErrInvalidSaleItem, itemDto.ProductID)
		}

		if itemDto.Quantity <= 0 || math.IsNaN(itemDto.Quantity) || math.IsInf(itemDto.Quantity, 0) {
			return nil, fmt.Errorf("%w: la cantidad debe ser mayor a 0", domain.ErrInvalidSaleItem)
		}

		if itemDto.UnitPrice < 0 || math.IsNaN(itemDto.UnitPrice) || math.IsInf(itemDto.UnitPrice, 0) {
			return nil, fmt.Errorf("%w: el precio unitario no puede ser negativo", domain.ErrInvalidSaleItem)
		}

		product, exists := productsCache[prodID]
		if !exists {
			product, err = s.productRepo.GetByID(ctx, prodID)
			if err != nil {
				return nil, fmt.Errorf("%w: producto no encontrado (%s)", domain.ErrInvalidSaleItem, itemDto.ProductID)
			}
			productsCache[prodID] = product
		}

		// Resolver presentación autoritativa desde BD cuando se envía presentationId
		factor := itemDto.ConversionFactor
		presName := strings.TrimSpace(itemDto.PresentationName)
		unitPrice := itemDto.UnitPrice
		var presID *uuid.UUID

		if itemDto.PresentationID != nil && *itemDto.PresentationID != "" {
			if parsed, err := uuid.Parse(*itemDto.PresentationID); err == nil {
				presID = &parsed
				for _, p := range product.Presentations {
					if p.ID == parsed {
						if p.ConversionFactor > 0 {
							factor = p.ConversionFactor
						}
						if p.Name != "" {
							presName = p.Name
						}
						if unitPrice <= 0 && p.SalePrice >= 0 {
							unitPrice = p.SalePrice
						}
						break
					}
				}
			}
		}

		if factor <= 0 {
			factor = 1.0
		}

		if unitPrice <= 0 {
			unitPrice = product.Price
		}

		if presName == "" {
			presName = product.Unit
		}

		baseQty := roundStock(itemDto.Quantity * factor)
		requiredByProduct[prodID] = roundStock(requiredByProduct[prodID] + baseQty)

		if product.Quantity+1e-9 < requiredByProduct[prodID] {
			return nil, fmt.Errorf("%w: '%s' tiene %.3g %s disponibles y se solicitan %.3g %s",
				domain.ErrInsufficientStock, product.Name, product.Quantity, product.Unit, requiredByProduct[prodID], product.Unit)
		}

		subtotal := math.Round((itemDto.Quantity*unitPrice)*100) / 100
		totalAmount += subtotal

		saleItems = append(saleItems, domain.SaleItem{
			ID:               uuid.New(),
			ProductID:        prodID,
			ProductName:      product.Name,
			ProductSKU:       product.SKU,
			ProductUnit:      product.Unit,
			PresentationID:   presID,
			PresentationName: presName,
			Quantity:         itemDto.Quantity,
			ConversionFactor: factor,
			BaseQuantity:     baseQty,
			UnitPrice:        unitPrice,
			Subtotal:         subtotal,
		})
	}

	totalAmount = math.Round(totalAmount*100) / 100

	if dto.AmountPaid < 0 || math.IsNaN(dto.AmountPaid) {
		return nil, domain.ErrInvalidPayment
	}

	amountPaid := dto.AmountPaid
	if paymentMethod != domain.PaymentMethodCash || amountPaid == 0 {
		amountPaid = totalAmount
	}

	if amountPaid+1e-9 < totalAmount {
		return nil, domain.ErrInvalidPayment
	}

	changeAmount := math.Round((amountPaid-totalAmount)*100) / 100
	if changeAmount < 0 {
		changeAmount = 0
	}

	var customerID *uuid.UUID
	customerName := strings.TrimSpace(dto.CustomerName)
	if customerName == "" {
		customerName = "Cliente Mostrador / Ocasional"
	}
	if dto.CustomerID != nil && *dto.CustomerID != "" {
		if parsed, err := uuid.Parse(*dto.CustomerID); err == nil {
			customerID = &parsed
		}
	}

	sale := &domain.Sale{
		ID:            uuid.New(),
		CustomerID:    customerID,
		CustomerName:  customerName,
		UserID:        userID,
		UserName:      userName,
		TotalAmount:   totalAmount,
		PaymentMethod: paymentMethod,
		AmountPaid:    amountPaid,
		ChangeAmount:  changeAmount,
		Notes:         strings.TrimSpace(dto.Notes),
		Items:         saleItems,
		CreatedAt:     now,
	}

	// Orden determinístico de IDs de productos para bloqueo FOR UPDATE sin deadlocks
	productIDs := make([]uuid.UUID, 0, len(requiredByProduct))
	for pid := range requiredByProduct {
		productIDs = append(productIDs, pid)
	}
	sort.Slice(productIDs, func(i, j int) bool {
		return productIDs[i].String() < productIDs[j].String()
	})

	// Ejecutar transacción ACID real: todas las operaciones usan exclusivamente `tx`
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 1. Bloquear filas de productos (FOR UPDATE) y revalidar stock real bajo concurrencia
		lockedProducts := make(map[uuid.UUID]*lockedProductRow, len(productIDs))
		for _, pid := range productIDs {
			var row lockedProductRow
			if err := tx.Raw(
				"SELECT id, quantity, cost, name, sku, COALESCE(unit, '') AS unit FROM products WHERE id = ? FOR UPDATE",
				pid,
			).Scan(&row).Error; err != nil {
				return err
			}
			if row.ID == uuid.Nil {
				return fmt.Errorf("%w: producto no encontrado", domain.ErrInvalidSaleItem)
			}

			reqQty := requiredByProduct[pid]
			if row.Quantity+1e-9 < reqQty {
				return fmt.Errorf("%w: '%s' tiene %.3g %s disponibles y se solicitan %.3g %s",
					domain.ErrInsufficientStock, row.Name, row.Quantity, row.Unit, reqQty, row.Unit)
			}
			lockedProducts[pid] = &row
		}

		// 2. Guardar la venta y generar número correlativo dentro de `tx`
		if err := s.repo.CreateTx(ctx, tx, sale); err != nil {
			return err
		}

		// 3. Descontar inventario físico, lotes FEFO/FIFO y asentar Kardex dentro de `tx`
		for _, item := range sale.Items {
			row := lockedProducts[item.ProductID]
			oldStock := row.Quantity
			newStock := roundStock(oldStock - item.BaseQuantity)
			if newStock < 0 {
				return fmt.Errorf("%w: '%s' sin existencias suficientes", domain.ErrInsufficientStock, row.Name)
			}

			row.Quantity = newStock
			if err := tx.Table("products").
				Where("id = ?", item.ProductID).
				Updates(map[string]any{
					"quantity":   newStock,
					"updated_at": now,
				}).Error; err != nil {
				return err
			}

			// Descontar de lotes por FEFO (vencimiento más próximo) y luego FIFO (más antiguo)
			var batches []lockedBatchRow
			if err := tx.Raw(
				`SELECT id, batch_number, quantity
				 FROM inventory_batches
				 WHERE product_id = ? AND quantity > 0
				 ORDER BY expiration_date ASC NULLS LAST, created_at ASC
				 FOR UPDATE`,
				item.ProductID,
			).Scan(&batches).Error; err != nil {
				return err
			}

			remainingToDeduct := roundStock(item.BaseQuantity)
			var lastBatchID *uuid.UUID
			var lastBatchNumber *string

			for _, b := range batches {
				if remainingToDeduct <= 1e-9 {
					break
				}
				toTake := b.Quantity
				if remainingToDeduct < toTake {
					toTake = remainingToDeduct
				}
				toTake = roundStock(toTake)
				updatedBatchQty := roundStock(b.Quantity - toTake)
				if updatedBatchQty < 0 {
					updatedBatchQty = 0
				}
				if err := tx.Table("inventory_batches").
					Where("id = ?", b.ID).
					Updates(map[string]any{
						"quantity":   updatedBatchQty,
						"updated_at": now,
					}).Error; err != nil {
					return err
				}
				remainingToDeduct = roundStock(remainingToDeduct - toTake)
				batchIDCopy := b.ID
				batchNumCopy := b.BatchNumber
				lastBatchID = &batchIDCopy
				lastBatchNumber = &batchNumCopy
			}

			// Asentar movimiento en Kardex Valorizado dentro de la misma transacción `tx`
			reason := fmt.Sprintf("Venta en mostrador Factura %s", sale.InvoiceNumber)
			reasonType := "sale"
			refType := "sale"
			saleIDCopy := sale.ID
			invoiceCopy := sale.InvoiceNumber
			unitCost := math.Round(row.Cost*10000) / 10000
			notes := fmt.Sprintf("Venta de %.3g %s (%.3g %s base) a cliente %s",
				item.Quantity, item.PresentationName, item.BaseQuantity, row.Unit, sale.CustomerName)

			kardexRow := txInventoryLogRow{
				ID:              uuid.New(),
				ProductID:       row.ID,
				ProductName:     row.Name,
				Unit:            row.Unit,
				BatchID:         lastBatchID,
				BatchNumber:     lastBatchNumber,
				SKU:             row.SKU,
				Type:            string(inventoryDomain.LogTypeOutbound),
				Quantity:        roundStock(item.BaseQuantity),
				PreviousStock:   roundStock(oldStock),
				NewStock:        roundStock(newStock),
				UnitCost:        unitCost,
				TotalCost:       math.Round(item.BaseQuantity*unitCost*100) / 100,
				BalanceCost:     unitCost,
				ReferenceID:     &saleIDCopy,
				ReferenceType:   &refType,
				ReferenceNumber: &invoiceCopy,
				Reason:          reason,
				ReasonType:      &reasonType,
				UserID:          userID.String(),
				UserName:        userName,
				Notes:           &notes,
				CreatedAt:       now,
				Undoable:        false,
			}

			if err := tx.Create(&kardexRow).Error; err != nil {
				return err
			}
		}

		// 4. Registrar auditoría dentro de `tx`
		if s.auditService != nil {
			if err := s.auditService.RecordTx(ctx, tx, auditDomain.AuditEntry{
				Module:      "sales",
				Action:      auditDomain.ActionCreate,
				EntityType:  "sale",
				EntityID:    sale.ID.String(),
				Description: fmt.Sprintf("Venta %s registrada por %.2f", sale.InvoiceNumber, sale.TotalAmount),
				After: map[string]any{
					"invoice_number": sale.InvoiceNumber,
					"total_amount":   sale.TotalAmount,
					"payment_method": sale.PaymentMethod,
				},
				Metadata: map[string]any{
					"customer_name": sale.CustomerName,
					"items_count":   len(sale.Items),
				},
			}); err != nil {
				return err
			}
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	return toSaleResponse(sale), nil
}

func (s *SaleService) GetSaleByID(ctx context.Context, id uuid.UUID) (*SaleResponse, error) {
	sale, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return toSaleResponse(sale), nil
}

func (s *SaleService) GetSales(ctx context.Context, filters *domain.SaleFilters) (*SaleListResponse, error) {
	result, err := s.repo.GetAll(ctx, filters)
	if err != nil {
		return nil, err
	}

	dtos := make([]*SaleResponse, len(result.Data))
	for i, sale := range result.Data {
		dtos[i] = toSaleResponse(sale)
	}

	return &SaleListResponse{
		Data:       dtos,
		Total:      result.Total,
		Page:       result.Page,
		Limit:      result.Limit,
		TotalPages: result.TotalPages,
	}, nil
}

func (s *SaleService) GetMetrics(ctx context.Context) (*SaleMetricsResponse, error) {
	m, err := s.repo.GetMetrics(ctx)
	if err != nil {
		return nil, err
	}

	return &SaleMetricsResponse{
		TodaySalesCount:   m.TodaySalesCount,
		TodayTotalRevenue: m.TodayTotalRevenue,
		MonthSalesCount:   m.MonthSalesCount,
		MonthTotalRevenue: m.MonthTotalRevenue,
		AverageTicket:     m.AverageTicket,
	}, nil
}

func toSaleResponse(s *domain.Sale) *SaleResponse {
	items := make([]SaleItemResponse, len(s.Items))
	for i, item := range s.Items {
		var presID *string
		if item.PresentationID != nil {
			str := item.PresentationID.String()
			presID = &str
		}
		items[i] = SaleItemResponse{
			ID:               item.ID.String(),
			ProductID:        item.ProductID.String(),
			ProductName:      item.ProductName,
			ProductSKU:       item.ProductSKU,
			ProductUnit:      item.ProductUnit,
			PresentationID:   presID,
			PresentationName: item.PresentationName,
			Quantity:         item.Quantity,
			ConversionFactor: item.ConversionFactor,
			BaseQuantity:     item.BaseQuantity,
			UnitPrice:        item.UnitPrice,
			Subtotal:         item.Subtotal,
		}
	}

	var customerID *string
	if s.CustomerID != nil {
		str := s.CustomerID.String()
		customerID = &str
	}

	return &SaleResponse{
		ID:            s.ID.String(),
		InvoiceNumber: s.InvoiceNumber,
		CustomerID:    customerID,
		CustomerName:  s.CustomerName,
		UserID:        s.UserID.String(),
		UserName:      s.UserName,
		TotalAmount:   s.TotalAmount,
		PaymentMethod: string(s.PaymentMethod),
		AmountPaid:    s.AmountPaid,
		ChangeAmount:  s.ChangeAmount,
		Notes:         s.Notes,
		Items:         items,
		CreatedAt:     s.CreatedAt,
	}
}
