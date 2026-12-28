package daftar

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPOSMoneyAndBusinessDate(t *testing.T) {
	net, tax := lineAmounts(D("114.00"), D("14"), true)
	eq(t, net.String(), "100.00")
	eq(t, tax.String(), "14.00")
	net, tax = lineAmounts(D("100.00"), D("14"), false)
	eq(t, net.String(), "100.00")
	eq(t, tax.String(), "14.00")
	net, tax = lineAmounts(D("0.05"), D("14"), true)
	eq(t, net.Add(tax).String(), "0.05")
	for _, example := range []string{"2026-12-28T22:10:00Z", "2026-07-15T21:10:00Z"} {
		moment, _ := time.Parse(time.RFC3339, example)
		day, err := tenantBusinessDate(moment, "Africa/Cairo")
		if err != nil || day != moment.AddDate(0, 0, 1).Format("2006-01-02") {
			t.Fatalf("Cairo day: %q (%v)", day, err)
		}
	}
	if _, err := tenantBusinessDate(time.Now(), "invalid/zone"); err == nil {
		t.Fatal("invalid timezone allowed")
	}
}

func TestMySQLPOSCheckout(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.post(t, Document{Kind: "opening", Note: "opening fixture", Lines: line(f.product, "8", "100")})
	cashier := f.a
	cashier.Role = "cashier"
	input := POSRequest{
		WarehouseID: f.warehouse, Lines: []POSLine{{f.product, "2"}},
		Payments:    []POSTender{{"cash", "200"}, {"instapay", "240"}},
		QuotedTotal: "440",
	}
	q, e := f.s.QuotePOS(ctx, cashier, input)
	if e != nil {
		t.Fatal(e)
	}
	eq(t, q.Total, "440")
	wrong := input
	wrong.QuotedTotal = "441"
	if _, e = f.s.CheckoutPOS(ctx, cashier, wrong, "test-mismatch"); e == nil {
		t.Fatal("changed quote accepted")
	}
	wrong = input
	wrong.Payments = []POSTender{{"cash", "5"}}
	if _, e = f.s.CheckoutPOS(ctx, cashier, wrong, "test-shortpay"); e == nil {
		t.Fatal("underpaid cash accepted")
	}
	eq(t, f.scalar(t, "SELECT COUNT(*) FROM documents WHERE tenant_id=? AND kind='sale'", f.a.TenantID), "0")
	wrong = input
	wrong.OnCredit = true
	wrong.CustomerID = f.customer
	if _, e = f.s.CheckoutPOS(ctx, cashier, wrong, "test-no-credit"); !errors.Is(e, ErrForbidden) {
		t.Fatalf("cashier granted credit: %v", e)
	}
	first, e := f.s.CheckoutPOS(ctx, cashier, input, "test-checkout-1")
	if e != nil {
		t.Fatal(e)
	}
	retry, e := f.s.CheckoutPOS(ctx, cashier, input, "test-checkout-1")
	if e != nil || retry.DocumentID != first.DocumentID || retry.Number != first.Number {
		t.Fatalf("wrong replay %+v: %v", retry, e)
	}
	wrong = input
	wrong.OnCredit = true
	if _, e = f.s.CheckoutPOS(ctx, cashier, wrong, "test-checkout-1"); e == nil {
		t.Fatal("idempotency key reused with different payload")
	}
	eq(t, first.Paid, "440")
	eq(t, first.Due, "0")
	eq(t, f.scalar(t, "SELECT quantity FROM stocks WHERE tenant_id=? AND product_id=? AND warehouse_id=?", f.a.TenantID, f.product, f.warehouse), "6")
	eq(t, f.scalar(t, "SELECT COUNT(*) FROM resources WHERE tenant_id=? AND kind='parties' AND code='DAFTAR-WALK-IN'", f.a.TenantID), "1")
	eq(t, f.scalar(t, "SELECT COUNT(*) FROM allocations WHERE tenant_id=? AND invoice_id=?", f.a.TenantID, first.DocumentID), "2")
	eq(t, f.scalar(t, "SELECT SUM(debit-credit) FROM ledger WHERE tenant_id=?", f.a.TenantID), "0")
	eq(t, f.scalar(t, "SELECT paid FROM documents WHERE id=?", first.DocumentID), "440")

	failed := input
	failed.Lines = []POSLine{{f.product, "50"}}
	failed.QuotedTotal = "11000"
	failed.Payments = []POSTender{{"cash", "11000"}}
	if _, e := f.s.CheckoutPOS(ctx, cashier, failed, "test-no-stock"); e == nil {
		t.Fatal("sold more than available")
	}
	eq(t, f.scalar(t, "SELECT COUNT(*) FROM documents WHERE tenant_id=? AND kind='sale'", f.a.TenantID), "1")
	eq(t, f.scalar(t, "SELECT COUNT(*) FROM pos_checkouts WHERE tenant_id=?", f.a.TenantID), "1")

	clientSale := POSRequest{
		WarehouseID: f.warehouse, CustomerID: f.customer, Lines: []POSLine{{f.product, "1"}},
		Payments: []POSTender{{"card", "50"}}, QuotedTotal: "220", OnCredit: true,
	}
	part, e := f.s.CheckoutPOS(ctx, f.a, clientSale, "test-credit-partial")
	if e != nil {
		t.Fatal(e)
	}
	eq(t, part.Due, "170")
	eq(t, f.scalar(t, "SELECT SUM(debit-credit) FROM ledger WHERE tenant_id=? AND party_id=? AND account='1100'", f.a.TenantID, f.customer), "170")

	walkInAgain := input
	walkInAgain.Lines, walkInAgain.QuotedTotal, walkInAgain.Payments = []POSLine{{f.product, "1"}}, "220", []POSTender{{"cash", "220"}}
	if _, e = f.s.CheckoutPOS(ctx, cashier, walkInAgain, "second-walk-in"); e != nil {
		t.Fatal(e)
	}

	other := setup(t)
	cross := POSRequest{WarehouseID: other.warehouse, Lines: []POSLine{{f.product, "1"}}}
	if _, e = f.s.QuotePOS(ctx, other.a, cross); !errors.Is(e, ErrNotFound) {
		t.Fatalf("cross-tenant product: %v", e)
	}
}

func TestMySQLPOSInclusiveTaxAndReturnSnapshot(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	item := f.res(t, "products", "I1", "شامل", map[string]any{"retail_price": "114", "tax": "14", "price_includes_tax": true})
	f.post(t, Document{Kind: "opening", Note: "opening fixture", Lines: line(item, "2", "60")})
	r, e := f.s.CheckoutPOS(ctx, f.a, POSRequest{
		WarehouseID: f.warehouse, CustomerID: f.customer, Lines: []POSLine{{item, "1"}},
		Payments: []POSTender{{"cash", "114"}}, QuotedTotal: "114",
	}, "inclusive-checkout")
	if e != nil {
		t.Fatal(e)
	}
	eq(t, r.Net, "100")
	eq(t, r.Tax, "14")
	returned := f.post(t, Document{Kind: "sale_return", Note: "return fixture", Date: r.Date, PartyID: f.customer, ReferenceID: r.DocumentID,
		Lines: []Line{{ProductID: item, Quantity: "1", Unit: r.Lines[0].Unit, OriginLine: 0}}})
	eq(t, returned.Total, "114")
}
