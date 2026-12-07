package application

import (
	"context"
	"fmt"
	"math"
	"time"

	auditDomain "api-go/internal/audit/domain"
	inventoryDomain "api-go/internal/inventory/domain"
	productDomain "api-go/internal/products/domain"
	"api-go/internal/purchases/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PurchaseService struct {
	repo          domain.PurchaseRepository
	productRepo   productDomain.ProductRepository
	inventoryRepo inventoryDomain.InventoryRepository
	auditService  auditDomain.AuditService
	db            *gorm.DB
}

func NewPurchaseService(
	repo domain.PurchaseRepository,
	productRepo productDomain.ProductRepository,
	inventoryRepo inventoryDomain.InventoryRepository,
	auditService auditDomain.AuditService,
	db *gorm.DB,
) *PurchaseService {
	return &PurchaseService{
		repo:          repo,
		productRepo:   productRepo,
		inventoryRepo: inventoryRepo,
		auditService:  auditService,
		db:            db,
	}
}

func (s *PurchaseService) CreatePurchase(ctx context.Context, dto *PurchaseCreateDto) (*PurchaseResponse, error) {
	supplierID, err := uuid.Parse(dto.SupplierID)
	if err != nil {
		return nil, err
	}

	warehouseID, err := uuid.Parse(dto.WarehouseID)
	if err != nil {
		return nil, err
	}

	var items []domain.PurchaseItem
	var totalAmount float64

	for _, itemDto := range dto.Items {
		prodID, err := uuid.Parse(itemDto.ProductID)
		if err != nil {
			return nil, err
		}

		// Valida que el producto exista
		_, err = s.productRepo.GetByID(ctx, prodID)
		if err != nil {
			return nil, err
		}

		subtotal := float64(itemDto.Quantity) * itemDto.UnitCost
		totalAmount += subtotal

		items = append(items, domain.PurchaseItem{
			ID:        uuid.New(),
			ProductID: prodID,
			Quantity:  itemDto.Quantity,
			UnitCost:  itemDto.UnitCost,
			Subtotal:  subtotal,
		})
	}

	purchase := &domain.Purchase{
		ID:          uuid.New(),
		SupplierID:  supplierID,
		WarehouseID: warehouseID,
		Items:       items,
		Status:      domain.PurchaseStatusPending,
		TotalAmount: totalAmount,
		Notes:       dto.Notes,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	// El número de orden "Number" será generado y asignado dentro del repositorio usando una secuencia de BD

	if err := s.repo.Create(ctx, purchase); err != nil {
		return nil, err
	}

	// Obtenemos la compra creada para incluir los nombres (Supplier, Warehouse, Products) generados por los Joins
	createdPurchase, err := s.repo.GetByID(ctx, purchase.ID)
	if err != nil {
		return nil, err
	}

	if s.auditService != nil {
		s.auditService.Record(ctx, auditDomain.AuditEntry{
			Module:      "purchases",
			Action:      auditDomain.ActionCreate,
			EntityType:  "purchase",
			EntityID:    createdPurchase.ID.String(),
			Description: fmt.Sprintf("Orden de compra %s creada", createdPurchase.Number),
			After: map[string]any{
				"number":       createdPurchase.Number,
				"status":       createdPurchase.Status,
				"total_amount": createdPurchase.TotalAmount,
			},
			Metadata: map[string]any{
				"supplier_id":  createdPurchase.SupplierID.String(),
				"warehouse_id": createdPurchase.WarehouseID.String(),
				"items_count":  len(createdPurchase.Items),
			},
		})
	}

	return toPurchaseResponse(createdPurchase), nil
}

func (s *PurchaseService) ReceivePurchase(ctx context.Context, id uuid.UUID, userID, userName string) (*PurchaseResponse, error) {
	purchase, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if purchase.Status == domain.PurchaseStatusCancelled {
		return nil, domain.ErrCannotReceiveCancelled
	}
	if purchase.Status == domain.PurchaseStatusReceived {
		return nil, domain.ErrAlreadyReceived
	}

	now := time.Now()

	// Transacción atómica ACID real sobre `tx`
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		type lockedProd struct {
			ID       uuid.UUID
			Name     string
			SKU      string
			Unit     string
			Quantity float64
			Cost     float64
		}
		type txBatchRow struct {
			ID          uuid.UUID  `gorm:"column:id"`
			ProductID   uuid.UUID  `gorm:"column:product_id"`
			BatchNumber string     `gorm:"column:batch_number"`
			Quantity    float64    `gorm:"column:quantity"`
			Cost        *float64   `gorm:"column:cost"`
			SupplierID  *uuid.UUID `gorm:"column:supplier_id"`
			CreatedAt   time.Time  `gorm:"column:created_at"`
			UpdatedAt   time.Time  `gorm:"column:updated_at"`
		}
		type txKardexRow struct {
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

		for _, item := range purchase.Items {
			var prod lockedProd
			if err := tx.Raw(
				"SELECT id, name, sku, COALESCE(unit, '') AS unit, quantity, cost FROM products WHERE id = ? FOR UPDATE",
				item.ProductID,
			).Scan(&prod).Error; err != nil {
				return err
			}
			if prod.ID == uuid.Nil {
				return fmt.Errorf("producto no encontrado: %s", item.ProductID)
			}

			oldStock := math.Round(prod.Quantity*1000) / 1000
			oldCost := prod.Cost
			qtyIn := math.Round(float64(item.Quantity)*1000) / 1000
			unitCostIn := math.Round(item.UnitCost*10000) / 10000

			newStock := math.Round((oldStock+qtyIn)*1000) / 1000

			// Cálculo del Costo Promedio Ponderado (CPP) con 4 decimales
			var newCPP float64
			if oldStock <= 0 {
				newCPP = unitCostIn
			} else {
				totalVal := (oldStock * oldCost) + (qtyIn * unitCostIn)
				newCPP = math.Round((totalVal/newStock)*10000) / 10000
			}

			// 1. Actualizar producto dentro de `tx`
			if err := tx.Table("products").Where("id = ?", prod.ID).Updates(map[string]any{
				"quantity":   newStock,
				"cost":       newCPP,
				"updated_at": now,
			}).Error; err != nil {
				return err
			}

			// 2. Crear lote de inventario dentro de `tx`
			batchID := uuid.New()
			batchNumber := fmt.Sprintf("LOTE-%s-%s", purchase.Number, prod.SKU)
			supplierIDCopy := purchase.SupplierID
			costCopy := unitCostIn
			if err := tx.Table("inventory_batches").Create(&txBatchRow{
				ID:          batchID,
				ProductID:   prod.ID,
				BatchNumber: batchNumber,
				Quantity:    qtyIn,
				Cost:        &costCopy,
				SupplierID:  &supplierIDCopy,
				CreatedAt:   now,
				UpdatedAt:   now,
			}).Error; err != nil {
				return err
			}

			// 3. Registrar movimiento de Entrada en Kardex Valorizado dentro de `tx`
			reason := fmt.Sprintf("Recepción Orden de Compra %s", purchase.Number)
			reasonType := "purchase"
			refType := "purchase"
			refID := purchase.ID
			refNum := purchase.Number
			notes := fmt.Sprintf("Ingreso por orden de compra %s. Proveedor: %s. Almacén: %s", purchase.Number, purchase.SupplierName, purchase.WarehouseName)

			if err := tx.Table("inventory_logs").Create(&txKardexRow{
				ID:              uuid.New(),
				ProductID:       prod.ID,
				ProductName:     prod.Name,
				Unit:            prod.Unit,
				BatchID:         &batchID,
				BatchNumber:     &batchNumber,
				SKU:             prod.SKU,
				Type:            string(inventoryDomain.LogTypeInbound),
				Quantity:        qtyIn,
				PreviousStock:   oldStock,
				NewStock:        newStock,
				UnitCost:        unitCostIn,
				TotalCost:       math.Round(qtyIn*unitCostIn*100) / 100,
				BalanceCost:     newCPP,
				ReferenceID:     &refID,
				ReferenceType:   &refType,
				ReferenceNumber: &refNum,
				Reason:          reason,
				ReasonType:      &reasonType,
				UserID:          userID,
				UserName:        userName,
				Notes:           &notes,
				CreatedAt:       now,
				Undoable:        false,
			}).Error; err != nil {
				return err
			}
		}

		// 4. Actualizar estado de la Orden de Compra dentro de `tx`
		purchase.Status = domain.PurchaseStatusReceived
		purchase.ReceivedAt = &now
		purchase.UpdatedAt = now

		if err := tx.Table("purchases").Where("id = ?", purchase.ID).Updates(map[string]any{
			"status":      string(purchase.Status),
			"received_at": now,
			"updated_at":  now,
		}).Error; err != nil {
			return err
		}

		if s.auditService != nil {
			if err := s.auditService.RecordTx(ctx, tx, auditDomain.AuditEntry{
				Module:      "purchases",
				Action:      auditDomain.ActionReceive,
				EntityType:  "purchase",
				EntityID:    purchase.ID.String(),
				Description: fmt.Sprintf("Orden de compra %s recibida", purchase.Number),
				Before:      map[string]any{"status": domain.PurchaseStatusPending},
				After:       map[string]any{"status": domain.PurchaseStatusReceived},
				Metadata: map[string]any{
					"purchase_number": purchase.Number,
					"total_amount":    purchase.TotalAmount,
					"items_count":     len(purchase.Items),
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

	return toPurchaseResponse(purchase), nil
}

func (s *PurchaseService) CancelPurchase(ctx context.Context, id uuid.UUID) (*PurchaseResponse, error) {
	purchase, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if purchase.Status == domain.PurchaseStatusReceived {
		return nil, domain.ErrCannotCancelReceived
	}

	previousStatus := purchase.Status
	purchase.Status = domain.PurchaseStatusCancelled
	purchase.UpdatedAt = time.Now()

	if err := s.repo.UpdateStatus(ctx, purchase); err != nil {
		return nil, err
	}

	if s.auditService != nil {
		s.auditService.Record(ctx, auditDomain.AuditEntry{
			Module:      "purchases",
			Action:      auditDomain.ActionCancel,
			EntityType:  "purchase",
			EntityID:    purchase.ID.String(),
			Description: fmt.Sprintf("Orden de compra %s cancelada", purchase.Number),
			Before:      map[string]any{"status": previousStatus},
			After:       map[string]any{"status": domain.PurchaseStatusCancelled},
			Metadata: map[string]any{
				"purchase_number": purchase.Number,
			},
		})
	}

	return toPurchaseResponse(purchase), nil
}

func (s *PurchaseService) GetPurchaseByID(ctx context.Context, id uuid.UUID) (*PurchaseResponse, error) {
	purchase, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return toPurchaseResponse(purchase), nil
}

func (s *PurchaseService) GetPurchases(ctx context.Context, page, limit int, filters *domain.PurchaseFilters, sortBy, sortOrder string) (*PurchaseListResponse, error) {
	result, err := s.repo.GetAll(ctx, page, limit, filters, sortBy, sortOrder)
	if err != nil {
		return nil, err
	}

	data := make([]*PurchaseResponse, 0, len(result.Data))
	for _, p := range result.Data {
		data = append(data, toPurchaseResponse(p))
	}

	return &PurchaseListResponse{
		Data:       data,
		Total:      result.Total,
		Page:       result.Page,
		Limit:      result.Limit,
		TotalPages: result.TotalPages,
	}, nil
}

func (s *PurchaseService) GetMetrics(ctx context.Context) (*PurchaseMetricsResponse, error) {
	metrics, err := s.repo.GetMetrics(ctx)
	if err != nil {
		return nil, err
	}

	return &PurchaseMetricsResponse{
		TotalOrders:          metrics.TotalOrders,
		PendingOrders:        metrics.PendingOrders,
		ReceivedThisMonth:    metrics.ReceivedThisMonth,
		TotalAmountThisMonth: metrics.TotalAmountThisMonth,
	}, nil
}

func toPurchaseResponse(purchase *domain.Purchase) *PurchaseResponse {
	resp := &PurchaseResponse{
		ID:            purchase.ID.String(),
		Number:        purchase.Number,
		SupplierID:    purchase.SupplierID.String(),
		SupplierName:  purchase.SupplierName,
		WarehouseID:   purchase.WarehouseID.String(),
		WarehouseName: purchase.WarehouseName,
		Status:        purchase.Status,
		TotalAmount:   purchase.TotalAmount,
		Notes:         purchase.Notes,
		CreatedAt:     purchase.CreatedAt,
		ReceivedAt:    purchase.ReceivedAt,
		UpdatedAt:     purchase.UpdatedAt,
	}

	var items []PurchaseItemResponse
	for _, item := range purchase.Items {
		items = append(items, PurchaseItemResponse{
			ProductID:   item.ProductID.String(),
			ProductName: item.ProductName,
			SKU:         item.SKU,
			Quantity:    item.Quantity,
			UnitCost:    item.UnitCost,
			Unit:        item.Unit,
			Subtotal:    item.Subtotal,
		})
	}
	resp.Items = items

	return resp
}
