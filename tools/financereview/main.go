// Command financereview renders one bounded deidentified scenario offline.
// No server, credentials, hotel database, network or payment instructions.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"strings"
	"time"

	f "hms/internal/financeops"
)

//go:embed review.html
var page string

type scenario struct {
	Window               f.ReviewWindow
	Revision, ObservedAt string
	Purchases            []f.PurchaseEvent
	Suppliers            *int64
	Stock                f.StockPeriod
	Movements            []f.StockEvidence
	Asset                f.Asset
	Changes              []f.AssetChange
	AssetControl         *int64
	Versions             []f.BudgetVersion
	Actual               *int64
}
type view struct {
	Window               f.ReviewWindow
	Revision, ObservedAt string
	AP                   f.Procurement
	Inventory            f.CostReview
	Asset                f.AssetDraft
	Budget               f.PlanReview
	Item, AssetID        string
}

func money(k int64) string {
	s := fmt.Sprint(k)
	prefix := "₦"
	if strings.HasPrefix(s, "-") {
		prefix = "−₦"
		s = s[1:]
	}
	for len(s) < 3 {
		s = "0" + s
	}
	whole, part := s[:len(s)-2], s[len(s)-2:]
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	return prefix + whole + "." + part
}
func optional(k *int64) string {
	if k == nil {
		return "Unavailable"
	}
	return money(*k)
}

var report = template.Must(template.New("review").Funcs(template.FuncMap{"money": money, "optional": optional}).Parse(page))

func render(ctx context.Context, in io.Reader, out io.Writer) error {
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil || len(data) > limit {
		return f.ErrInput
	}
	var x scenario
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&x) != nil || dec.Decode(new(any)) != io.EOF {
		return f.ErrInput
	}
	if _, err := time.Parse(time.RFC3339, x.ObservedAt); err != nil || !strings.HasSuffix(x.ObservedAt, "Z") || strings.TrimSpace(x.Revision) == "" || len(x.Revision) > 80 || x.Stock.ReviewWindow != x.Window || x.Actual == nil || len(x.Purchases) > 300 {
		return f.ErrInput
	}
	v := view{Window: x.Window, Revision: x.Revision, ObservedAt: x.ObservedAt, Item: x.Stock.Item, AssetID: x.Asset.ID}
	if v.AP, err = f.ReviewPurchases(ctx, x.Window, x.Purchases, x.Suppliers); err != nil {
		return fmt.Errorf("supplier evidence: %w", err)
	}
	if len(v.AP.Bills) > 30 || len(v.AP.Issues) > 30 {
		return errors.New("review exceeds 30 detail rows per section")
	}
	if v.Inventory, err = f.ReviewCost(ctx, x.Stock, x.Movements); err != nil {
		return fmt.Errorf("stock: %w", err)
	}
	if v.Asset, err = f.ReviewAsset(x.Window, x.Asset, x.Changes, x.AssetControl); err != nil {
		return fmt.Errorf("asset: %w", err)
	}
	if v.Budget, err = f.ReviewBudget(x.Window, x.Versions, *x.Actual); err != nil {
		return fmt.Errorf("budget: %w", err)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return report.Execute(out, v)
}
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := render(ctx, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "Review stopped.", err)
		os.Exit(1)
	}
}
