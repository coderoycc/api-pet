package application

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strings"

	"api-go/internal/sales/domain"

	"github.com/go-pdf/fpdf"
	"github.com/google/uuid"
)

type receiptCompanyInfo struct {
	CompanyName      string
	CompanyTaxID     string
	CompanyPhone     string
	CompanyAddress   string
	CurrencySymbol   string
	CurrencyPosition string
	DecimalPlaces    int
}

func (s *SaleService) loadCompanyInfo(ctx context.Context) receiptCompanyInfo {
	info := receiptCompanyInfo{
		CompanyName:      "Pet Shop & Veterinaria",
		CurrencySymbol:   "Bs",
		CurrencyPosition: "suffix",
		DecimalPlaces:    2,
	}

	if s.db == nil {
		return info
	}

	var row struct {
		CompanyName      string `gorm:"column:company_name"`
		CompanyTaxID     string `gorm:"column:company_tax_id"`
		CompanyPhone     string `gorm:"column:company_phone"`
		CompanyAddress   string `gorm:"column:company_address"`
		CurrencySymbol   string `gorm:"column:currency_symbol"`
		CurrencyPosition string `gorm:"column:currency_position"`
		DecimalPlaces    int    `gorm:"column:decimal_places"`
	}

	if err := s.db.WithContext(ctx).Table("app_settings").First(&row).Error; err == nil {
		if strings.TrimSpace(row.CompanyName) != "" {
			info.CompanyName = strings.TrimSpace(row.CompanyName)
		}
		info.CompanyTaxID = strings.TrimSpace(row.CompanyTaxID)
		info.CompanyPhone = strings.TrimSpace(row.CompanyPhone)
		info.CompanyAddress = strings.TrimSpace(row.CompanyAddress)
		if strings.TrimSpace(row.CurrencySymbol) != "" {
			info.CurrencySymbol = strings.TrimSpace(row.CurrencySymbol)
		}
		if row.CurrencyPosition == "prefix" || row.CurrencyPosition == "suffix" {
			info.CurrencyPosition = row.CurrencyPosition
		}
		if row.DecimalPlaces >= 0 && row.DecimalPlaces <= 4 {
			info.DecimalPlaces = row.DecimalPlaces
		}
	}

	return info
}

func formatReceiptMoney(amount float64, info receiptCompanyInfo) string {
	formatStr := fmt.Sprintf("%%.%df", info.DecimalPlaces)
	numStr := fmt.Sprintf(formatStr, amount)
	if info.CurrencyPosition == "prefix" {
		return fmt.Sprintf("%s %s", info.CurrencySymbol, numStr)
	}
	return fmt.Sprintf("%s %s", numStr, info.CurrencySymbol)
}

func formatPaymentMethodES(m domain.PaymentMethod) string {
	switch m {
	case domain.PaymentMethodCash:
		return "Efectivo"
	case domain.PaymentMethodCard:
		return "Tarjeta Débito/Crédito"
	case domain.PaymentMethodQR:
		return "Pago QR"
	case domain.PaymentMethodTransfer:
		return "Transferencia Bancaria"
	default:
		return string(m)
	}
}

func formatReceiptQty(q float64) string {
	if math.Abs(q-math.Round(q)) < 1e-6 {
		return fmt.Sprintf("%.0f", math.Round(q))
	}
	return fmt.Sprintf("%.2f", q)
}

// GenerateReceiptPDF genera un PDF limpio y completo (formato ticket térmico 80mm o A4)
// usando go-pdf/fpdf con soporte de caracteres en español.
func (s *SaleService) GenerateReceiptPDF(ctx context.Context, saleID uuid.UUID, format string) ([]byte, string, error) {
	sale, err := s.repo.GetByID(ctx, saleID)
	if err != nil {
		return nil, "", err
	}

	company := s.loadCompanyInfo(ctx)
	if strings.EqualFold(format, "a4") {
		pdfBytes, err := renderA4ReceiptPDF(sale, company)
		return pdfBytes, sale.InvoiceNumber, err
	}

	pdfBytes, err := renderThermalReceiptPDF(sale, company)
	return pdfBytes, sale.InvoiceNumber, err
}

func renderThermalReceiptPDF(sale *domain.Sale, company receiptCompanyInfo) ([]byte, error) {
	const pageWidth = 80.0
	const marginX = 4.5
	const contentWidth = pageWidth - (marginX * 2)

	// Estimar altura dinámica suficiente para que quepa todo en un solo ticket continuo
	estimatedHeight := 92.0
	if company.CompanyTaxID != "" {
		estimatedHeight += 4.0
	}
	if company.CompanyPhone != "" {
		estimatedHeight += 4.0
	}
	if company.CompanyAddress != "" {
		estimatedHeight += 8.0
	}
	for _, item := range sale.Items {
		nameLines := math.Ceil(float64(len([]rune(item.ProductName))) / 32.0)
		if nameLines < 1 {
			nameLines = 1
		}
		estimatedHeight += (nameLines * 4.2) + 6.5
		if item.ConversionFactor > 1 {
			estimatedHeight += 3.5
		}
	}
	if sale.PaymentMethod == domain.PaymentMethodCash {
		estimatedHeight += 12.0
	}
	if strings.TrimSpace(sale.Notes) != "" {
		estimatedHeight += 14.0
	}
	if estimatedHeight < 120 {
		estimatedHeight = 120
	}

	pdf := fpdf.NewCustom(&fpdf.InitType{
		OrientationStr: "P",
		UnitStr:        "mm",
		Size: fpdf.SizeType{
			Wd: pageWidth,
			Ht: estimatedHeight,
		},
	})
	pdf.SetMargins(marginX, 5, marginX)
	pdf.SetAutoPageBreak(true, 5)
	pdf.AddPage()

	tr := pdf.UnicodeTranslatorFromDescriptor("")

	drawDashedLine := func() {
		pdf.SetDrawColor(160, 160, 160)
		pdf.SetLineWidth(0.2)
		pdf.SetDashPattern([]float64{1.2, 1.0}, 0)
		y := pdf.GetY() + 1.5
		pdf.Line(marginX, y, pageWidth-marginX, y)
		pdf.SetDashPattern([]float64{}, 0)
		pdf.SetY(y + 2.2)
	}

	// 1. Encabezado de la empresa
	pdf.SetTextColor(20, 20, 20)
	pdf.SetFont("Helvetica", "B", 11)
	pdf.MultiCell(contentWidth, 5, tr(strings.ToUpper(company.CompanyName)), "", "C", false)

	pdf.SetFont("Helvetica", "", 7.5)
	pdf.SetTextColor(70, 70, 70)
	if company.CompanyTaxID != "" {
		pdf.CellFormat(contentWidth, 3.8, tr("NIT / RUT: "+company.CompanyTaxID), "", 1, "C", false, 0, "")
	}
	if company.CompanyPhone != "" {
		pdf.CellFormat(contentWidth, 3.8, tr("Tel: "+company.CompanyPhone), "", 1, "C", false, 0, "")
	}
	if company.CompanyAddress != "" {
		pdf.MultiCell(contentWidth, 3.6, tr(company.CompanyAddress), "", "C", false)
	}

	drawDashedLine()

	// 2. Número de comprobante y fecha
	pdf.SetTextColor(20, 20, 20)
	pdf.SetFont("Helvetica", "B", 9.5)
	pdf.CellFormat(contentWidth, 4.5, tr("COMPROBANTE DE VENTA"), "", 1, "C", false, 0, "")
	pdf.SetFont("Helvetica", "B", 9)
	pdf.CellFormat(contentWidth, 4.2, tr(sale.InvoiceNumber), "", 1, "C", false, 0, "")

	pdf.SetFont("Helvetica", "", 7.5)
	pdf.SetTextColor(80, 80, 80)
	pdf.CellFormat(contentWidth, 3.8, tr(sale.CreatedAt.Local().Format("02/01/2006 15:04")), "", 1, "C", false, 0, "")

	drawDashedLine()

	// 3. Datos del cliente y operación
	pdf.SetTextColor(30, 30, 30)
	writeMetaRow := func(label, value string) {
		pdf.SetFont("Helvetica", "B", 7.8)
		pdf.CellFormat(16, 4.0, tr(label), "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 7.8)
		pdf.MultiCell(contentWidth-16, 4.0, tr(value), "", "L", false)
	}

	writeMetaRow("Cliente:", sale.CustomerName)
	writeMetaRow("Vendedor:", sale.UserName)
	writeMetaRow("Pago:", formatPaymentMethodES(sale.PaymentMethod))

	drawDashedLine()

	// 4. Encabezado de ítems
	pdf.SetFont("Helvetica", "B", 7.5)
	pdf.SetTextColor(60, 60, 60)
	pdf.CellFormat(contentWidth-20, 4.0, tr("PRODUCTO / DETALLE"), "", 0, "L", false, 0, "")
	pdf.CellFormat(20, 4.0, tr("SUBTOTAL"), "", 1, "R", false, 0, "")
	pdf.Ln(0.8)

	// 5. Listado de ítems
	var totalQty float64
	for _, item := range sale.Items {
		totalQty += item.Quantity

		pdf.SetTextColor(20, 20, 20)
		pdf.SetFont("Helvetica", "B", 8)
		pdf.MultiCell(contentWidth, 3.9, tr(item.ProductName), "", "L", false)

		presName := item.PresentationName
		if presName == "" {
			presName = item.ProductUnit
		}
		detailLine := fmt.Sprintf("%s x %s @ %s",
			formatReceiptQty(item.Quantity),
			presName,
			formatReceiptMoney(item.UnitPrice, company),
		)

		pdf.SetFont("Helvetica", "", 7.5)
		pdf.SetTextColor(75, 75, 75)
		pdf.CellFormat(contentWidth-20, 3.8, tr(detailLine), "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "B", 8)
		pdf.SetTextColor(20, 20, 20)
		pdf.CellFormat(20, 3.8, tr(formatReceiptMoney(item.Subtotal, company)), "", 1, "R", false, 0, "")

		if item.ConversionFactor > 1 {
			pdf.SetFont("Helvetica", "I", 6.8)
			pdf.SetTextColor(100, 100, 100)
			equiv := fmt.Sprintf("  Equiv: %s %s", formatReceiptQty(item.BaseQuantity), item.ProductUnit)
			pdf.CellFormat(contentWidth, 3.2, tr(equiv), "", 1, "L", false, 0, "")
		}
		pdf.Ln(1.0)
	}

	drawDashedLine()

	// 6. Totales
	pdf.SetFont("Helvetica", "", 7.8)
	pdf.SetTextColor(70, 70, 70)
	pdf.CellFormat(contentWidth-24, 4.2, tr("Artículos:"), "", 0, "L", false, 0, "")
	pdf.CellFormat(24, 4.2, tr(formatReceiptQty(totalQty)), "", 1, "R", false, 0, "")

	pdf.SetTextColor(15, 15, 15)
	pdf.SetFont("Helvetica", "B", 10.5)
	pdf.CellFormat(contentWidth-28, 6.0, tr("TOTAL A PAGAR:"), "", 0, "L", false, 0, "")
	pdf.CellFormat(28, 6.0, tr(formatReceiptMoney(sale.TotalAmount, company)), "", 1, "R", false, 0, "")

	if sale.PaymentMethod == domain.PaymentMethodCash {
		pdf.SetFont("Helvetica", "", 8)
		pdf.SetTextColor(60, 60, 60)
		pdf.CellFormat(contentWidth-26, 4.2, tr("Recibido:"), "", 0, "L", false, 0, "")
		pdf.CellFormat(26, 4.2, tr(formatReceiptMoney(sale.AmountPaid, company)), "", 1, "R", false, 0, "")

		pdf.SetFont("Helvetica", "B", 8.5)
		pdf.SetTextColor(20, 20, 20)
		pdf.CellFormat(contentWidth-26, 4.5, tr("Cambio / Vuelto:"), "", 0, "L", false, 0, "")
		pdf.CellFormat(26, 4.5, tr(formatReceiptMoney(sale.ChangeAmount, company)), "", 1, "R", false, 0, "")
	}

	if strings.TrimSpace(sale.Notes) != "" {
		drawDashedLine()
		pdf.SetFont("Helvetica", "B", 7.2)
		pdf.SetTextColor(60, 60, 60)
		pdf.CellFormat(contentWidth, 3.6, tr("Notas:"), "", 1, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 7.2)
		pdf.MultiCell(contentWidth, 3.5, tr(sale.Notes), "", "L", false)
	}

	drawDashedLine()

	// 7. Pie de página
	pdf.SetFont("Helvetica", "B", 8)
	pdf.SetTextColor(40, 40, 40)
	pdf.CellFormat(contentWidth, 4.2, tr("¡Gracias por su compra!"), "", 1, "C", false, 0, "")
	pdf.SetFont("Helvetica", "", 7)
	pdf.SetTextColor(100, 100, 100)
	pdf.MultiCell(contentWidth, 3.5, tr("Conserve este comprobante para cambios o reclamos."), "", "C", false)

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderA4ReceiptPDF(sale *domain.Sale, company receiptCompanyInfo) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(18, 16, 18)
	pdf.SetAutoPageBreak(true, 16)
	pdf.AddPage()

	tr := pdf.UnicodeTranslatorFromDescriptor("")
	const contentWidth = 174.0

	// Encabezado
	pdf.SetTextColor(20, 20, 20)
	pdf.SetFont("Helvetica", "B", 16)
	pdf.CellFormat(110, 8, tr(company.CompanyName), "", 0, "L", false, 0, "")

	pdf.SetFont("Helvetica", "B", 12)
	pdf.SetTextColor(25, 118, 210)
	pdf.CellFormat(contentWidth-110, 8, tr("COMPROBANTE DE VENTA"), "", 1, "R", false, 0, "")

	pdf.SetFont("Helvetica", "", 9)
	pdf.SetTextColor(90, 90, 90)
	leftInfo := []string{}
	if company.CompanyTaxID != "" {
		leftInfo = append(leftInfo, "NIT/RUT: "+company.CompanyTaxID)
	}
	if company.CompanyPhone != "" {
		leftInfo = append(leftInfo, "Tel: "+company.CompanyPhone)
	}
	if company.CompanyAddress != "" {
		leftInfo = append(leftInfo, company.CompanyAddress)
	}
	pdf.CellFormat(110, 5, tr(strings.Join(leftInfo, "  •  ")), "", 0, "L", false, 0, "")
	pdf.SetFont("Helvetica", "B", 10)
	pdf.SetTextColor(30, 30, 30)
	pdf.CellFormat(contentWidth-110, 5, tr(sale.InvoiceNumber), "", 1, "R", false, 0, "")

	pdf.Ln(4)
	pdf.SetDrawColor(210, 210, 210)
	pdf.Line(18, pdf.GetY(), 192, pdf.GetY())
	pdf.Ln(5)

	// Bloque de metadata
	pdf.SetFont("Helvetica", "B", 9)
	pdf.SetTextColor(80, 80, 80)
	pdf.CellFormat(24, 5.5, tr("Cliente:"), "", 0, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 9.5)
	pdf.SetTextColor(20, 20, 20)
	pdf.CellFormat(78, 5.5, tr(sale.CustomerName), "", 0, "L", false, 0, "")

	pdf.SetFont("Helvetica", "B", 9)
	pdf.SetTextColor(80, 80, 80)
	pdf.CellFormat(24, 5.5, tr("Fecha:"), "", 0, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 9.5)
	pdf.SetTextColor(20, 20, 20)
	pdf.CellFormat(48, 5.5, tr(sale.CreatedAt.Local().Format("02/01/2006 15:04")), "", 1, "L", false, 0, "")

	pdf.SetFont("Helvetica", "B", 9)
	pdf.SetTextColor(80, 80, 80)
	pdf.CellFormat(24, 5.5, tr("Vendedor:"), "", 0, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 9.5)
	pdf.SetTextColor(20, 20, 20)
	pdf.CellFormat(78, 5.5, tr(sale.UserName), "", 0, "L", false, 0, "")

	pdf.SetFont("Helvetica", "B", 9)
	pdf.SetTextColor(80, 80, 80)
	pdf.CellFormat(24, 5.5, tr("Método Pago:"), "", 0, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 9.5)
	pdf.SetTextColor(20, 20, 20)
	pdf.CellFormat(48, 5.5, tr(formatPaymentMethodES(sale.PaymentMethod)), "", 1, "L", false, 0, "")

	pdf.Ln(6)

	// Tabla de ítems
	pdf.SetFillColor(242, 245, 249)
	pdf.SetDrawColor(215, 220, 226)
	pdf.SetTextColor(50, 50, 50)
	pdf.SetFont("Helvetica", "B", 8.5)
	pdf.CellFormat(78, 7.5, tr("PRODUCTO"), "TB", 0, "L", true, 0, "")
	pdf.CellFormat(30, 7.5, tr("PRESENTACIÓN"), "TB", 0, "L", true, 0, "")
	pdf.CellFormat(18, 7.5, tr("CANT."), "TB", 0, "C", true, 0, "")
	pdf.CellFormat(24, 7.5, tr("P. UNIT."), "TB", 0, "R", true, 0, "")
	pdf.CellFormat(24, 7.5, tr("SUBTOTAL"), "TB", 1, "R", true, 0, "")

	pdf.SetFont("Helvetica", "", 9)
	pdf.SetTextColor(25, 25, 25)
	for _, item := range sale.Items {
		presName := item.PresentationName
		if presName == "" {
			presName = item.ProductUnit
		}
		if item.ConversionFactor > 1 {
			presName = fmt.Sprintf("%s (x%s)", presName, formatReceiptQty(item.ConversionFactor))
		}
		pdf.CellFormat(78, 7.0, tr(item.ProductName), "B", 0, "L", false, 0, "")
		pdf.CellFormat(30, 7.0, tr(presName), "B", 0, "L", false, 0, "")
		pdf.CellFormat(18, 7.0, tr(formatReceiptQty(item.Quantity)), "B", 0, "C", false, 0, "")
		pdf.CellFormat(24, 7.0, tr(formatReceiptMoney(item.UnitPrice, company)), "B", 0, "R", false, 0, "")
		pdf.SetFont("Helvetica", "B", 9)
		pdf.CellFormat(24, 7.0, tr(formatReceiptMoney(item.Subtotal, company)), "B", 1, "R", false, 0, "")
		pdf.SetFont("Helvetica", "", 9)
	}

	pdf.Ln(6)

	// Bloque de totales alineado a la derecha
	pdf.SetX(116)
	pdf.SetFont("Helvetica", "B", 11)
	pdf.SetTextColor(25, 118, 210)
	pdf.CellFormat(42, 8, tr("TOTAL A PAGAR:"), "", 0, "L", false, 0, "")
	pdf.CellFormat(34, 8, tr(formatReceiptMoney(sale.TotalAmount, company)), "", 1, "R", false, 0, "")

	if sale.PaymentMethod == domain.PaymentMethodCash {
		pdf.SetX(116)
		pdf.SetFont("Helvetica", "", 9.5)
		pdf.SetTextColor(70, 70, 70)
		pdf.CellFormat(42, 5.5, tr("Monto Recibido:"), "", 0, "L", false, 0, "")
		pdf.CellFormat(34, 5.5, tr(formatReceiptMoney(sale.AmountPaid, company)), "", 1, "R", false, 0, "")

		pdf.SetX(116)
		pdf.SetFont("Helvetica", "B", 9.5)
		pdf.SetTextColor(30, 30, 30)
		pdf.CellFormat(42, 5.5, tr("Cambio / Vuelto:"), "", 0, "L", false, 0, "")
		pdf.CellFormat(34, 5.5, tr(formatReceiptMoney(sale.ChangeAmount, company)), "", 1, "R", false, 0, "")
	}

	if strings.TrimSpace(sale.Notes) != "" {
		pdf.Ln(6)
		pdf.SetFont("Helvetica", "B", 8.5)
		pdf.SetTextColor(80, 80, 80)
		pdf.CellFormat(contentWidth, 5, tr("Observaciones:"), "", 1, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 8.5)
		pdf.MultiCell(contentWidth, 4.5, tr(sale.Notes), "", "L", false)
	}

	pdf.Ln(10)
	pdf.SetFont("Helvetica", "I", 8.5)
	pdf.SetTextColor(120, 120, 120)
	pdf.CellFormat(contentWidth, 5, tr("¡Gracias por su compra! Conserve este comprobante para cambios o reclamos."), "", 1, "C", false, 0, "")

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
