package hotel

import "context"

// OpenCashShift guards the automatic software update across all cashiers.
func (h *Hotel) OpenCashShift(ctx context.Context) (bool, error) {
	var open bool
	err := h.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM shifts WHERE closed_at='')").Scan(&open)
	return open, err
}
