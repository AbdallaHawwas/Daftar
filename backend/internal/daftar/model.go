package daftar

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/shopspring/decimal"
	"strings"
	"time"
)

type Resource struct {
	ID     int64          `json:"id"`
	Kind   string         `json:"kind"`
	Code   string         `json:"code"`
	Name   string         `json:"name"`
	Active bool           `json:"active"`
	Data   map[string]any `json:"data"`
}
type Line struct {
	ProductID    int64  `json:"product_id"`
	Quantity     string `json:"quantity"`
	Price        string `json:"price"`
	Discount     string `json:"discount"`
	Tax          string `json:"tax"`
	TaxInclusive bool   `json:"tax_inclusive,omitempty"`
	Factor       string `json:"factor"`
	Unit         string `json:"unit"`
	Account      string `json:"account"`
	Debit        string `json:"debit"`
	Credit       string `json:"credit"`
	OriginLine   int    `json:"origin_line"`
	Name         string `json:"name"`
	SKU          string `json:"sku"`
	BaseQuantity string `json:"base_quantity"`
	Net          string `json:"net"`
	TaxAmount    string `json:"tax_amount"`
	Cost         string `json:"cost"`
}
type Allocation struct {
	InvoiceID int64  `json:"invoice_id"`
	Amount    string `json:"amount"`
}
type Document struct {
	ID             int64        `json:"id"`
	Number         string       `json:"number"`
	Kind           string       `json:"kind"`
	Status         string       `json:"status"`
	Date           string       `json:"date"`
	DueDate        string       `json:"due_date"`
	PartyID        int64        `json:"party_id"`
	WarehouseID    int64        `json:"warehouse_id"`
	DestinationID  int64        `json:"destination_id"`
	ReferenceID    int64        `json:"reference_id"`
	SupplierNumber string       `json:"supplier_number"`
	Note           string       `json:"note"`
	Amount         string       `json:"amount"`
	CashAccount    string       `json:"cash_account"`
	Total          string       `json:"total"`
	Paid           string       `json:"paid"`
	Credited       string       `json:"credited"`
	Lines          []Line       `json:"lines"`
	Allocations    []Allocation `json:"allocations"`
	PartyName      string       `json:"party_name"`
	CompanyName    string       `json:"company_name"`
	Currency       string       `json:"currency"`
}
type Entry struct {
	Account string `json:"account"`
	Debit   string `json:"debit"`
	Credit  string `json:"credit"`
	PartyID int64  `json:"party_id"`
}
type Actor struct {
	UserID   int64
	TenantID int64
	Role     string
}
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string   { return e.Message }
func invalid(message string) error  { return &APIError{422, "validation", message} }
func conflict(message string) error { return &APIError{409, "conflict", message} }

var ErrNotFound = &APIError{404, "not_found", "السجل غير موجود"}
var ErrForbidden = &APIError{403, "forbidden", "لا تملك صلاحية هذه العملية"}

func D(s string) decimal.Decimal     { d, _ := decimal.NewFromString(s); return d }
func money(d decimal.Decimal) string { return d.Round(2).StringFixed(2) }
func qty(d decimal.Decimal) string   { return d.Round(6).StringFixed(6) }
func number(s string, positive bool, places int) (decimal.Decimal, error) {
	if s == "" {
		s = "0"
	}
	d, e := decimal.NewFromString(s)
	if e != nil || d.Abs().GreaterThan(D("999999999999")) || !d.Equal(d.Round(int32(places))) || d.IsNegative() || (positive && !d.IsPositive()) {
		return decimal.Zero, invalid("قيمة رقمية غير صالحة: " + s)
	}
	return d, nil
}
func validateDate(s string) error {
	t, e := time.Parse("2006-01-02", s)
	if e != nil || t.Year() < 2000 || t.After(time.Now().UTC().AddDate(0, 0, 1)) {
		return invalid("تاريخ المستند غير صالح أو في المستقبل")
	}
	return nil
}
func str(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func idval(m map[string]any, k string) int64 { return D(str(m, k)).IntPart() }
func jsonBytes(v any) []byte                 { b, _ := json.Marshal(v); return b }
func checkBalanced(entries []Entry) error {
	sum := decimal.Zero
	if len(entries) < 2 {
		return invalid("القيد يحتاج طرفين")
	}
	for _, e := range entries {
		dr, err := number(e.Debit, false, 2)
		if err != nil {
			return err
		}
		cr, err := number(e.Credit, false, 2)
		if err != nil {
			return err
		}
		if dr.IsPositive() && cr.IsPositive() {
			return invalid("السطر لا يكون مدينًا ودائنًا معًا")
		}
		sum = sum.Add(dr).Sub(cr)
	}
	if !sum.IsZero() {
		return invalid("القيد غير متوازن")
	}
	return nil
}
func allowed(role, action string) bool {
	if role == "owner" {
		return true
	}
	if action == "read" {
		return true
	}
	roles := map[string]string{"resources": "accountant,admin,purchasing", "products": "accountant,admin,purchasing", "parties": "accountant,admin,sales,purchasing", "sale": "accountant,sales", "sale_return": "accountant,sales", "purchase_order": "accountant,purchasing", "receipt": "accountant,warehouse", "bill": "accountant", "purchase": "accountant,purchasing", "purchase_return": "accountant", "payment_in": "accountant,cashier", "payment_out": "accountant,cashier", "refund": "accountant,cashier", "expense": "accountant", "opening": "accountant", "adjustment": "accountant", "transfer": "accountant,warehouse", "transfer_receive": "accountant,warehouse", "journal": "accountant", "credit_note": "accountant", "counts": "accountant,warehouse", "close": "accountant", "members": "admin"}
	return strings.Contains(","+roles[action]+",", ","+role+",")
}
func costAccess(role string) bool {
	return role == "owner" || role == "accountant" || role == "auditor"
}
func isAPI(err error) bool { var a *APIError; return errors.As(err, &a) }
