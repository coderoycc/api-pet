package domain

import (
	"time"

	"github.com/google/uuid"
)

type InventoryLogType string

const (
	LogTypeInbound        InventoryLogType = "inbound"
	LogTypeOutbound       InventoryLogType = "outbound"
	LogTypeAdjustment     InventoryLogType = "adjustment"
	LogTypeManual         InventoryLogType = "manual"
	LogTypeSupplierReturn InventoryLogType = "supplier_return"
	LogTypeCustomerReturn InventoryLogType = "customer_return"
	LogTypeWaste          InventoryLogType = "waste"
)

type ExpiryStatus string

const (
	ExpiryStatusExpired  ExpiryStatus = "expired"
	ExpiryStatusCritical ExpiryStatus = "critical" // <= 15 days
	ExpiryStatusWarning  ExpiryStatus = "warning"  // 16 - 60 days
	ExpiryStatusOK       ExpiryStatus = "ok"       // > 60 days
	ExpiryStatusNoExpiry ExpiryStatus = "no_expiry"
)

type InventoryBatch struct {
	ID              uuid.UUID    `json:"id"`
	ProductID       uuid.UUID    `json:"productId"`
	ProductName     string       `json:"productName,omitempty"`
	ProductSKU      string       `json:"productSku,omitempty"`
	ProductUnit     string       `json:"productUnit,omitempty"`
	ProductCategory string       `json:"productCategory,omitempty"`
	BatchNumber     string       `json:"batchNumber"`
	ExpirationDate  *time.Time   `json:"expirationDate,omitempty"`
	DaysUntilExpiry *int         `json:"daysUntilExpiry,omitempty"`
	ExpiryStatus    ExpiryStatus `json:"expiryStatus,omitempty"`
	Quantity        float64      `json:"quantity"`
	Cost            *float64     `json:"cost,omitempty"`
	TotalValue      float64      `json:"totalValue"`
	SupplierID      *uuid.UUID   `json:"supplierId,omitempty"`
	SupplierName    *string      `json:"supplierName,omitempty"`
	Notes           *string      `json:"notes,omitempty"`
	CreatedAt       time.Time    `json:"createdAt"`
	UpdatedAt       time.Time    `json:"updatedAt"`
}

type InventoryLog struct {
	ID              uuid.UUID        `json:"id"`
	ProductID       uuid.UUID        `json:"productId"`
	ProductName     string           `json:"productName"`
	Unit            string           `json:"unit"`
	VariantID       *uuid.UUID       `json:"variantId,omitempty"`
	VariantName     *string          `json:"variantName,omitempty"`
	BatchID         *uuid.UUID       `json:"batchId,omitempty"`
	BatchNumber     *string          `json:"batchNumber,omitempty"`
	SKU             string           `json:"sku"`
	Type            InventoryLogType `json:"type"`
	Quantity        float64          `json:"quantity"`
	PreviousStock   float64          `json:"previousStock"`
	NewStock        float64          `json:"newStock"`
	UnitCost        float64          `json:"unitCost"`
	TotalCost       float64          `json:"totalCost"`
	BalanceCost     float64          `json:"balanceCost"`
	ReferenceID     *uuid.UUID       `json:"referenceId,omitempty"`
	ReferenceType   *string          `json:"referenceType,omitempty"`
	ReferenceNumber *string          `json:"referenceNumber,omitempty"`
	Reason          string           `json:"reason"`
	ReasonType      *string          `json:"reasonType,omitempty"`
	UserID          string           `json:"userId"`
	UserName        string           `json:"userName"`
	Notes           *string          `json:"notes,omitempty"`
	CreatedAt       time.Time        `json:"createdAt"`
	Undoable        bool             `json:"undoable"`
}

type StockAdjustment struct {
	ID          uuid.UUID  `json:"id"`
	ProductID   uuid.UUID  `json:"productId"`
	ProductName string     `json:"productName"`
	BatchID     *uuid.UUID `json:"batchId,omitempty"`
	BatchNumber *string    `json:"batchNumber,omitempty"`
	SKU         string     `json:"sku"`
	OldStock    float64    `json:"oldStock"`
	NewStock    float64    `json:"newStock"`
	Reason      string     `json:"reason"`
	UserID      string     `json:"userId"`
	UserName    string     `json:"userName"`
	CreatedAt   time.Time  `json:"createdAt"`
}

type CriticalStockItem struct {
	ProductID         uuid.UUID  `json:"productId"`
	ProductName       string     `json:"productName"`
	VariantID         *uuid.UUID `json:"variantId,omitempty"`
	VariantName       *string    `json:"variantName,omitempty"`
	SKU               string     `json:"sku"`
	Unit              string     `json:"unit"`
	Cost              float64    `json:"cost"`
	Price             float64    `json:"price"`
	CurrentStock      float64    `json:"currentStock"`
	MinStock          float64    `json:"minStock"`
	MaxStock          *float64   `json:"maxStock,omitempty"`
	CategoryName      *string    `json:"categoryName,omitempty"`
	BrandName         *string    `json:"brandName,omitempty"`
	SupplierID        *uuid.UUID `json:"supplierId,omitempty"`
	SupplierName      *string    `json:"supplierName,omitempty"`
	AvgDailyUsage     float64    `json:"avgDailyUsage"`
	EstimatedDaysOut  *int       `json:"estimatedDaysOut,omitempty"`
	SuggestedOrderQty float64    `json:"suggestedOrderQty"`
}

type InventoryMetrics struct {
	TotalValue           float64 `json:"totalValue"`
	PotentialRetailValue float64 `json:"potentialRetailValue"`
	TotalProducts        int64   `json:"totalProducts"`
	ActiveBatches        int64   `json:"activeBatches"`
	CriticalItems        int64   `json:"criticalItems"`
	OutOfStock           int64   `json:"outOfStock"`
	ExpiredBatches       int64   `json:"expiredBatches"`
	ExpiringSoonBatches  int64   `json:"expiringSoonBatches"`
	ExpiringWarningCount int64   `json:"expiringWarningCount"`
	ExpiringValueAtRisk  float64 `json:"expiringValueAtRisk"`
	InboundThisMonth     float64 `json:"inboundThisMonth"`
	OutboundThisMonth    float64 `json:"outboundThisMonth"`
	WasteThisMonth       float64 `json:"wasteThisMonth"`
	WasteValueThisMonth  float64 `json:"wasteValueThisMonth"`
	AdjustmentsThisMonth int64   `json:"adjustmentsThisMonth"`
}

type ProductKardexSummary struct {
	ProductID          uuid.UUID `json:"productId"`
	ProductName        string    `json:"productName"`
	SKU                string    `json:"sku"`
	Category           string    `json:"category"`
	Unit               string    `json:"unit"`
	CurrentStock       float64   `json:"currentStock"`
	MinStock           float64   `json:"minStock"`
	CurrentCost        float64   `json:"currentCost"`
	SalePrice          float64   `json:"salePrice"`
	TotalValue         float64   `json:"totalValue"`
	ActiveBatchesCount int64     `json:"activeBatchesCount"`
	TotalInboundQty    float64   `json:"totalInboundQty"`
	TotalOutboundQty   float64   `json:"totalOutboundQty"`
	TotalWasteQty      float64   `json:"totalWasteQty"`
}

type ProductKardexResult struct {
	Summary    ProductKardexSummary `json:"summary"`
	Data       []*InventoryLog      `json:"data"`
	Total      int64                `json:"total"`
	Page       int                  `json:"page"`
	Limit      int                  `json:"limit"`
	TotalPages int                  `json:"totalPages"`
}

type ABCItem struct {
	ProductID        uuid.UUID `json:"productId"`
	ProductName      string    `json:"productName"`
	SKU              string    `json:"sku"`
	Category         string    `json:"category"`
	Unit             string    `json:"unit"`
	CurrentStock     float64   `json:"currentStock"`
	CurrentCost      float64   `json:"currentCost"`
	StockValue       float64   `json:"stockValue"`
	UnitsSold        float64   `json:"unitsSold"`
	Revenue          float64   `json:"revenue"`
	RevenueShare     float64   `json:"revenueShare"`
	CumulativeShare  float64   `json:"cumulativeShare"`
	ABCClass         string    `json:"abcClass"` // A, B, C
	TurnoverRate     float64   `json:"turnoverRate"`
	EstimatedDaysOut *int      `json:"estimatedDaysOut,omitempty"`
}

type DeadStockItem struct {
	ProductID    uuid.UUID  `json:"productId"`
	ProductName  string     `json:"productName"`
	SKU          string     `json:"sku"`
	Category     string     `json:"category"`
	Unit         string     `json:"unit"`
	CurrentStock float64    `json:"currentStock"`
	CurrentCost  float64    `json:"currentCost"`
	TiedUpValue  float64    `json:"tiedUpValue"`
	LastMovedAt  *time.Time `json:"lastMovedAt,omitempty"`
	DaysIdle     int        `json:"daysIdle"`
}

type CategoryValuation struct {
	Category       string  `json:"category"`
	ProductCount   int64   `json:"productCount"`
	TotalUnits     float64 `json:"totalUnits"`
	TotalCostValue float64 `json:"totalCostValue"`
	PotentialValue float64 `json:"potentialValue"`
	EstimatedMargin float64 `json:"estimatedMargin"`
	ValueShare     float64 `json:"valueShare"`
}

type WasteSummary struct {
	TotalWasteQty       float64 `json:"totalWasteQty"`
	TotalWasteValue     float64 `json:"totalWasteValue"`
	WasteEvents         int64   `json:"wasteEvents"`
	SupplierReturnQty   float64 `json:"supplierReturnQty"`
	SupplierReturnValue float64 `json:"supplierReturnValue"`
	CustomerReturnQty   float64 `json:"customerReturnQty"`
	CustomerReturnValue float64 `json:"customerReturnValue"`
}

type InventoryAnalytics struct {
	PeriodDays         int                 `json:"periodDays"`
	TotalRevenuePeriod float64             `json:"totalRevenuePeriod"`
	TotalInventoryCost float64             `json:"totalInventoryCost"`
	DeadStockValue     float64             `json:"deadStockValue"`
	ClassACount        int                 `json:"classACount"`
	ClassBCount        int                 `json:"classBCount"`
	ClassCCount        int                 `json:"classCCount"`
	ABCItems           []ABCItem           `json:"abcItems"`
	DeadStockItems     []DeadStockItem     `json:"deadStockItems"`
	CategoryValuation  []CategoryValuation `json:"categoryValuation"`
	WasteSummary       WasteSummary        `json:"wasteSummary"`
}

type StockOperation struct {
	ProductID        uuid.UUID  `json:"productId"`
	VariantID        *uuid.UUID `json:"variantId,omitempty"`
	BatchID          *uuid.UUID `json:"batchId,omitempty"`
	Quantity         float64    `json:"quantity"`
	ConversionFactor *float64   `json:"conversionFactor,omitempty"`
	PresentationName *string    `json:"presentationName,omitempty"`
	Reason           string     `json:"reason"`
	ReasonType       *string    `json:"reasonType,omitempty"`
	Notes            *string    `json:"notes,omitempty"`
}

type InboundOperation struct {
	StockOperation
	BatchNumber    *string    `json:"batchNumber,omitempty"`
	ExpirationDate *time.Time `json:"expirationDate,omitempty"`
	SupplierID     *uuid.UUID `json:"supplierId,omitempty"`
	SupplierName   *string    `json:"supplierName,omitempty"`
	InvoiceNumber  *string    `json:"invoiceNumber,omitempty"`
	Cost           *float64   `json:"cost,omitempty"`
	EstimatedCost  *float64   `json:"estimatedCost,omitempty"`
}

type OutboundOperation struct {
	StockOperation
	CustomerID      *uuid.UUID `json:"customerId,omitempty"`
	SaleID          *uuid.UUID `json:"saleId,omitempty"`
	ReferenceNumber *string    `json:"referenceNumber,omitempty"`
}

type WasteOperation struct {
	ProductID        uuid.UUID  `json:"productId"`
	BatchID          *uuid.UUID `json:"batchId,omitempty"`
	Quantity         float64    `json:"quantity"`
	ConversionFactor *float64   `json:"conversionFactor,omitempty"`
	ReasonType       string     `json:"reasonType"` // expired | damage | clinical_use | loss | other
	Reason           string     `json:"reason"`
	Notes            *string    `json:"notes,omitempty"`
}

type CustomerReturnOperation struct {
	ProductID        uuid.UUID  `json:"productId"`
	BatchID          *uuid.UUID `json:"batchId,omitempty"`
	BatchNumber      *string    `json:"batchNumber,omitempty"`
	ExpirationDate   *time.Time `json:"expirationDate,omitempty"`
	Quantity         float64    `json:"quantity"`
	ConversionFactor *float64   `json:"conversionFactor,omitempty"`
	SaleID           *uuid.UUID `json:"saleId,omitempty"`
	ReferenceNumber  *string    `json:"referenceNumber,omitempty"`
	Reason           string     `json:"reason"`
	Notes            *string    `json:"notes,omitempty"`
}

type SupplierReturnOperation struct {
	ProductID    uuid.UUID  `json:"productId"`
	VariantID    *uuid.UUID `json:"variantId,omitempty"`
	BatchID      *uuid.UUID `json:"batchId,omitempty"`
	Quantity     float64    `json:"quantity"`
	SupplierID   uuid.UUID  `json:"supplierId"`
	ReturnType   string     `json:"returnType"` // monetary | replacement
	ReasonType   string     `json:"reasonType"` // defective | expired | excess | other
	Reason       string     `json:"reason"`
	RefundAmount *float64   `json:"refundAmount,omitempty"`
	Notes        *string    `json:"notes,omitempty"`
}

type QuickAdjustment struct {
	ProductID uuid.UUID  `json:"productId"`
	VariantID *uuid.UUID `json:"variantId,omitempty"`
	BatchID   *uuid.UUID `json:"batchId,omitempty"`
	NewStock  float64    `json:"newStock"`
	Reason    string     `json:"reason"`
}

type AdjustStockRequest struct {
	ProductID uuid.UUID  `json:"productId"`
	BatchID   *uuid.UUID `json:"batchId,omitempty"`
	NewStock  float64    `json:"newStock"`
	Reason    string     `json:"reason"`
}
