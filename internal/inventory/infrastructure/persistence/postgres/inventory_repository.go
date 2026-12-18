package postgres

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"api-go/internal/inventory/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type inventoryBatchModel struct {
	ID             uuid.UUID  `gorm:"type:uuid;primaryKey"`
	ProductID      uuid.UUID  `gorm:"type:uuid;not null;index"`
	BatchNumber    string     `gorm:"type:varchar(100);not null"`
	ExpirationDate *time.Time `gorm:"type:date;index"`
	Quantity       float64    `gorm:"type:decimal(12,3);not null"`
	Cost           *float64   `gorm:"type:decimal(12,4)"`
	SupplierID     *uuid.UUID `gorm:"type:uuid;index"`
	Notes          *string    `gorm:"type:text"`
	CreatedAt      time.Time  `gorm:"not null"`
	UpdatedAt      time.Time  `gorm:"not null"`
}

func (inventoryBatchModel) TableName() string {
	return "inventory_batches"
}

type inventoryLogModel struct {
	ID              uuid.UUID  `gorm:"type:uuid;primaryKey"`
	ProductID       uuid.UUID  `gorm:"type:uuid;not null;index"`
	ProductName     string     `gorm:"type:varchar(255);not null"`
	Unit            string     `gorm:"type:varchar(50);not null;default:''"`
	VariantID       *uuid.UUID `gorm:"type:uuid"`
	VariantName     *string    `gorm:"type:varchar(255)"`
	BatchID         *uuid.UUID `gorm:"type:uuid;index"`
	BatchNumber     *string    `gorm:"type:varchar(100)"`
	SKU             string     `gorm:"type:varchar(100);not null"`
	Type            string     `gorm:"type:varchar(50);not null;index"`
	Quantity        float64    `gorm:"type:decimal(12,3);not null"`
	PreviousStock   float64    `gorm:"type:decimal(12,3);not null"`
	NewStock        float64    `gorm:"type:decimal(12,3);not null"`
	UnitCost        float64    `gorm:"type:decimal(12,4);not null;default:0"`
	TotalCost       float64    `gorm:"type:decimal(12,2);not null;default:0"`
	BalanceCost     float64    `gorm:"type:decimal(12,4);not null;default:0"`
	ReferenceID     *uuid.UUID `gorm:"type:uuid;index"`
	ReferenceType   *string    `gorm:"type:varchar(50)"`
	ReferenceNumber *string    `gorm:"type:varchar(100)"`
	Reason          string     `gorm:"type:text;not null"`
	ReasonType      *string    `gorm:"type:varchar(100)"`
	UserID          string     `gorm:"type:varchar(100);not null"`
	UserName        string     `gorm:"type:varchar(255);not null"`
	Notes           *string    `gorm:"type:text"`
	CreatedAt       time.Time  `gorm:"not null;index"`
	Undoable        bool       `gorm:"not null;default:true"`
}

func (inventoryLogModel) TableName() string {
	return "inventory_logs"
}

type stockAdjustmentModel struct {
	ID          uuid.UUID  `gorm:"type:uuid;primaryKey"`
	ProductID   uuid.UUID  `gorm:"type:uuid;not null;index"`
	ProductName string     `gorm:"type:varchar(255);not null"`
	BatchID     *uuid.UUID `gorm:"type:uuid"`
	BatchNumber *string    `gorm:"type:varchar(100)"`
	SKU         string     `gorm:"type:varchar(100);not null"`
	OldStock    float64    `gorm:"type:decimal(12,3);not null"`
	NewStock    float64    `gorm:"type:decimal(12,3);not null"`
	Reason      string     `gorm:"type:text;not null"`
	UserID      string     `gorm:"type:varchar(100);not null"`
	UserName    string     `gorm:"type:varchar(255);not null"`
	CreatedAt   time.Time  `gorm:"not null"`
}

func (stockAdjustmentModel) TableName() string {
	return "stock_adjustments"
}

type inventoryRepository struct {
	db *gorm.DB
}

func NewInventoryRepository(db *gorm.DB) domain.InventoryRepository {
	return &inventoryRepository{db: db}
}

func AutoMigrate(db *gorm.DB) error {
	if err := db.AutoMigrate(
		&inventoryBatchModel{},
		&inventoryLogModel{},
		&stockAdjustmentModel{},
	); err != nil {
		return err
	}

	// Migración segura e idempotente de columnas enteras legadas hacia DECIMAL(12,3) / DECIMAL(12,4)
	alterStatements := []string{
		`ALTER TABLE inventory_batches ALTER COLUMN quantity TYPE DECIMAL(12,3) USING quantity::DECIMAL(12,3)`,
		`ALTER TABLE inventory_batches ALTER COLUMN cost TYPE DECIMAL(12,4) USING cost::DECIMAL(12,4)`,
		`ALTER TABLE inventory_logs ALTER COLUMN quantity TYPE DECIMAL(12,3) USING quantity::DECIMAL(12,3)`,
		`ALTER TABLE inventory_logs ALTER COLUMN previous_stock TYPE DECIMAL(12,3) USING previous_stock::DECIMAL(12,3)`,
		`ALTER TABLE inventory_logs ALTER COLUMN new_stock TYPE DECIMAL(12,3) USING new_stock::DECIMAL(12,3)`,
		`ALTER TABLE stock_adjustments ALTER COLUMN old_stock TYPE DECIMAL(12,3) USING old_stock::DECIMAL(12,3)`,
		`ALTER TABLE stock_adjustments ALTER COLUMN new_stock TYPE DECIMAL(12,3) USING new_stock::DECIMAL(12,3)`,
	}

	for _, stmt := range alterStatements {
		if err := db.Exec(stmt).Error; err != nil {
			// Ignoramos si no es PostgreSQL o ya cumple el tipo sin fallar el arranque solo por casting redundante
			if !strings.Contains(strings.ToLower(err.Error()), "cannot") {
				return err
			}
		}
	}

	// Unificación de fuente única de verdad: copiar lotes existentes de product_batches si aún no existen en inventory_batches
	db.Exec(`
		DO $$
		BEGIN
			IF EXISTS (
				SELECT 1 FROM information_schema.tables
				WHERE table_schema = 'public' AND table_name = 'product_batches'
			) THEN
				INSERT INTO inventory_batches (id, product_id, batch_number, expiration_date, quantity, cost, supplier_id, created_at, updated_at)
				SELECT pb.id, pb.product_id, pb.batch_number, pb.expiration_date, pb.quantity::DECIMAL(12,3), p.cost::DECIMAL(12,4), pb.supplier_id, NOW(), NOW()
				FROM product_batches pb
				JOIN products p ON p.id = pb.product_id
				WHERE NOT EXISTS (
					SELECT 1 FROM inventory_batches ib WHERE ib.id = pb.id
				);
			END IF;
		END $$;
	`)

	// Rellenar unidad en logs antiguos que no la tenían
	db.Exec(`
		UPDATE inventory_logs l
		SET unit = COALESCE(p.unit, '')
		FROM products p
		WHERE l.product_id = p.id AND (l.unit IS NULL OR l.unit = '')
	`)

	return nil
}

func computeExpiryInfo(exp *time.Time, now time.Time) (*int, domain.ExpiryStatus) {
	if exp == nil {
		return nil, domain.ExpiryStatusNoExpiry
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	expDay := time.Date(exp.Year(), exp.Month(), exp.Day(), 0, 0, 0, 0, now.Location())
	days := int(math.Round(expDay.Sub(today).Hours() / 24))

	switch {
	case days < 0:
		return &days, domain.ExpiryStatusExpired
	case days <= 15:
		return &days, domain.ExpiryStatusCritical
	case days <= 60:
		return &days, domain.ExpiryStatusWarning
	default:
		return &days, domain.ExpiryStatusOK
	}
}

type enrichedBatchRow struct {
	inventoryBatchModel
	ProductName     string
	ProductSKU      string
	ProductUnit     string
	ProductCategory string
	ProductCost     float64
	SupplierName    *string
}

func mapEnrichedBatch(row *enrichedBatchRow, now time.Time) *domain.InventoryBatch {
	days, status := computeExpiryInfo(row.ExpirationDate, now)
	unitCost := row.ProductCost
	if row.Cost != nil && *row.Cost > 0 {
		unitCost = *row.Cost
	}
	totalVal := math.Round(row.Quantity*unitCost*100) / 100

	costCopy := unitCost
	return &domain.InventoryBatch{
		ID:              row.ID,
		ProductID:       row.ProductID,
		ProductName:     row.ProductName,
		ProductSKU:      row.ProductSKU,
		ProductUnit:     row.ProductUnit,
		ProductCategory: row.ProductCategory,
		BatchNumber:     row.BatchNumber,
		ExpirationDate:  row.ExpirationDate,
		DaysUntilExpiry: days,
		ExpiryStatus:    status,
		Quantity:        row.Quantity,
		Cost:            &costCopy,
		TotalValue:      totalVal,
		SupplierID:      row.SupplierID,
		SupplierName:    row.SupplierName,
		Notes:           row.Notes,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
}

func (r *inventoryRepository) GetBatchesByProductID(ctx context.Context, productID uuid.UUID) ([]*domain.InventoryBatch, error) {
	return r.GetBatchesFiltered(ctx, &domain.BatchFilters{ProductID: &productID})
}

func (r *inventoryRepository) GetAllBatches(ctx context.Context) ([]*domain.InventoryBatch, error) {
	return r.GetBatchesFiltered(ctx, nil)
}

func (r *inventoryRepository) GetBatchesFiltered(ctx context.Context, filters *domain.BatchFilters) ([]*domain.InventoryBatch, error) {
	var rows []enrichedBatchRow

	query := r.db.WithContext(ctx).
		Table("inventory_batches").
		Select(`inventory_batches.*,
			products.name AS product_name,
			products.sku AS product_sku,
			products.unit AS product_unit,
			products.category AS product_category,
			products.cost AS product_cost,
			suppliers.name AS supplier_name`).
		Joins("JOIN products ON products.id = inventory_batches.product_id").
		Joins("LEFT JOIN suppliers ON suppliers.id = COALESCE(inventory_batches.supplier_id, products.supplier_id)")

	if filters != nil {
		if filters.ProductID != nil && *filters.ProductID != uuid.Nil {
			query = query.Where("inventory_batches.product_id = ?", *filters.ProductID)
		}
		if filters.SupplierID != nil && *filters.SupplierID != uuid.Nil {
			query = query.Where("COALESCE(inventory_batches.supplier_id, products.supplier_id) = ?", *filters.SupplierID)
		}
		if filters.OnlyWithStock {
			query = query.Where("inventory_batches.quantity > 0")
		}
		if filters.Search != "" {
			search := "%" + strings.ToLower(strings.TrimSpace(filters.Search)) + "%"
			query = query.Where(
				"LOWER(products.name) LIKE ? OR LOWER(products.sku) LIKE ? OR LOWER(inventory_batches.batch_number) LIKE ? OR LOWER(COALESCE(suppliers.name, '')) LIKE ?",
				search, search, search, search,
			)
		}
	}

	err := query.
		Order("inventory_batches.expiration_date ASC NULLS LAST, inventory_batches.created_at DESC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}

	now := time.Now()
	batches := make([]*domain.InventoryBatch, 0, len(rows))
	for i := range rows {
		b := mapEnrichedBatch(&rows[i], now)
		if filters != nil && filters.Status != nil && *filters.Status != "" && b.ExpiryStatus != *filters.Status {
			continue
		}
		batches = append(batches, b)
	}
	return batches, nil
}

func (r *inventoryRepository) GetBatchByID(ctx context.Context, id uuid.UUID) (*domain.InventoryBatch, error) {
	var model inventoryBatchModel
	err := r.db.WithContext(ctx).First(&model, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrBatchNotFound
		}
		return nil, err
	}
	return toBatchDomain(&model), nil
}

func (r *inventoryRepository) CreateBatch(ctx context.Context, batch *domain.InventoryBatch) error {
	model := toBatchModel(batch)
	return r.db.WithContext(ctx).Create(&model).Error
}

func (r *inventoryRepository) UpdateBatchQuantity(ctx context.Context, id uuid.UUID, quantity float64) error {
	return r.db.WithContext(ctx).Model(&inventoryBatchModel{}).Where("id = ?", id).Updates(map[string]interface{}{
		"quantity":   quantity,
		"updated_at": time.Now(),
	}).Error
}

func (r *inventoryRepository) GetAvailableBatchesForProduct(ctx context.Context, productID uuid.UUID) ([]*domain.InventoryBatch, error) {
	var models []inventoryBatchModel
	err := r.db.WithContext(ctx).
		Where("product_id = ? AND quantity > 0", productID).
		Order("expiration_date ASC NULLS LAST, created_at ASC").
		Find(&models).Error
	if err != nil {
		return nil, err
	}
	batches := make([]*domain.InventoryBatch, 0, len(models))
	for i := range models {
		batches = append(batches, toBatchDomain(&models[i]))
	}
	return batches, nil
}

func (r *inventoryRepository) CreateLog(ctx context.Context, log *domain.InventoryLog) error {
	model := toLogModel(log)
	return r.db.WithContext(ctx).Create(&model).Error
}

func (r *inventoryRepository) GetLogByID(ctx context.Context, id uuid.UUID) (*domain.InventoryLog, error) {
	var model inventoryLogModel
	err := r.db.WithContext(ctx).First(&model, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrLogNotFound
		}
		return nil, err
	}
	return toLogDomain(&model), nil
}

func (r *inventoryRepository) UpdateLogUndoable(ctx context.Context, id uuid.UUID, undoable bool) error {
	return r.db.WithContext(ctx).Model(&inventoryLogModel{}).Where("id = ?", id).Update("undoable", undoable).Error
}

func sanitizeLogSortBy(sortBy string) string {
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "createdat", "created_at":
		return "created_at"
	case "quantity":
		return "quantity"
	case "productname", "product_name":
		return "product_name"
	case "totalcost", "total_cost":
		return "total_cost"
	case "type":
		return "type"
	default:
		return "created_at"
	}
}

func (r *inventoryRepository) GetLogs(ctx context.Context, filters *domain.InventoryFilters) (*domain.PaginatedLogsResult, error) {
	var models []inventoryLogModel
	var total int64

	query := r.db.WithContext(ctx).Model(&inventoryLogModel{})

	if filters != nil {
		if filters.Type != nil && *filters.Type != "" {
			query = query.Where("type = ?", *filters.Type)
		}
		if filters.ProductID != nil && *filters.ProductID != uuid.Nil {
			query = query.Where("product_id = ?", *filters.ProductID)
		}
		if filters.BatchID != nil && *filters.BatchID != uuid.Nil {
			query = query.Where("batch_id = ?", *filters.BatchID)
		}
		if filters.UserID != nil && *filters.UserID != "" {
			query = query.Where("user_id = ?", *filters.UserID)
		}
		if filters.ReasonType != nil && *filters.ReasonType != "" {
			query = query.Where("reason_type = ?", *filters.ReasonType)
		}
		if filters.StartDate != nil {
			query = query.Where("created_at >= ?", *filters.StartDate)
		}
		if filters.EndDate != nil {
			query = query.Where("created_at <= ?", *filters.EndDate)
		}
		if filters.Search != "" {
			search := "%" + strings.ToLower(strings.TrimSpace(filters.Search)) + "%"
			query = query.Where(
				"LOWER(product_name) LIKE ? OR LOWER(sku) LIKE ? OR LOWER(user_name) LIKE ? OR LOWER(COALESCE(batch_number, '')) LIKE ? OR LOWER(COALESCE(reference_number, '')) LIKE ? OR LOWER(reason) LIKE ?",
				search, search, search, search, search, search,
			)
		}
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}

	page := 1
	limit := 25
	if filters != nil {
		if filters.Page > 0 {
			page = filters.Page
		}
		if filters.Limit > 0 {
			limit = filters.Limit
			if limit > 500 {
				limit = 500
			}
		}
	}

	sortBy := "created_at"
	sortOrder := "DESC"
	if filters != nil {
		if filters.SortBy != "" {
			sortBy = sanitizeLogSortBy(filters.SortBy)
		}
		if strings.ToUpper(filters.SortOrder) == "ASC" {
			sortOrder = "ASC"
		}
	}

	offset := (page - 1) * limit
	err := query.Order(sortBy + " " + sortOrder).Offset(offset).Limit(limit).Find(&models).Error
	if err != nil {
		return nil, err
	}

	logs := make([]*domain.InventoryLog, 0, len(models))
	for i := range models {
		logs = append(logs, toLogDomain(&models[i]))
	}

	totalPages := int(math.Ceil(float64(total) / float64(limit)))
	if totalPages == 0 && total > 0 {
		totalPages = 1
	}

	return &domain.PaginatedLogsResult{
		Data:       logs,
		Total:      total,
		Page:       page,
		Limit:      limit,
		TotalPages: totalPages,
	}, nil
}

func (r *inventoryRepository) GetProductKardex(ctx context.Context, productID uuid.UUID, filters *domain.InventoryFilters) (*domain.ProductKardexResult, error) {
	type prodRow struct {
		ID          uuid.UUID
		Name        string
		SKU         string
		Category    string
		Unit        string
		Quantity    float64
		MinQuantity float64
		Cost        float64
		Price       float64
	}

	var p prodRow
	if err := r.db.WithContext(ctx).Table("products").
		Select("id, name, sku, category, unit, quantity, min_quantity, cost, price").
		Where("id = ?", productID).
		First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrProductNotFound
		}
		return nil, err
	}

	var activeBatchesCount int64
	r.db.WithContext(ctx).Model(&inventoryBatchModel{}).
		Where("product_id = ? AND quantity > 0", productID).
		Count(&activeBatchesCount)

	var totalInbound, totalOutbound, totalWaste float64
	r.db.WithContext(ctx).Model(&inventoryLogModel{}).
		Where("product_id = ? AND type IN ?", productID, []string{string(domain.LogTypeInbound), string(domain.LogTypeCustomerReturn)}).
		Select("COALESCE(SUM(ABS(quantity)), 0)").Scan(&totalInbound)

	r.db.WithContext(ctx).Model(&inventoryLogModel{}).
		Where("product_id = ? AND type IN ?", productID, []string{string(domain.LogTypeOutbound), string(domain.LogTypeSupplierReturn)}).
		Select("COALESCE(SUM(ABS(quantity)), 0)").Scan(&totalOutbound)

	r.db.WithContext(ctx).Model(&inventoryLogModel{}).
		Where("product_id = ? AND type = ?", productID, string(domain.LogTypeWaste)).
		Select("COALESCE(SUM(ABS(quantity)), 0)").Scan(&totalWaste)

	f := &domain.InventoryFilters{
		ProductID: &productID,
		Page:      1,
		Limit:     50,
		SortBy:    "created_at",
		SortOrder: "DESC",
	}
	if filters != nil {
		f.Type = filters.Type
		f.StartDate = filters.StartDate
		f.EndDate = filters.EndDate
		f.Search = filters.Search
		if filters.Page > 0 {
			f.Page = filters.Page
		}
		if filters.Limit > 0 {
			f.Limit = filters.Limit
		}
		if filters.SortOrder != "" {
			f.SortOrder = filters.SortOrder
		}
	}

	paginated, err := r.GetLogs(ctx, f)
	if err != nil {
		return nil, err
	}

	summary := domain.ProductKardexSummary{
		ProductID:          p.ID,
		ProductName:        p.Name,
		SKU:                p.SKU,
		Category:           p.Category,
		Unit:               p.Unit,
		CurrentStock:       p.Quantity,
		MinStock:           p.MinQuantity,
		CurrentCost:        p.Cost,
		SalePrice:          p.Price,
		TotalValue:         math.Round(p.Quantity*p.Cost*100) / 100,
		ActiveBatchesCount: activeBatchesCount,
		TotalInboundQty:    math.Round(totalInbound*1000) / 1000,
		TotalOutboundQty:   math.Round(totalOutbound*1000) / 1000,
		TotalWasteQty:      math.Round(totalWaste*1000) / 1000,
	}

	return &domain.ProductKardexResult{
		Summary:    summary,
		Data:       paginated.Data,
		Total:      paginated.Total,
		Page:       paginated.Page,
		Limit:      paginated.Limit,
		TotalPages: paginated.TotalPages,
	}, nil
}

func (r *inventoryRepository) CreateStockAdjustment(ctx context.Context, adj *domain.StockAdjustment) error {
	model := toStockAdjustmentModel(adj)
	return r.db.WithContext(ctx).Create(&model).Error
}

func (r *inventoryRepository) GetCriticalStock(ctx context.Context, minStock float64) ([]*domain.CriticalStockItem, error) {
	type resultStruct struct {
		ID           uuid.UUID
		Name         string
		SKU          string
		Unit         string
		Cost         float64
		Price        float64
		Quantity     float64
		MinQuantity  float64
		MaxQuantity  *float64
		Category     string
		SupplierID   *uuid.UUID
		SupplierName *string
	}

	var results []resultStruct
	query := r.db.WithContext(ctx).Table("products").
		Select(`products.id, products.name, products.sku, products.unit, products.cost, products.price,
			products.quantity, products.min_quantity, products.max_quantity, products.category,
			products.supplier_id, suppliers.name AS supplier_name`).
		Joins("LEFT JOIN suppliers ON suppliers.id = products.supplier_id").
		Where("COALESCE(products.status, 'active') != 'inactive'")

	if minStock > 0 {
		query = query.Where("products.quantity <= products.min_quantity OR products.quantity <= ?", minStock)
	} else {
		query = query.Where("products.quantity <= products.min_quantity")
	}

	if err := query.Order("products.quantity ASC, products.name ASC").Find(&results).Error; err != nil {
		return nil, err
	}

	// Consumo promedio diario (últimos 30 días basado en salidas de Kardex)
	since30 := time.Now().AddDate(0, 0, -30)
	type usageRow struct {
		ProductID uuid.UUID
		TotalOut  float64
	}
	var usageRows []usageRow
	r.db.WithContext(ctx).Model(&inventoryLogModel{}).
		Select("product_id, COALESCE(SUM(ABS(quantity)), 0) AS total_out").
		Where("type IN ? AND created_at >= ?", []string{string(domain.LogTypeOutbound), string(domain.LogTypeWaste)}, since30).
		Group("product_id").
		Scan(&usageRows)

	usageMap := make(map[uuid.UUID]float64, len(usageRows))
	for _, u := range usageRows {
		usageMap[u.ProductID] = u.TotalOut / 30.0
	}

	items := make([]*domain.CriticalStockItem, 0, len(results))
	for _, res := range results {
		catName := res.Category
		avgDaily := math.Round(usageMap[res.ID]*1000) / 1000

		var daysOut *int
		if avgDaily > 0 {
			d := int(math.Floor(res.Quantity / avgDaily))
			daysOut = &d
		} else if res.Quantity <= 0 {
			d := 0
			daysOut = &d
		}

		// Cálculo inteligente de cantidad sugerida para reposición (30 días de cobertura o doble del mínimo o maxQuantity)
		targetStock := math.Max(res.MinQuantity*2, 10)
		if res.MaxQuantity != nil && *res.MaxQuantity > res.MinQuantity {
			targetStock = *res.MaxQuantity
		}
		if avgDaily > 0 {
			demand30 := avgDaily * 30.0
			if demand30 > targetStock {
				targetStock = demand30
			}
		}
		suggested := math.Ceil(targetStock - res.Quantity)
		if suggested < 1 {
			suggested = 1
		}

		items = append(items, &domain.CriticalStockItem{
			ProductID:         res.ID,
			ProductName:       res.Name,
			SKU:               res.SKU,
			Unit:              res.Unit,
			Cost:              res.Cost,
			Price:             res.Price,
			CurrentStock:      res.Quantity,
			MinStock:          res.MinQuantity,
			MaxStock:          res.MaxQuantity,
			CategoryName:      &catName,
			SupplierID:        res.SupplierID,
			SupplierName:      res.SupplierName,
			AvgDailyUsage:     avgDaily,
			EstimatedDaysOut:  daysOut,
			SuggestedOrderQty: suggested,
		})
	}

	return items, nil
}

func (r *inventoryRepository) GetMetrics(ctx context.Context) (*domain.InventoryMetrics, error) {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	in15Days := today.AddDate(0, 0, 15)
	in60Days := today.AddDate(0, 0, 60)
	startOfMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())

	var totalProducts int64
	r.db.WithContext(ctx).Table("products").Count(&totalProducts)

	var outOfStock int64
	r.db.WithContext(ctx).Table("products").Where("quantity <= 0").Count(&outOfStock)

	var criticalItems int64
	r.db.WithContext(ctx).Table("products").Where("quantity > 0 AND quantity <= min_quantity").Count(&criticalItems)

	var totalValue float64
	r.db.WithContext(ctx).Table("products").Select("COALESCE(SUM(cost * quantity), 0)").Scan(&totalValue)

	var potentialRetailValue float64
	r.db.WithContext(ctx).Table("products").Select("COALESCE(SUM(price * quantity), 0)").Scan(&potentialRetailValue)

	var activeBatches int64
	r.db.WithContext(ctx).Model(&inventoryBatchModel{}).Where("quantity > 0").Count(&activeBatches)

	var expiredBatches int64
	r.db.WithContext(ctx).Model(&inventoryBatchModel{}).
		Where("quantity > 0 AND expiration_date IS NOT NULL AND expiration_date < ?", today).
		Count(&expiredBatches)

	var expiringSoonBatches int64
	r.db.WithContext(ctx).Model(&inventoryBatchModel{}).
		Where("quantity > 0 AND expiration_date IS NOT NULL AND expiration_date >= ? AND expiration_date <= ?", today, in15Days).
		Count(&expiringSoonBatches)

	var expiringWarningCount int64
	r.db.WithContext(ctx).Model(&inventoryBatchModel{}).
		Where("quantity > 0 AND expiration_date IS NOT NULL AND expiration_date > ? AND expiration_date <= ?", in15Days, in60Days).
		Count(&expiringWarningCount)

	var expiringValueAtRisk float64
	r.db.WithContext(ctx).Table("inventory_batches").
		Joins("JOIN products ON products.id = inventory_batches.product_id").
		Where("inventory_batches.quantity > 0 AND inventory_batches.expiration_date IS NOT NULL AND inventory_batches.expiration_date <= ?", in15Days).
		Select("COALESCE(SUM(inventory_batches.quantity * COALESCE(NULLIF(inventory_batches.cost, 0), products.cost)), 0)").
		Scan(&expiringValueAtRisk)

	var inboundThisMonth float64
	r.db.WithContext(ctx).Model(&inventoryLogModel{}).
		Where("type IN ? AND created_at >= ?", []string{string(domain.LogTypeInbound), string(domain.LogTypeCustomerReturn)}, startOfMonth).
		Select("COALESCE(SUM(ABS(quantity)), 0)").Scan(&inboundThisMonth)

	var outboundThisMonth float64
	r.db.WithContext(ctx).Model(&inventoryLogModel{}).
		Where("type IN ? AND created_at >= ?", []string{string(domain.LogTypeOutbound), string(domain.LogTypeSupplierReturn)}, startOfMonth).
		Select("COALESCE(SUM(ABS(quantity)), 0)").Scan(&outboundThisMonth)

	var wasteThisMonth float64
	var wasteValueThisMonth float64
	r.db.WithContext(ctx).Model(&inventoryLogModel{}).
		Where("type = ? AND created_at >= ?", domain.LogTypeWaste, startOfMonth).
		Select("COALESCE(SUM(ABS(quantity)), 0)").Scan(&wasteThisMonth)
	r.db.WithContext(ctx).Model(&inventoryLogModel{}).
		Where("type = ? AND created_at >= ?", domain.LogTypeWaste, startOfMonth).
		Select("COALESCE(SUM(ABS(total_cost)), 0)").Scan(&wasteValueThisMonth)

	var adjustmentsThisMonth int64
	r.db.WithContext(ctx).Model(&inventoryLogModel{}).
		Where("type = ? AND created_at >= ?", domain.LogTypeAdjustment, startOfMonth).
		Count(&adjustmentsThisMonth)

	return &domain.InventoryMetrics{
		TotalValue:           math.Round(totalValue*100) / 100,
		PotentialRetailValue: math.Round(potentialRetailValue*100) / 100,
		TotalProducts:        totalProducts,
		ActiveBatches:        activeBatches,
		CriticalItems:        criticalItems,
		OutOfStock:           outOfStock,
		ExpiredBatches:       expiredBatches,
		ExpiringSoonBatches:  expiringSoonBatches,
		ExpiringWarningCount: expiringWarningCount,
		ExpiringValueAtRisk:  math.Round(expiringValueAtRisk*100) / 100,
		InboundThisMonth:     math.Round(inboundThisMonth*1000) / 1000,
		OutboundThisMonth:    math.Round(outboundThisMonth*1000) / 1000,
		WasteThisMonth:       math.Round(wasteThisMonth*1000) / 1000,
		WasteValueThisMonth:  math.Round(wasteValueThisMonth*100) / 100,
		AdjustmentsThisMonth: adjustmentsThisMonth,
	}, nil
}

func (r *inventoryRepository) GetAnalytics(ctx context.Context, periodDays int) (*domain.InventoryAnalytics, error) {
	if periodDays <= 0 {
		periodDays = 30
	}
	if periodDays > 365 {
		periodDays = 365
	}

	now := time.Now()
	since := now.AddDate(0, 0, -periodDays)

	// 1. Obtener todos los productos activos
	type prodInfo struct {
		ID        uuid.UUID
		Name      string
		SKU       string
		Category  string
		Unit      string
		Quantity  float64
		Cost      float64
		Price     float64
		UpdatedAt time.Time
	}
	var products []prodInfo
	if err := r.db.WithContext(ctx).Table("products").
		Select("id, name, sku, category, unit, quantity, cost, price, updated_at").
		Find(&products).Error; err != nil {
		return nil, err
	}

	// 2. Ventas por producto en el período (desde sale_items + sales)
	type salesAgg struct {
		ProductID uuid.UUID
		UnitsSold float64
		Revenue   float64
	}
	var salesRows []salesAgg
	if r.db.Migrator().HasTable("sale_items") && r.db.Migrator().HasTable("sales") {
		r.db.WithContext(ctx).Table("sale_items").
			Joins("JOIN sales ON sales.id = sale_items.sale_id").
			Where("sales.created_at >= ?", since).
			Select("sale_items.product_id, COALESCE(SUM(sale_items.base_quantity), 0) AS units_sold, COALESCE(SUM(sale_items.subtotal), 0) AS revenue").
			Group("sale_items.product_id").
			Scan(&salesRows)
	}

	salesMap := make(map[uuid.UUID]salesAgg, len(salesRows))
	for _, s := range salesRows {
		salesMap[s.ProductID] = s
	}

	// Último movimiento por producto (para detectar días inactivos en stock muerto)
	type lastMoveRow struct {
		ProductID   uuid.UUID
		LastMovedAt time.Time
	}
	var lastMoves []lastMoveRow
	r.db.WithContext(ctx).Model(&inventoryLogModel{}).
		Select("product_id, MAX(created_at) AS last_moved_at").
		Group("product_id").
		Scan(&lastMoves)

	lastMoveMap := make(map[uuid.UUID]time.Time, len(lastMoves))
	for _, m := range lastMoves {
		lastMoveMap[m.ProductID] = m.LastMovedAt
	}

	// 3. Construir ABC + Stock Muerto + Valorización por Categoría
	var totalInventoryCost float64
	var totalRevenue float64
	var deadStockValue float64

	catMap := make(map[string]*domain.CategoryValuation)
	abcList := make([]domain.ABCItem, 0)
	deadList := make([]domain.DeadStockItem, 0)

	for _, p := range products {
		cat := strings.TrimSpace(p.Category)
		if cat == "" {
			cat = "Sin Categoría"
		}

		stockVal := math.Round(p.Quantity*p.Cost*100) / 100
		retailVal := math.Round(p.Quantity*p.Price*100) / 100
		totalInventoryCost += stockVal

		cv, ok := catMap[cat]
		if !ok {
			cv = &domain.CategoryValuation{Category: cat}
			catMap[cat] = cv
		}
		cv.ProductCount++
		cv.TotalUnits += p.Quantity
		cv.TotalCostValue += stockVal
		cv.PotentialValue += retailVal

		s, hasSales := salesMap[p.ID]
		if hasSales && (s.Revenue > 0 || s.UnitsSold > 0) {
			totalRevenue += s.Revenue
			avgDaily := s.UnitsSold / float64(periodDays)
			var daysOut *int
			if avgDaily > 0 {
				d := int(math.Floor(p.Quantity / avgDaily))
				daysOut = &d
			}
			turnover := 0.0
			if p.Quantity > 0 {
				turnover = math.Round((s.UnitsSold/p.Quantity)*100) / 100
			} else if s.UnitsSold > 0 {
				turnover = math.Round(s.UnitsSold*100) / 100
			}

			abcList = append(abcList, domain.ABCItem{
				ProductID:        p.ID,
				ProductName:      p.Name,
				SKU:              p.SKU,
				Category:         cat,
				Unit:             p.Unit,
				CurrentStock:     p.Quantity,
				CurrentCost:      p.Cost,
				StockValue:       stockVal,
				UnitsSold:        math.Round(s.UnitsSold*1000) / 1000,
				Revenue:          math.Round(s.Revenue*100) / 100,
				TurnoverRate:     turnover,
				EstimatedDaysOut: daysOut,
			})
		} else if p.Quantity > 0 {
			var lastAt *time.Time
			daysIdle := periodDays
			if t, exists := lastMoveMap[p.ID]; exists {
				tCopy := t
				lastAt = &tCopy
				daysIdle = int(math.Floor(now.Sub(t).Hours() / 24))
			} else {
				daysIdle = int(math.Floor(now.Sub(p.UpdatedAt).Hours() / 24))
			}
			if daysIdle < 0 {
				daysIdle = 0
			}
			deadStockValue += stockVal
			deadList = append(deadList, domain.DeadStockItem{
				ProductID:    p.ID,
				ProductName:  p.Name,
				SKU:          p.SKU,
				Category:     cat,
				Unit:         p.Unit,
				CurrentStock: p.Quantity,
				CurrentCost:  p.Cost,
				TiedUpValue:  stockVal,
				LastMovedAt:  lastAt,
				DaysIdle:     daysIdle,
			})
		}
	}

	// Ordenar ABC por Revenue DESC y asignar Clase A (<=80%), B (<=95%), C (>95%)
	sort.Slice(abcList, func(i, j int) bool {
		if abcList[i].Revenue == abcList[j].Revenue {
			return abcList[i].UnitsSold > abcList[j].UnitsSold
		}
		return abcList[i].Revenue > abcList[j].Revenue
	})

	var classA, classB, classC int
	cumShare := 0.0
	for i := range abcList {
		share := 0.0
		if totalRevenue > 0 {
			share = (abcList[i].Revenue / totalRevenue) * 100.0
		}
		prevCum := cumShare
		cumShare += share
		abcList[i].RevenueShare = math.Round(share*100) / 100
		abcList[i].CumulativeShare = math.Round(math.Min(cumShare, 100.0)*100) / 100

		switch {
		case prevCum < 80.0 || i == 0:
			abcList[i].ABCClass = "A"
			classA++
		case prevCum < 95.0:
			abcList[i].ABCClass = "B"
			classB++
		default:
			abcList[i].ABCClass = "C"
			classC++
		}
	}

	// Ordenar Stock Muerto por capital inmovilizado DESC
	sort.Slice(deadList, func(i, j int) bool {
		return deadList[i].TiedUpValue > deadList[j].TiedUpValue
	})

	// Valorización por categoría ordenada por TotalCostValue DESC
	catList := make([]domain.CategoryValuation, 0, len(catMap))
	for _, cv := range catMap {
		cv.TotalUnits = math.Round(cv.TotalUnits*1000) / 1000
		cv.TotalCostValue = math.Round(cv.TotalCostValue*100) / 100
		cv.PotentialValue = math.Round(cv.PotentialValue*100) / 100
		cv.EstimatedMargin = math.Round((cv.PotentialValue-cv.TotalCostValue)*100) / 100
		if totalInventoryCost > 0 {
			cv.ValueShare = math.Round((cv.TotalCostValue/totalInventoryCost)*10000) / 100
		}
		catList = append(catList, *cv)
	}
	sort.Slice(catList, func(i, j int) bool {
		return catList[i].TotalCostValue > catList[j].TotalCostValue
	})

	// 4. Resumen de mermas y devoluciones en el período
	var wasteSummary domain.WasteSummary
	type typeAgg struct {
		Type       string
		Events     int64
		TotalQty   float64
		TotalValue float64
	}
	var typeAggs []typeAgg
	r.db.WithContext(ctx).Model(&inventoryLogModel{}).
		Select("type, COUNT(*) AS events, COALESCE(SUM(ABS(quantity)), 0) AS total_qty, COALESCE(SUM(ABS(total_cost)), 0) AS total_value").
		Where("type IN ? AND created_at >= ?", []string{
			string(domain.LogTypeWaste),
			string(domain.LogTypeSupplierReturn),
			string(domain.LogTypeCustomerReturn),
		}, since).
		Group("type").
		Scan(&typeAggs)

	for _, agg := range typeAggs {
		switch domain.InventoryLogType(agg.Type) {
		case domain.LogTypeWaste:
			wasteSummary.WasteEvents = agg.Events
			wasteSummary.TotalWasteQty = math.Round(agg.TotalQty*1000) / 1000
			wasteSummary.TotalWasteValue = math.Round(agg.TotalValue*100) / 100
		case domain.LogTypeSupplierReturn:
			wasteSummary.SupplierReturnQty = math.Round(agg.TotalQty*1000) / 1000
			wasteSummary.SupplierReturnValue = math.Round(agg.TotalValue*100) / 100
		case domain.LogTypeCustomerReturn:
			wasteSummary.CustomerReturnQty = math.Round(agg.TotalQty*1000) / 1000
			wasteSummary.CustomerReturnValue = math.Round(agg.TotalValue*100) / 100
		}
	}

	return &domain.InventoryAnalytics{
		PeriodDays:         periodDays,
		TotalRevenuePeriod: math.Round(totalRevenue*100) / 100,
		TotalInventoryCost: math.Round(totalInventoryCost*100) / 100,
		DeadStockValue:     math.Round(deadStockValue*100) / 100,
		ClassACount:        classA,
		ClassBCount:        classB,
		ClassCCount:        classC,
		ABCItems:           abcList,
		DeadStockItems:     deadList,
		CategoryValuation:  catList,
		WasteSummary:       wasteSummary,
	}, nil
}

// Helpers

func toBatchDomain(m *inventoryBatchModel) *domain.InventoryBatch {
	days, status := computeExpiryInfo(m.ExpirationDate, time.Now())
	var totalVal float64
	if m.Cost != nil {
		totalVal = math.Round(m.Quantity*(*m.Cost)*100) / 100
	}
	return &domain.InventoryBatch{
		ID:              m.ID,
		ProductID:       m.ProductID,
		BatchNumber:     m.BatchNumber,
		ExpirationDate:  m.ExpirationDate,
		DaysUntilExpiry: days,
		ExpiryStatus:    status,
		Quantity:        m.Quantity,
		Cost:            m.Cost,
		TotalValue:      totalVal,
		SupplierID:      m.SupplierID,
		Notes:           m.Notes,
		CreatedAt:       m.CreatedAt,
		UpdatedAt:       m.UpdatedAt,
	}
}

func toBatchModel(b *domain.InventoryBatch) *inventoryBatchModel {
	return &inventoryBatchModel{
		ID:             b.ID,
		ProductID:      b.ProductID,
		BatchNumber:    b.BatchNumber,
		ExpirationDate: b.ExpirationDate,
		Quantity:       b.Quantity,
		Cost:           b.Cost,
		SupplierID:     b.SupplierID,
		Notes:          b.Notes,
		CreatedAt:      b.CreatedAt,
		UpdatedAt:      b.UpdatedAt,
	}
}

func toLogDomain(m *inventoryLogModel) *domain.InventoryLog {
	return &domain.InventoryLog{
		ID:              m.ID,
		ProductID:       m.ProductID,
		ProductName:     m.ProductName,
		Unit:            m.Unit,
		VariantID:       m.VariantID,
		VariantName:     m.VariantName,
		BatchID:         m.BatchID,
		BatchNumber:     m.BatchNumber,
		SKU:             m.SKU,
		Type:            domain.InventoryLogType(m.Type),
		Quantity:        m.Quantity,
		PreviousStock:   m.PreviousStock,
		NewStock:        m.NewStock,
		UnitCost:        m.UnitCost,
		TotalCost:       m.TotalCost,
		BalanceCost:     m.BalanceCost,
		ReferenceID:     m.ReferenceID,
		ReferenceType:   m.ReferenceType,
		ReferenceNumber: m.ReferenceNumber,
		Reason:          m.Reason,
		ReasonType:      m.ReasonType,
		UserID:          m.UserID,
		UserName:        m.UserName,
		Notes:           m.Notes,
		CreatedAt:       m.CreatedAt,
		Undoable:        m.Undoable,
	}
}

func toLogModel(l *domain.InventoryLog) *inventoryLogModel {
	return &inventoryLogModel{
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
}

func toStockAdjustmentModel(s *domain.StockAdjustment) *stockAdjustmentModel {
	return &stockAdjustmentModel{
		ID:          s.ID,
		ProductID:   s.ProductID,
		ProductName: s.ProductName,
		BatchID:     s.BatchID,
		BatchNumber: s.BatchNumber,
		SKU:         s.SKU,
		OldStock:    s.OldStock,
		NewStock:    s.NewStock,
		Reason:      s.Reason,
		UserID:      s.UserID,
		UserName:    s.UserName,
		CreatedAt:   s.CreatedAt,
	}
}
