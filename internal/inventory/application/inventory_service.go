package application

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	auditDomain "api-go/internal/audit/domain"
	"api-go/internal/inventory/domain"
	productDomain "api-go/internal/products/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type InventoryService interface {
	GetBatches(ctx context.Context, filters *domain.BatchFilters) ([]*domain.InventoryBatch, error)
	GetCriticalStock(ctx context.Context, minStock float64) ([]*domain.CriticalStockItem, error)
	GetMetrics(ctx context.Context) (*domain.InventoryMetrics, error)
	GetLogs(ctx context.Context, filters *domain.InventoryFilters) (*domain.PaginatedLogsResult, error)
	GetProductKardex(ctx context.Context, productID uuid.UUID, filters *domain.InventoryFilters) (*domain.ProductKardexResult, error)
	GetAnalytics(ctx context.Context, periodDays int) (*domain.InventoryAnalytics, error)

	AdjustStock(ctx context.Context, req domain.AdjustStockRequest, userID, userName string) (*domain.InventoryLog, *domain.StockAdjustment, error)
	QuickAdjust(ctx context.Context, adjustments []domain.QuickAdjustment, userID, userName string) ([]*domain.InventoryLog, error)
	RegisterInbound(ctx context.Context, op domain.InboundOperation, userID, userName string) (*domain.InventoryLog, error)
	RegisterOutbound(ctx context.Context, op domain.OutboundOperation, userID, userName string) ([]*domain.InventoryLog, error)
	RegisterWaste(ctx context.Context, op domain.WasteOperation, userID, userName string) ([]*domain.InventoryLog, error)
	RegisterCustomerReturn(ctx context.Context, op domain.CustomerReturnOperation, userID, userName string) (*domain.InventoryLog, error)
	RegisterSupplierReturn(ctx context.Context, op domain.SupplierReturnOperation, userID, userName string) ([]*domain.InventoryLog, error)
	UndoLog(ctx context.Context, logID uuid.UUID, userID, userName string) (*domain.InventoryLog, error)
}

type inventoryService struct {
	repo         domain.InventoryRepository
	productRepo  productDomain.ProductRepository
	auditService auditDomain.AuditService
	db           *gorm.DB
}

func NewInventoryService(
	repo domain.InventoryRepository,
	productRepo productDomain.ProductRepository,
	auditService auditDomain.AuditService,
	db *gorm.DB,
) InventoryService {
	return &inventoryService{
		repo:         repo,
		productRepo:  productRepo,
		auditService: auditService,
		db:           db,
	}
}

// Row structs for transactional SQL with FOR UPDATE
type txProductRow struct {
	ID         uuid.UUID
	Name       string
	SKU        string
	Unit       string
	Quantity   float64
	Cost       float64
	SupplierID *uuid.UUID
}

type txBatchRow struct {
	ID             uuid.UUID
	ProductID      uuid.UUID
	BatchNumber    string
	ExpirationDate *time.Time
	Quantity       float64
	Cost           *float64
	SupplierID     *uuid.UUID
	CreatedAt      time.Time
}

type txBatchInsert struct {
	ID             uuid.UUID  `gorm:"column:id"`
	ProductID      uuid.UUID  `gorm:"column:product_id"`
	BatchNumber    string     `gorm:"column:batch_number"`
	ExpirationDate *time.Time `gorm:"column:expiration_date"`
	Quantity       float64    `gorm:"column:quantity"`
	Cost           *float64   `gorm:"column:cost"`
	SupplierID     *uuid.UUID `gorm:"column:supplier_id"`
	Notes          *string    `gorm:"column:notes"`
	CreatedAt      time.Time  `gorm:"column:created_at"`
	UpdatedAt      time.Time  `gorm:"column:updated_at"`
}

func (txBatchInsert) TableName() string { return "inventory_batches" }

type txLogInsert struct {
	ID              uuid.UUID  `gorm:"column:id"`
	ProductID       uuid.UUID  `gorm:"column:product_id"`
	ProductName     string     `gorm:"column:product_name"`
	Unit            string     `gorm:"column:unit"`
	VariantID       *uuid.UUID `gorm:"column:variant_id"`
	VariantName     *string    `gorm:"column:variant_name"`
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

func (txLogInsert) TableName() string { return "inventory_logs" }

type txAdjustmentInsert struct {
	ID          uuid.UUID  `gorm:"column:id"`
	ProductID   uuid.UUID  `gorm:"column:product_id"`
	ProductName string     `gorm:"column:product_name"`
	BatchID     *uuid.UUID `gorm:"column:batch_id"`
	BatchNumber *string    `gorm:"column:batch_number"`
	SKU         string     `gorm:"column:sku"`
	OldStock    float64    `gorm:"column:old_stock"`
	NewStock    float64    `gorm:"column:new_stock"`
	Reason      string     `gorm:"column:reason"`
	UserID      string     `gorm:"column:user_id"`
	UserName    string     `gorm:"column:user_name"`
	CreatedAt   time.Time  `gorm:"column:created_at"`
}

func (txAdjustmentInsert) TableName() string { return "stock_adjustments" }

func roundStock(v float64) float64 {
	r := math.Round(v*1000) / 1000
	if r < 0 && math.Abs(r) < 1e-6 {
		return 0
	}
	return r
}

func roundCost(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func roundMoney(v float64) float64 {
	return math.Round(v*100) / 100
}

func isValidPositiveFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0
}

func isValidNonNegativeFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

func resolveFactor(factor *float64) float64 {
	if factor != nil && isValidPositiveFloat(*factor) {
		return *factor
	}
	return 1.0
}

func lockProduct(tx *gorm.DB, productID uuid.UUID) (*txProductRow, error) {
	var row txProductRow
	if err := tx.Raw(
		"SELECT id, name, sku, COALESCE(unit, '') AS unit, quantity, cost, supplier_id FROM products WHERE id = ? FOR UPDATE",
		productID,
	).Scan(&row).Error; err != nil {
		return nil, err
	}
	if row.ID == uuid.Nil {
		return nil, domain.ErrProductNotFound
	}
	return &row, nil
}

func insertLogTx(tx *gorm.DB, l *domain.InventoryLog) error {
	row := txLogInsert{
		ID:              l.ID,
		ProductID:       l.ProductID,
		ProductName:     l.ProductName,
		Unit:            l.Unit,
		VariantID:       l.VariantID,
		VariantName:     l.VariantName,
		BatchID:         l.BatchID,
		BatchNumber:     l.BatchNumber,
		SKU:             l.SKU,
		Type:            string(l.Type),
		Quantity:        l.Quantity,
		PreviousStock:   l.PreviousStock,
		NewStock:        l.NewStock,
		UnitCost:        l.UnitCost,
		TotalCost:       l.TotalCost,
		BalanceCost:     l.BalanceCost,
		ReferenceID:     l.ReferenceID,
		ReferenceType:   l.ReferenceType,
		ReferenceNumber: l.ReferenceNumber,
		Reason:          l.Reason,
		ReasonType:      l.ReasonType,
		UserID:          l.UserID,
		UserName:        l.UserName,
		Notes:           l.Notes,
		CreatedAt:       l.CreatedAt,
		Undoable:        l.Undoable,
	}
	return tx.Create(&row).Error
}

func (s *inventoryService) GetBatches(ctx context.Context, filters *domain.BatchFilters) ([]*domain.InventoryBatch, error) {
	return s.repo.GetBatchesFiltered(ctx, filters)
}

func (s *inventoryService) GetCriticalStock(ctx context.Context, minStock float64) ([]*domain.CriticalStockItem, error) {
	return s.repo.GetCriticalStock(ctx, minStock)
}

func (s *inventoryService) GetMetrics(ctx context.Context) (*domain.InventoryMetrics, error) {
	return s.repo.GetMetrics(ctx)
}

func (s *inventoryService) GetLogs(ctx context.Context, filters *domain.InventoryFilters) (*domain.PaginatedLogsResult, error) {
	return s.repo.GetLogs(ctx, filters)
}

func (s *inventoryService) GetProductKardex(ctx context.Context, productID uuid.UUID, filters *domain.InventoryFilters) (*domain.ProductKardexResult, error) {
	return s.repo.GetProductKardex(ctx, productID, filters)
}

func (s *inventoryService) GetAnalytics(ctx context.Context, periodDays int) (*domain.InventoryAnalytics, error) {
	return s.repo.GetAnalytics(ctx, periodDays)
}

func (s *inventoryService) adjustSingleProductTx(
	ctx context.Context,
	tx *gorm.DB,
	req domain.AdjustStockRequest,
	userID, userName string,
	refType string,
	now time.Time,
) (*domain.InventoryLog, *domain.StockAdjustment, error) {
	if !isValidNonNegativeFloat(req.NewStock) {
		return nil, nil, domain.ErrInvalidStockQuantity
	}

	prod, err := lockProduct(tx, req.ProductID)
	if err != nil {
		return nil, nil, err
	}

	targetNewStock := roundStock(req.NewStock)
	oldProductStock := roundStock(prod.Quantity)
	var newProductStock float64
	var diffQuantity float64
	var batchID *uuid.UUID
	var batchNumber *string

	if req.BatchID != nil && *req.BatchID != uuid.Nil {
		var b txBatchRow
		if err := tx.Raw(
			"SELECT id, product_id, batch_number, expiration_date, quantity, cost, supplier_id, created_at FROM inventory_batches WHERE id = ? FOR UPDATE",
			*req.BatchID,
		).Scan(&b).Error; err != nil {
			return nil, nil, err
		}
		if b.ID == uuid.Nil {
			return nil, nil, domain.ErrBatchNotFound
		}
		if b.ProductID != prod.ID {
			return nil, nil, domain.ErrBatchProductMismatch
		}

		diffQuantity = roundStock(targetNewStock - b.Quantity)
		if math.Abs(diffQuantity) < 1e-6 {
			return nil, nil, nil
		}

		if err := tx.Table("inventory_batches").Where("id = ?", b.ID).Updates(map[string]any{
			"quantity":   targetNewStock,
			"updated_at": now,
		}).Error; err != nil {
			return nil, nil, err
		}

		bIDCopy := b.ID
		bNumCopy := b.BatchNumber
		batchID = &bIDCopy
		batchNumber = &bNumCopy
		newProductStock = roundStock(math.Max(0, oldProductStock+diffQuantity))
	} else {
		diffQuantity = roundStock(targetNewStock - oldProductStock)
		if math.Abs(diffQuantity) < 1e-6 {
			return nil, nil, nil
		}
		newProductStock = targetNewStock

		// Sincronizar lotes para mantener consistencia FEFO/FIFO
		var batches []txBatchRow
		if err := tx.Raw(
			`SELECT id, product_id, batch_number, expiration_date, quantity, cost, supplier_id, created_at
			 FROM inventory_batches
			 WHERE product_id = ?
			 ORDER BY expiration_date ASC NULLS LAST, created_at ASC
			 FOR UPDATE`,
			prod.ID,
		).Scan(&batches).Error; err != nil {
			return nil, nil, err
		}

		if diffQuantity > 0 {
			if len(batches) > 0 {
				// Incrementar el lote más reciente (último) o el primero con stock
				targetIdx := len(batches) - 1
				newBatchQty := roundStock(batches[targetIdx].Quantity + diffQuantity)
				if err := tx.Table("inventory_batches").Where("id = ?", batches[targetIdx].ID).Updates(map[string]any{
					"quantity":   newBatchQty,
					"updated_at": now,
				}).Error; err != nil {
					return nil, nil, err
				}
				bIDCopy := batches[targetIdx].ID
				bNumCopy := batches[targetIdx].BatchNumber
				batchID = &bIDCopy
				batchNumber = &bNumCopy
			} else if newProductStock > 0 {
				costCopy := prod.Cost
				newBatchID := uuid.New()
				newBatchNum := fmt.Sprintf("LOTE-AJ-%s", strings.ToUpper(newBatchID.String()[:6]))
				if err := tx.Create(&txBatchInsert{
					ID:          newBatchID,
					ProductID:   prod.ID,
					BatchNumber: newBatchNum,
					Quantity:    newProductStock,
					Cost:        &costCopy,
					SupplierID:  prod.SupplierID,
					CreatedAt:   now,
					UpdatedAt:   now,
				}).Error; err != nil {
					return nil, nil, err
				}
				batchID = &newBatchID
				batchNumber = &newBatchNum
			}
		} else {
			// diffQuantity < 0: descontar FEFO/FIFO de lotes con stock > 0
			remaining := roundStock(-diffQuantity)
			for _, b := range batches {
				if remaining <= 0 {
					break
				}
				if b.Quantity <= 0 {
					continue
				}
				take := b.Quantity
				if remaining < take {
					take = remaining
				}
				updatedQty := roundStock(b.Quantity - take)
				if err := tx.Table("inventory_batches").Where("id = ?", b.ID).Updates(map[string]any{
					"quantity":   updatedQty,
					"updated_at": now,
				}).Error; err != nil {
					return nil, nil, err
				}
				remaining = roundStock(remaining - take)
				bIDCopy := b.ID
				bNumCopy := b.BatchNumber
				batchID = &bIDCopy
				batchNumber = &bNumCopy
			}
		}
	}

	if err := tx.Table("products").Where("id = ?", prod.ID).Updates(map[string]any{
		"quantity":   newProductStock,
		"updated_at": now,
	}).Error; err != nil {
		return nil, nil, err
	}

	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "Ajuste auditado de inventario"
	}
	reasonType := "correction"
	refTypeCopy := refType

	log := &domain.InventoryLog{
		ID:            uuid.New(),
		ProductID:     prod.ID,
		ProductName:   prod.Name,
		Unit:          prod.Unit,
		BatchID:       batchID,
		BatchNumber:   batchNumber,
		SKU:           prod.SKU,
		Type:          domain.LogTypeAdjustment,
		Quantity:      diffQuantity,
		PreviousStock: oldProductStock,
		NewStock:      newProductStock,
		UnitCost:      roundCost(prod.Cost),
		TotalCost:     roundMoney(math.Abs(diffQuantity) * prod.Cost),
		BalanceCost:   roundCost(prod.Cost),
		ReferenceType: &refTypeCopy,
		Reason:        reason,
		ReasonType:    &reasonType,
		UserID:        userID,
		UserName:      userName,
		CreatedAt:     now,
		Undoable:      true,
	}

	if err := insertLogTx(tx, log); err != nil {
		return nil, nil, err
	}

	adjustment := &domain.StockAdjustment{
		ID:          uuid.New(),
		ProductID:   prod.ID,
		ProductName: prod.Name,
		BatchID:     batchID,
		BatchNumber: batchNumber,
		SKU:         prod.SKU,
		OldStock:    oldProductStock,
		NewStock:    newProductStock,
		Reason:      reason,
		UserID:      userID,
		UserName:    userName,
		CreatedAt:   now,
	}

	if err := tx.Create(&txAdjustmentInsert{
		ID:          adjustment.ID,
		ProductID:   adjustment.ProductID,
		ProductName: adjustment.ProductName,
		BatchID:     adjustment.BatchID,
		BatchNumber: adjustment.BatchNumber,
		SKU:         adjustment.SKU,
		OldStock:    adjustment.OldStock,
		NewStock:    adjustment.NewStock,
		Reason:      adjustment.Reason,
		UserID:      adjustment.UserID,
		UserName:    adjustment.UserName,
		CreatedAt:   adjustment.CreatedAt,
	}).Error; err != nil {
		return nil, nil, err
	}

	if s.auditService != nil {
		if err := s.auditService.RecordTx(ctx, tx, auditDomain.AuditEntry{
			Module:      "inventory",
			Action:      auditDomain.ActionAdjust,
			EntityType:  "product",
			EntityID:    prod.ID.String(),
			Description: fmt.Sprintf("Ajuste de stock %s (%s): %.3g → %.3g %s", prod.Name, prod.SKU, oldProductStock, newProductStock, prod.Unit),
			Before:      map[string]any{"quantity": oldProductStock},
			After:       map[string]any{"quantity": newProductStock, "diff": diffQuantity},
			Metadata:    map[string]any{"reason": reason, "reference_type": refType},
		}); err != nil {
			return nil, nil, err
		}
	}

	return log, adjustment, nil
}

func (s *inventoryService) AdjustStock(ctx context.Context, req domain.AdjustStockRequest, userID, userName string) (*domain.InventoryLog, *domain.StockAdjustment, error) {
	if !isValidNonNegativeFloat(req.NewStock) {
		return nil, nil, domain.ErrInvalidStockQuantity
	}

	var logRes *domain.InventoryLog
	var adjRes *domain.StockAdjustment
	now := time.Now()

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		l, a, err := s.adjustSingleProductTx(ctx, tx, req, userID, userName, "adjustment", now)
		if err != nil {
			return err
		}
		logRes = l
		adjRes = a
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return logRes, adjRes, nil
}

func (s *inventoryService) QuickAdjust(ctx context.Context, adjustments []domain.QuickAdjustment, userID, userName string) ([]*domain.InventoryLog, error) {
	if len(adjustments) == 0 {
		return []*domain.InventoryLog{}, nil
	}

	// Orden determinístico por ProductID para evitar deadlocks en FOR UPDATE
	sorted := make([]domain.QuickAdjustment, len(adjustments))
	copy(sorted, adjustments)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].ProductID.String() < sorted[j].ProductID.String()
	})

	logs := make([]*domain.InventoryLog, 0, len(sorted))
	now := time.Now()

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, adj := range sorted {
			reason := strings.TrimSpace(adj.Reason)
			if reason == "" {
				reason = "Conteo físico de inventario"
			}
			l, _, err := s.adjustSingleProductTx(ctx, tx, domain.AdjustStockRequest{
				ProductID: adj.ProductID,
				BatchID:   adj.BatchID,
				NewStock:  adj.NewStock,
				Reason:    reason,
			}, userID, userName, "count", now)
			if err != nil {
				return err
			}
			if l != nil {
				logs = append(logs, l)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return logs, nil
}

func (s *inventoryService) RegisterInbound(ctx context.Context, op domain.InboundOperation, userID, userName string) (*domain.InventoryLog, error) {
	if !isValidPositiveFloat(op.Quantity) {
		return nil, domain.ErrInvalidStockQuantity
	}

	factor := resolveFactor(op.ConversionFactor)
	baseQty := roundStock(op.Quantity * factor)
	if baseQty <= 0 {
		return nil, domain.ErrInvalidStockQuantity
	}

	var resultLog *domain.InventoryLog
	now := time.Now()

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prod, err := lockProduct(tx, op.ProductID)
		if err != nil {
			return err
		}

		oldStock := roundStock(prod.Quantity)
		oldCost := prod.Cost
		newStock := roundStock(oldStock + baseQty)

		// Determinar costo unitario base y recalcular CPP si se proporcionó un costo válido
		unitCost := oldCost
		hasExplicitCost := false
		if op.Cost != nil && isValidPositiveFloat(*op.Cost) {
			unitCost = roundCost(*op.Cost)
			hasExplicitCost = true
		} else if op.EstimatedCost != nil && isValidPositiveFloat(*op.EstimatedCost) {
			unitCost = roundCost(*op.EstimatedCost)
			hasExplicitCost = true
		}

		newCPP := oldCost
		if hasExplicitCost {
			if oldStock <= 0 {
				newCPP = unitCost
			} else {
				totalVal := (oldStock * oldCost) + (baseQty * unitCost)
				newCPP = roundCost(totalVal / newStock)
			}
		}

		batchID := uuid.New()
		batchNum := fmt.Sprintf("LOTE-%s", strings.ToUpper(batchID.String()[:6]))
		if op.BatchNumber != nil && strings.TrimSpace(*op.BatchNumber) != "" {
			batchNum = strings.TrimSpace(*op.BatchNumber)
		}

		supplierID := prod.SupplierID
		if op.SupplierID != nil && *op.SupplierID != uuid.Nil {
			supplierID = op.SupplierID
		}

		costCopy := unitCost
		if err := tx.Create(&txBatchInsert{
			ID:             batchID,
			ProductID:      prod.ID,
			BatchNumber:    batchNum,
			ExpirationDate: op.ExpirationDate,
			Quantity:       baseQty,
			Cost:           &costCopy,
			SupplierID:     supplierID,
			Notes:          op.Notes,
			CreatedAt:      now,
			UpdatedAt:      now,
		}).Error; err != nil {
			return err
		}

		if err := tx.Table("products").Where("id = ?", prod.ID).Updates(map[string]any{
			"quantity":   newStock,
			"cost":       newCPP,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}

		reason := strings.TrimSpace(op.Reason)
		if reason == "" {
			reason = "Entrada de mercadería"
		}
		refType := "manual"
		var refNumber *string
		if op.InvoiceNumber != nil && strings.TrimSpace(*op.InvoiceNumber) != "" {
			v := strings.TrimSpace(*op.InvoiceNumber)
			refNumber = &v
		}

		notes := op.Notes
		if factor != 1.0 {
			presLabel := "presentación"
			if op.PresentationName != nil && strings.TrimSpace(*op.PresentationName) != "" {
				presLabel = strings.TrimSpace(*op.PresentationName)
			}
			extra := fmt.Sprintf("Ingreso: %.3g %s (factor %.3g = %.3g %s base)", op.Quantity, presLabel, factor, baseQty, prod.Unit)
			if notes != nil && strings.TrimSpace(*notes) != "" {
				combined := extra + ". " + strings.TrimSpace(*notes)
				notes = &combined
			} else {
				notes = &extra
			}
		}

		log := &domain.InventoryLog{
			ID:              uuid.New(),
			ProductID:       prod.ID,
			ProductName:     prod.Name,
			Unit:            prod.Unit,
			BatchID:         &batchID,
			BatchNumber:     &batchNum,
			SKU:             prod.SKU,
			Type:            domain.LogTypeInbound,
			Quantity:        baseQty,
			PreviousStock:   oldStock,
			NewStock:        newStock,
			UnitCost:        unitCost,
			TotalCost:       roundMoney(baseQty * unitCost),
			BalanceCost:     newCPP,
			ReferenceType:   &refType,
			ReferenceNumber: refNumber,
			Reason:          reason,
			ReasonType:      op.ReasonType,
			UserID:          userID,
			UserName:        userName,
			Notes:           notes,
			CreatedAt:       now,
			Undoable:        true,
		}

		if err := insertLogTx(tx, log); err != nil {
			return err
		}

		if s.auditService != nil {
			if err := s.auditService.RecordTx(ctx, tx, auditDomain.AuditEntry{
				Module:      "inventory",
				Action:      auditDomain.ActionCreate,
				EntityType:  "inventory_inbound",
				EntityID:    log.ID.String(),
				Description: fmt.Sprintf("Entrada de %.3g %s de %s (Lote %s)", baseQty, prod.Unit, prod.Name, batchNum),
				Before:      map[string]any{"quantity": oldStock, "cost": oldCost},
				After:       map[string]any{"quantity": newStock, "cost": newCPP},
				Metadata:    map[string]any{"batch_number": batchNum, "unit_cost": unitCost},
			}); err != nil {
				return err
			}
		}

		resultLog = log
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resultLog, nil
}

// deductStockFEFO ejecuta descuento atómico de producto + lotes (específico o FEFO/FIFO) + Kardex continuo
func (s *inventoryService) deductStockFEFO(
	ctx context.Context,
	tx *gorm.DB,
	productID uuid.UUID,
	batchID *uuid.UUID,
	baseQty float64,
	logType domain.InventoryLogType,
	reason string,
	reasonType *string,
	notes *string,
	refID *uuid.UUID,
	refType *string,
	refNumber *string,
	userID, userName string,
	undoable bool,
	now time.Time,
) ([]*domain.InventoryLog, error) {
	if !isValidPositiveFloat(baseQty) {
		return nil, domain.ErrInvalidStockQuantity
	}

	prod, err := lockProduct(tx, productID)
	if err != nil {
		return nil, err
	}

	if prod.Quantity+1e-9 < baseQty {
		return nil, fmt.Errorf("%w: '%s' tiene %.3g %s disponibles y se solicitan %.3g %s",
			domain.ErrInsufficientStock, prod.Name, prod.Quantity, prod.Unit, baseQty, prod.Unit)
	}

	var targetBatches []txBatchRow
	if batchID != nil && *batchID != uuid.Nil {
		var b txBatchRow
		if err := tx.Raw(
			"SELECT id, product_id, batch_number, expiration_date, quantity, cost, supplier_id, created_at FROM inventory_batches WHERE id = ? FOR UPDATE",
			*batchID,
		).Scan(&b).Error; err != nil {
			return nil, err
		}
		if b.ID == uuid.Nil {
			return nil, domain.ErrBatchNotFound
		}
		if b.ProductID != prod.ID {
			return nil, domain.ErrBatchProductMismatch
		}
		if b.Quantity+1e-9 < baseQty {
			return nil, fmt.Errorf("%w: el lote %s solo dispone de %.3g %s", domain.ErrInsufficientStock, b.BatchNumber, b.Quantity, prod.Unit)
		}
		targetBatches = []txBatchRow{b}
	} else {
		if err := tx.Raw(
			`SELECT id, product_id, batch_number, expiration_date, quantity, cost, supplier_id, created_at
			 FROM inventory_batches
			 WHERE product_id = ? AND quantity > 0
			 ORDER BY expiration_date ASC NULLS LAST, created_at ASC
			 FOR UPDATE`,
			prod.ID,
		).Scan(&targetBatches).Error; err != nil {
			return nil, err
		}

		totalBatched := 0.0
		for _, b := range targetBatches {
			totalBatched = roundStock(totalBatched + b.Quantity)
		}

		// Si el producto tiene stock sin lote asignado (legado), regularizar en un lote automático
		if totalBatched+1e-9 < baseQty {
			missing := roundStock(prod.Quantity - totalBatched)
			if missing > 0 {
				autoID := uuid.New()
				autoNum := fmt.Sprintf("LOTE-GRAL-%s", strings.ToUpper(autoID.String()[:4]))
				costCopy := prod.Cost
				if err := tx.Create(&txBatchInsert{
					ID:          autoID,
					ProductID:   prod.ID,
					BatchNumber: autoNum,
					Quantity:    missing,
					Cost:        &costCopy,
					SupplierID:  prod.SupplierID,
					CreatedAt:   now,
					UpdatedAt:   now,
				}).Error; err != nil {
					return nil, err
				}
				targetBatches = append(targetBatches, txBatchRow{
					ID:          autoID,
					ProductID:   prod.ID,
					BatchNumber: autoNum,
					Quantity:    missing,
					Cost:        &costCopy,
					CreatedAt:   now,
				})
				totalBatched = roundStock(totalBatched + missing)
			}
		}

		if totalBatched+1e-9 < baseQty {
			return nil, domain.ErrInsufficientStock
		}
	}

	remaining := baseQty
	runningStock := roundStock(prod.Quantity)
	unitCost := roundCost(prod.Cost)
	logs := make([]*domain.InventoryLog, 0, len(targetBatches))

	for _, b := range targetBatches {
		if remaining <= 1e-9 {
			break
		}
		take := b.Quantity
		if remaining < take {
			take = remaining
		}
		take = roundStock(take)
		updatedBatchQty := roundStock(b.Quantity - take)
		if updatedBatchQty < 0 {
			updatedBatchQty = 0
		}

		if err := tx.Table("inventory_batches").Where("id = ?", b.ID).Updates(map[string]any{
			"quantity":   updatedBatchQty,
			"updated_at": now,
		}).Error; err != nil {
			return nil, err
		}

		prevProdStock := runningStock
		nextProdStock := roundStock(math.Max(0, runningStock-take))
		runningStock = nextProdStock
		remaining = roundStock(remaining - take)

		bIDCopy := b.ID
		bNumCopy := b.BatchNumber
		log := &domain.InventoryLog{
			ID:              uuid.New(),
			ProductID:       prod.ID,
			ProductName:     prod.Name,
			Unit:            prod.Unit,
			BatchID:         &bIDCopy,
			BatchNumber:     &bNumCopy,
			SKU:             prod.SKU,
			Type:            logType,
			Quantity:        take,
			PreviousStock:   prevProdStock,
			NewStock:        nextProdStock,
			UnitCost:        unitCost,
			TotalCost:       roundMoney(take * unitCost),
			BalanceCost:     unitCost,
			ReferenceID:     refID,
			ReferenceType:   refType,
			ReferenceNumber: refNumber,
			Reason:          reason,
			ReasonType:      reasonType,
			UserID:          userID,
			UserName:        userName,
			Notes:           notes,
			CreatedAt:       now,
			Undoable:        undoable,
		}

		if err := insertLogTx(tx, log); err != nil {
			return nil, err
		}
		logs = append(logs, log)
	}

	finalStock := roundStock(math.Max(0, prod.Quantity-baseQty))
	if err := tx.Table("products").Where("id = ?", prod.ID).Updates(map[string]any{
		"quantity":   finalStock,
		"updated_at": now,
	}).Error; err != nil {
		return nil, err
	}

	if s.auditService != nil {
		if err := s.auditService.RecordTx(ctx, tx, auditDomain.AuditEntry{
			Module:      "inventory",
			Action:      auditDomain.ActionAdjust,
			EntityType:  string(logType),
			EntityID:    prod.ID.String(),
			Description: fmt.Sprintf("Movimiento %s de %.3g %s en %s (%s)", logType, baseQty, prod.Unit, prod.Name, reason),
			Before:      map[string]any{"quantity": prod.Quantity},
			After:       map[string]any{"quantity": finalStock},
			Metadata:    map[string]any{"type": logType, "reason": reason},
		}); err != nil {
			return nil, err
		}
	}

	return logs, nil
}

func (s *inventoryService) RegisterOutbound(ctx context.Context, op domain.OutboundOperation, userID, userName string) ([]*domain.InventoryLog, error) {
	if !isValidPositiveFloat(op.Quantity) {
		return nil, domain.ErrInvalidStockQuantity
	}

	baseQty := roundStock(op.Quantity * resolveFactor(op.ConversionFactor))
	reason := strings.TrimSpace(op.Reason)
	if reason == "" {
		reason = "Salida de mercadería"
	}

	// Si el motivo es merma/vencimiento/daño/pérdida/uso clínico, clasificar correctamente como waste si viene como tal
	logType := domain.LogTypeOutbound
	refType := "manual"
	if op.ReasonType != nil {
		switch *op.ReasonType {
		case "expired", "damage", "loss", "clinical_use":
			logType = domain.LogTypeWaste
			refType = "waste"
		}
	}

	var logs []*domain.InventoryLog
	now := time.Now()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		logs, err = s.deductStockFEFO(
			ctx, tx, op.ProductID, op.BatchID, baseQty,
			logType, reason, op.ReasonType, op.Notes,
			op.SaleID, &refType, op.ReferenceNumber,
			userID, userName, true, now,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return logs, nil
}

func (s *inventoryService) RegisterWaste(ctx context.Context, op domain.WasteOperation, userID, userName string) ([]*domain.InventoryLog, error) {
	if !isValidPositiveFloat(op.Quantity) {
		return nil, domain.ErrInvalidStockQuantity
	}

	baseQty := roundStock(op.Quantity * resolveFactor(op.ConversionFactor))
	reasonType := strings.TrimSpace(op.ReasonType)
	if reasonType == "" {
		reasonType = "expired"
	}
	reason := strings.TrimSpace(op.Reason)
	if reason == "" {
		switch reasonType {
		case "expired":
			reason = "Baja por vencimiento de lote"
		case "damage":
			reason = "Baja por daño o rotura"
		case "clinical_use":
			reason = "Consumo de uso clínico interno"
		case "loss":
			reason = "Merma / pérdida de inventario"
		default:
			reason = "Baja / merma de inventario"
		}
	}
	refType := "waste"

	var logs []*domain.InventoryLog
	now := time.Now()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		logs, err = s.deductStockFEFO(
			ctx, tx, op.ProductID, op.BatchID, baseQty,
			domain.LogTypeWaste, reason, &reasonType, op.Notes,
			nil, &refType, nil,
			userID, userName, true, now,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return logs, nil
}

func (s *inventoryService) RegisterCustomerReturn(ctx context.Context, op domain.CustomerReturnOperation, userID, userName string) (*domain.InventoryLog, error) {
	if !isValidPositiveFloat(op.Quantity) {
		return nil, domain.ErrInvalidStockQuantity
	}

	baseQty := roundStock(op.Quantity * resolveFactor(op.ConversionFactor))
	var resultLog *domain.InventoryLog
	now := time.Now()

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prod, err := lockProduct(tx, op.ProductID)
		if err != nil {
			return err
		}

		oldStock := roundStock(prod.Quantity)
		newStock := roundStock(oldStock + baseQty)
		unitCost := roundCost(prod.Cost)

		var targetBatchID uuid.UUID
		var targetBatchNum string

		if op.BatchID != nil && *op.BatchID != uuid.Nil {
			var b txBatchRow
			if err := tx.Raw(
				"SELECT id, product_id, batch_number, expiration_date, quantity, cost, supplier_id, created_at FROM inventory_batches WHERE id = ? FOR UPDATE",
				*op.BatchID,
			).Scan(&b).Error; err != nil {
				return err
			}
			if b.ID == uuid.Nil {
				return domain.ErrBatchNotFound
			}
			if b.ProductID != prod.ID {
				return domain.ErrBatchProductMismatch
			}
			if err := tx.Table("inventory_batches").Where("id = ?", b.ID).Updates(map[string]any{
				"quantity":   roundStock(b.Quantity + baseQty),
				"updated_at": now,
			}).Error; err != nil {
				return err
			}
			targetBatchID = b.ID
			targetBatchNum = b.BatchNumber
		} else {
			targetBatchID = uuid.New()
			targetBatchNum = fmt.Sprintf("LOTE-DEV-%s", strings.ToUpper(targetBatchID.String()[:6]))
			if op.BatchNumber != nil && strings.TrimSpace(*op.BatchNumber) != "" {
				targetBatchNum = strings.TrimSpace(*op.BatchNumber)
			}
			costCopy := unitCost
			if err := tx.Create(&txBatchInsert{
				ID:             targetBatchID,
				ProductID:      prod.ID,
				BatchNumber:    targetBatchNum,
				ExpirationDate: op.ExpirationDate,
				Quantity:       baseQty,
				Cost:           &costCopy,
				SupplierID:     prod.SupplierID,
				Notes:          op.Notes,
				CreatedAt:      now,
				UpdatedAt:      now,
			}).Error; err != nil {
				return err
			}
		}

		if err := tx.Table("products").Where("id = ?", prod.ID).Updates(map[string]any{
			"quantity":   newStock,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}

		reason := strings.TrimSpace(op.Reason)
		if reason == "" {
			reason = "Devolución de cliente (reingreso en buen estado)"
		}
		reasonType := "return_from_customer"
		refType := "customer_return"

		log := &domain.InventoryLog{
			ID:              uuid.New(),
			ProductID:       prod.ID,
			ProductName:     prod.Name,
			Unit:            prod.Unit,
			BatchID:         &targetBatchID,
			BatchNumber:     &targetBatchNum,
			SKU:             prod.SKU,
			Type:            domain.LogTypeCustomerReturn,
			Quantity:        baseQty,
			PreviousStock:   oldStock,
			NewStock:        newStock,
			UnitCost:        unitCost,
			TotalCost:       roundMoney(baseQty * unitCost),
			BalanceCost:     unitCost,
			ReferenceID:     op.SaleID,
			ReferenceType:   &refType,
			ReferenceNumber: op.ReferenceNumber,
			Reason:          reason,
			ReasonType:      &reasonType,
			UserID:          userID,
			UserName:        userName,
			Notes:           op.Notes,
			CreatedAt:       now,
			Undoable:        true,
		}

		if err := insertLogTx(tx, log); err != nil {
			return err
		}

		if s.auditService != nil {
			if err := s.auditService.RecordTx(ctx, tx, auditDomain.AuditEntry{
				Module:      "inventory",
				Action:      auditDomain.ActionCreate,
				EntityType:  "customer_return",
				EntityID:    log.ID.String(),
				Description: fmt.Sprintf("Devolución de cliente: +%.3g %s de %s", baseQty, prod.Unit, prod.Name),
				Before:      map[string]any{"quantity": oldStock},
				After:       map[string]any{"quantity": newStock},
				Metadata:    map[string]any{"batch_number": targetBatchNum, "reason": reason},
			}); err != nil {
				return err
			}
		}

		resultLog = log
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resultLog, nil
}

func (s *inventoryService) RegisterSupplierReturn(ctx context.Context, op domain.SupplierReturnOperation, userID, userName string) ([]*domain.InventoryLog, error) {
	if !isValidPositiveFloat(op.Quantity) {
		return nil, domain.ErrInvalidStockQuantity
	}

	baseQty := roundStock(op.Quantity)
	formattedNotes := fmt.Sprintf("Resolución: %s.", op.ReturnType)
	if op.RefundAmount != nil && *op.RefundAmount > 0 {
		formattedNotes += fmt.Sprintf(" Monto esperado: %.2f.", *op.RefundAmount)
	}
	if op.Notes != nil && strings.TrimSpace(*op.Notes) != "" {
		formattedNotes += " Notas: " + strings.TrimSpace(*op.Notes)
	}

	reason := strings.TrimSpace(op.Reason)
	if reason == "" {
		reason = "Devolución a proveedor"
	}
	reasonType := op.ReasonType
	if reasonType == "" {
		reasonType = "defective"
	}
	refType := "supplier_return"

	var logs []*domain.InventoryLog
	now := time.Now()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		logs, err = s.deductStockFEFO(
			ctx, tx, op.ProductID, op.BatchID, baseQty,
			domain.LogTypeSupplierReturn, reason, &reasonType, &formattedNotes,
			&op.SupplierID, &refType, nil,
			userID, userName, true, now,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return logs, nil
}

func (s *inventoryService) UndoLog(ctx context.Context, logID uuid.UUID, userID, userName string) (*domain.InventoryLog, error) {
	var resultLog *domain.InventoryLog
	now := time.Now()

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var orig txLogInsert
		if err := tx.Raw("SELECT * FROM inventory_logs WHERE id = ? FOR UPDATE", logID).Scan(&orig).Error; err != nil {
			return err
		}
		if orig.ID == uuid.Nil {
			return domain.ErrLogNotFound
		}
		if !orig.Undoable {
			return domain.ErrLogNotUndoable
		}
		if orig.ReferenceType != nil && (*orig.ReferenceType == "purchase" || *orig.ReferenceType == "sale") {
			return domain.ErrDocumentLockedUndo
		}

		prod, err := lockProduct(tx, orig.ProductID)
		if err != nil {
			return err
		}

		var quantityChange float64
		switch domain.InventoryLogType(orig.Type) {
		case domain.LogTypeInbound, domain.LogTypeCustomerReturn:
			quantityChange = -math.Abs(orig.Quantity)
		case domain.LogTypeOutbound, domain.LogTypeSupplierReturn, domain.LogTypeWaste:
			quantityChange = math.Abs(orig.Quantity)
		case domain.LogTypeAdjustment:
			quantityChange = roundStock(orig.PreviousStock - orig.NewStock)
		default:
			return errors.New("tipo de movimiento no reversible")
		}

		if orig.BatchID != nil && *orig.BatchID != uuid.Nil {
			var b txBatchRow
			if err := tx.Raw(
				"SELECT id, product_id, batch_number, expiration_date, quantity, cost, supplier_id, created_at FROM inventory_batches WHERE id = ? FOR UPDATE",
				*orig.BatchID,
			).Scan(&b).Error; err == nil && b.ID != uuid.Nil {
				newBatchQty := roundStock(math.Max(0, b.Quantity+quantityChange))
				if err := tx.Table("inventory_batches").Where("id = ?", b.ID).Updates(map[string]any{
					"quantity":   newBatchQty,
					"updated_at": now,
				}).Error; err != nil {
					return err
				}
			}
		}

		oldStock := roundStock(prod.Quantity)
		newStock := roundStock(math.Max(0, oldStock+quantityChange))

		if err := tx.Table("products").Where("id = ?", prod.ID).Updates(map[string]any{
			"quantity":   newStock,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}

		if err := tx.Table("inventory_logs").Where("id = ?", orig.ID).Update("undoable", false).Error; err != nil {
			return err
		}

		actorID := userID
		if actorID == "" {
			actorID = orig.UserID
		}
		actorName := userName
		if actorName == "" {
			actorName = orig.UserName
		}
		refType := "undo"
		reasonType := "correction"

		undoLog := &domain.InventoryLog{
			ID:            uuid.New(),
			ProductID:     prod.ID,
			ProductName:   prod.Name,
			Unit:          prod.Unit,
			BatchID:       orig.BatchID,
			BatchNumber:   orig.BatchNumber,
			SKU:           prod.SKU,
			Type:          domain.LogTypeAdjustment,
			Quantity:      quantityChange,
			PreviousStock: oldStock,
			NewStock:      newStock,
			UnitCost:      roundCost(prod.Cost),
			TotalCost:     roundMoney(math.Abs(quantityChange) * prod.Cost),
			BalanceCost:   roundCost(prod.Cost),
			ReferenceID:   &orig.ID,
			ReferenceType: &refType,
			Reason:        fmt.Sprintf("Reversión: %s", orig.Reason),
			ReasonType:    &reasonType,
			UserID:        actorID,
			UserName:      actorName,
			CreatedAt:     now,
			Undoable:      false,
		}

		if err := insertLogTx(tx, undoLog); err != nil {
			return err
		}

		if s.auditService != nil {
			if err := s.auditService.RecordTx(ctx, tx, auditDomain.AuditEntry{
				Module:      "inventory",
				Action:      auditDomain.ActionAdjust,
				EntityType:  "inventory_undo",
				EntityID:    orig.ID.String(),
				Description: fmt.Sprintf("Reversión de movimiento Kardex en %s (%.3g → %.3g %s)", prod.Name, oldStock, newStock, prod.Unit),
				Before:      map[string]any{"quantity": oldStock},
				After:       map[string]any{"quantity": newStock},
			}); err != nil {
				return err
			}
		}

		resultLog = undoLog
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resultLog, nil
}
