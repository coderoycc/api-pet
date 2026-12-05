package application

import (
	"bytes"
	"testing"
	"time"

	"api-go/internal/sales/domain"

	"github.com/google/uuid"
)

func TestRenderReceiptPDF_TicketAndA4(t *testing.T) {
	sale := &domain.Sale{
		ID:            uuid.New(),
		InvoiceNumber: "FAC-2026-0001",
		CustomerName:  "María José Peña",
		UserID:        uuid.New(),
		UserName:      "Vendedor Prueba",
		TotalAmount:   240.00,
		PaymentMethod: domain.PaymentMethodCash,
		AmountPaid:    250.00,
		ChangeAmount:  10.00,
		Notes:         "Entregar con bolsa reforzada",
		CreatedAt:     time.Now(),
		Items: []domain.SaleItem{
			{
				ID:               uuid.New(),
				ProductID:        uuid.New(),
				ProductName:      "Cernedo croquetas Dogchaw Adulto Raza Grande 15kg",
				ProductSKU:       "GEN-CERNED-0JZ",
				ProductUnit:      "KG",
				PresentationName: "Bolsa arroba",
				Quantity:         2,
				ConversionFactor: 33,
				BaseQuantity:     66,
				UnitPrice:        120.00,
				Subtotal:         240.00,
			},
		},
	}

	company := receiptCompanyInfo{
		CompanyName:      "Pet Shop & Veterinaria San Roque",
		CompanyTaxID:     "1020304050",
		CompanyPhone:     "+591 70012345",
		CompanyAddress:   "Av. Principal #123, Zona Central",
		CurrencySymbol:   "Bs",
		CurrencyPosition: "suffix",
		DecimalPlaces:    2,
	}

	ticketBytes, err := renderThermalReceiptPDF(sale, company)
	if err != nil {
		t.Fatalf("error generando PDF ticket: %v", err)
	}
	if !bytes.HasPrefix(ticketBytes, []byte("%PDF-")) || len(ticketBytes) < 500 {
		t.Fatalf("PDF ticket inválido: len=%d", len(ticketBytes))
	}

	a4Bytes, err := renderA4ReceiptPDF(sale, company)
	if err != nil {
		t.Fatalf("error generando PDF A4: %v", err)
	}
	if !bytes.HasPrefix(a4Bytes, []byte("%PDF-")) || len(a4Bytes) < 500 {
		t.Fatalf("PDF A4 inválido: len=%d", len(a4Bytes))
	}
}
