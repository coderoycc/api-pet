package domain

import "errors"

var (
	ErrBatchNotFound          = errors.New("lote de inventario no encontrado")
	ErrLogNotFound            = errors.New("registro de inventario no encontrado")
	ErrProductNotFound        = errors.New("producto no encontrado")
	ErrInsufficientStock      = errors.New("stock insuficiente para realizar la operación")
	ErrInvalidStockQuantity   = errors.New("la cantidad de stock es inválida o negativa")
	ErrLogNotUndoable         = errors.New("este registro no se puede deshacer o ya fue deshecho")
	ErrDocumentLockedUndo     = errors.New("no se puede deshacer un movimiento generado por una compra o venta cerrada")
	ErrBatchProductMismatch   = errors.New("el lote seleccionado no pertenece al producto especificado")
)
