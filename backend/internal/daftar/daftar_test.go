package daftar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDecimalValidation(t *testing.T) {
	for _, v := range []string{"-1", "1.001", "NaN", "abc", "10000000000000"} {
		if _, e := number(v, false, 2); e == nil {
			t.Fatalf("accepted %s", v)
		}
	}
	if money(D("0.1").Add(D("0.2"))) != "0.30" {
		t.Fatal("decimal precision")
	}
}
func TestDoubleEntry(t *testing.T) {
	if checkBalanced([]Entry{{"1000", "10", "0", 0}, {"4000", "0", "10", 0}}) != nil {
		t.Fatal("balanced rejected")
	}
	if checkBalanced([]Entry{{"1000", "10", "0", 0}, {"4000", "0", "9.99", 0}}) == nil {
		t.Fatal("unbalanced accepted")
	}
	if checkBalanced([]Entry{{"1000", "10", "10", 0}, {"4000", "0", "0", 0}}) == nil {
		t.Fatal("two sides accepted")
	}
}
func TestRoles(t *testing.T) {
	if allowed("sales", "journal") || allowed("warehouse", "close") || allowed("auditor", "sale") || costAccess("sales") {
		t.Fatal("role escalation")
	}
	if !allowed("accountant", "journal") {
		t.Fatal("accountant denied")
	}
}

type fixture struct {
	s                                      *Store
	a                                      Actor
	product, customer, supplier, warehouse int64
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN required for MySQL integration tests")
	}
	if !strings.Contains(dsn, "/daftar_test?") {
		t.Fatal("tests require dedicated daftar_test database")
	}
	s, e := Open(dsn)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.DB.Close() })
	if e = s.Migrate(context.Background()); e != nil {
		t.Fatal(e)
	}
	uid, e := s.Register(context.Background(), Registration{"Test", fmt.Sprintf("t%d@example.test", time.Now().UnixNano()), "a-safe-test-password", "اختبارات دفتر", "EG"})
	if e != nil {
		t.Fatal(e)
	}
	a := Actor{UserID: uid, Role: "owner"}
	if e = s.DB.QueryRow("SELECT tenant_id FROM memberships WHERE user_id=?", uid).Scan(&a.TenantID); e != nil {
		t.Fatal(e)
	}
	f := &fixture{s: s, a: a}
	if e = s.DB.QueryRow("SELECT id FROM resources WHERE tenant_id=? AND kind='warehouses'", a.TenantID).Scan(&f.warehouse); e != nil {
		t.Fatal(e)
	}
	f.product = f.res(t, "products", "P1", "منتج", map[string]any{"retail_price": "200", "wholesale_price": "180", "tax": "10"})
	f.customer = f.res(t, "parties", "C1", "عميل", map[string]any{"type": "customer"})
	f.supplier = f.res(t, "parties", "S1", "مورد", map[string]any{"type": "supplier"})
	return f
}
func (f *fixture) res(t *testing.T, kind, code, name string, data map[string]any) int64 {
	t.Helper()
	r, e := f.s.SaveResource(context.Background(), f.a, Resource{Kind: kind, Code: code, Name: name, Active: true, Data: data})
	if e != nil {
		t.Fatal(e)
	}
	return r.ID
}
func (f *fixture) draft(t *testing.T, d Document) Document {
	t.Helper()
	if d.Date == "" {
		d.Date = time.Now().UTC().Format("2006-01-02")
	}
	if d.WarehouseID == 0 {
		d.WarehouseID = f.warehouse
	}
	d, e := f.s.SaveDraft(context.Background(), f.a, d, fmt.Sprintf("test-%d", time.Now().UnixNano()))
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func (f *fixture) post(t *testing.T, d Document) Document {
	t.Helper()
	d = f.draft(t, d)
	d, e := f.s.Post(context.Background(), f.a, d.ID)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func line(p int64, q, price string) []Line {
	return []Line{{ProductID: p, Quantity: q, Price: price, Tax: "0"}}
}
func (f *fixture) scalar(t *testing.T, q string, args ...any) string {
	t.Helper()
	var v string
	if e := f.s.DB.QueryRow(q, args...).Scan(&v); e != nil {
		t.Fatal(e)
	}
	return v
}
func eq(t *testing.T, got, want string) {
	t.Helper()
	if !D(got).Equal(D(want)) {
		t.Fatalf("got %s want %s", got, want)
	}
}
func TestMySQLTradeLifecycle(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.post(t, Document{Kind: "opening", Note: "افتتاحي", Lines: line(f.product, "10", "100")})
	f.post(t, Document{Kind: "purchase", PartyID: f.supplier, Lines: line(f.product, "10", "140")})
	sale := f.post(t, Document{Kind: "sale", PartyID: f.customer, Lines: line(f.product, "5", "200")})
	eq(t, sale.Total, "1100")
	eq(t, sale.Lines[0].Cost, "600")
	f.post(t, Document{Kind: "payment_in", PartyID: f.customer, Amount: "600", Allocations: []Allocation{{sale.ID, "600"}}})
	f.post(t, Document{Kind: "sale_return", PartyID: f.customer, ReferenceID: sale.ID, Lines: line(f.product, "2", "999")})
	t.Run("BRD_exact_acceptance", func(t *testing.T) {
		eq(t, f.scalar(t, "SELECT quantity FROM product_balances WHERE tenant_id=? AND product_id=?", f.a.TenantID, f.product), "17")
		eq(t, f.scalar(t, "SELECT value FROM product_balances WHERE tenant_id=? AND product_id=?", f.a.TenantID, f.product), "2040")
		for account, want := range map[string]string{"4000": "-600", "5000": "360", "1100": "60", "2100": "-60", "1000": "600"} {
			eq(t, f.scalar(t, "SELECT COALESCE(SUM(debit-credit),0) FROM ledger WHERE tenant_id=? AND account=?", f.a.TenantID, account), want)
		}
	})
	t.Run("posting_idempotent", func(t *testing.T) {
		before := f.scalar(t, "SELECT COUNT(*) FROM ledger WHERE tenant_id=?", f.a.TenantID)
		if _, e := f.s.Post(ctx, f.a, sale.ID); e != nil {
			t.Fatal(e)
		}
		eq(t, f.scalar(t, "SELECT COUNT(*) FROM ledger WHERE tenant_id=?", f.a.TenantID), before)
	})
	t.Run("over_return_rolls_back", func(t *testing.T) {
		d := f.draft(t, Document{Kind: "sale_return", PartyID: f.customer, ReferenceID: sale.ID, Lines: line(f.product, "4", "1")})
		if _, e := f.s.Post(ctx, f.a, d.ID); e == nil {
			t.Fatal("overreturn accepted")
		}
		eq(t, f.scalar(t, "SELECT quantity FROM product_balances WHERE tenant_id=? AND product_id=?", f.a.TenantID, f.product), "17")
		eq(t, f.scalar(t, "SELECT COUNT(*) FROM ledger WHERE document_id=?", d.ID), "0")
	})
	t.Run("over_payment_rolls_back", func(t *testing.T) {
		d := f.draft(t, Document{Kind: "payment_in", PartyID: f.customer, Amount: "61", Allocations: []Allocation{{sale.ID, "61"}}})
		if _, e := f.s.Post(ctx, f.a, d.ID); e == nil {
			t.Fatal("overpayment accepted")
		}
	})
	t.Run("no_backdating", func(t *testing.T) {
		d := f.draft(t, Document{Kind: "sale", Date: time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02"), PartyID: f.customer, Lines: line(f.product, "1", "200")})
		if _, e := f.s.Post(ctx, f.a, d.ID); e == nil {
			t.Fatal("backdated stock accepted")
		}
	})
	t.Run("concurrent_last_stock", func(t *testing.T) {
		var successes atomic.Int32
		var wg sync.WaitGroup
		ids := []int64{}
		for i := 0; i < 20; i++ {
			d := f.draft(t, Document{Kind: "sale", PartyID: f.customer, Lines: line(f.product, "1", "200")})
			ids = append(ids, d.ID)
		}
		for _, id := range ids {
			wg.Add(1)
			go func(id int64) {
				defer wg.Done()
				if _, e := f.s.Post(ctx, f.a, id); e == nil {
					successes.Add(1)
				}
			}(id)
		}
		wg.Wait()
		if successes.Load() != 17 {
			t.Fatalf("successful sales %d; expected 17", successes.Load())
		}
		eq(t, f.scalar(t, "SELECT quantity FROM product_balances WHERE tenant_id=? AND product_id=?", f.a.TenantID, f.product), "0")
		eq(t, f.scalar(t, "SELECT value FROM product_balances WHERE tenant_id=? AND product_id=?", f.a.TenantID, f.product), "0")
		eq(t, f.scalar(t, "SELECT SUM(debit-credit) FROM ledger WHERE tenant_id=?", f.a.TenantID), "0")
	})
}
func TestMySQLPurchasingTransfersAndPeriods(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	po := f.post(t, Document{Kind: "purchase_order", PartyID: f.supplier, Lines: line(f.product, "100", "10")})
	r1 := f.post(t, Document{Kind: "receipt", PartyID: f.supplier, ReferenceID: po.ID, Lines: line(f.product, "60", "10")})
	r2 := f.post(t, Document{Kind: "receipt", PartyID: f.supplier, ReferenceID: po.ID, Lines: line(f.product, "40", "10")})
	eq(t, f.scalar(t, "SELECT value FROM product_balances WHERE tenant_id=? AND product_id=?", f.a.TenantID, f.product), "1000")
	f.post(t, Document{Kind: "bill", PartyID: f.supplier, ReferenceID: r1.ID, SupplierNumber: "INV-1", Lines: line(f.product, "60", "10")})
	f.post(t, Document{Kind: "bill", PartyID: f.supplier, ReferenceID: r2.ID, SupplierNumber: "INV-2", Lines: line(f.product, "40", "10")})
	eq(t, f.scalar(t, "SELECT SUM(debit-credit) FROM ledger WHERE tenant_id=? AND account='2050'", f.a.TenantID), "0")
	eq(t, f.scalar(t, "SELECT quantity FROM product_balances WHERE tenant_id=? AND product_id=?", f.a.TenantID, f.product), "100")
	t.Run("excess_receipt", func(t *testing.T) {
		d := f.draft(t, Document{Kind: "receipt", PartyID: f.supplier, ReferenceID: po.ID, Lines: line(f.product, "1", "10")})
		if _, e := f.s.Post(ctx, f.a, d.ID); e == nil {
			t.Fatal("over receipt accepted")
		}
	})
	w2 := f.res(t, "warehouses", "W2", "ثاني", nil)
	transfer := f.post(t, Document{Kind: "transfer", DestinationID: w2, Lines: line(f.product, "20", "0")})
	eq(t, f.scalar(t, "SELECT quantity FROM stocks WHERE tenant_id=? AND product_id=? AND warehouse_id=0", f.a.TenantID, f.product), "20")
	f.post(t, Document{Kind: "transfer_receive", ReferenceID: transfer.ID, WarehouseID: w2, Lines: line(f.product, "12", "0")})
	eq(t, f.scalar(t, "SELECT quantity FROM stocks WHERE tenant_id=? AND product_id=? AND warehouse_id=0", f.a.TenantID, f.product), "8")
	eq(t, f.scalar(t, "SELECT value FROM product_balances WHERE tenant_id=? AND product_id=?", f.a.TenantID, f.product), "1000")
	if e := f.s.ClosePeriod(ctx, f.a, time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")); e != nil {
		t.Fatal(e)
	}
	d := f.draft(t, Document{Kind: "journal", Date: time.Now().UTC().AddDate(0, 0, -2).Format("2006-01-02"), Note: "تسوية", Lines: []Line{{Account: "1000", Debit: "10"}, {Account: "3000", Credit: "10"}}})
	if _, e := f.s.Post(ctx, f.a, d.ID); e == nil {
		t.Fatal("closed period accepted")
	}
}
func TestMySQLTenantIsolationAndSecurity(t *testing.T) {
	f := setup(t)
	other := setup(t)
	ctx := context.Background()
	d := f.draft(t, Document{Kind: "sale", PartyID: other.customer, Lines: line(other.product, "1", "1")})
	if _, e := f.s.Post(ctx, f.a, d.ID); e == nil {
		t.Fatal("cross tenant references accepted")
	}
	if _, e := f.s.Post(ctx, other.a, d.ID); e == nil {
		t.Fatal("cross tenant document access")
	}
	sales := f.a
	sales.Role = "sales"
	if _, e := f.s.Report(ctx, sales, "ledger", "", ""); e == nil {
		t.Fatal("cost access leak")
	}
	sales.Role = "auditor"
	if _, e := f.s.SaveDraft(ctx, sales, Document{Kind: "sale", Date: time.Now().Format("2006-01-02")}, "auditor-key"); e == nil {
		t.Fatal("auditor writes")
	}
	t.Run("idempotency_conflicting_payload", func(t *testing.T) {
		doc := Document{Kind: "sale", Date: time.Now().UTC().Format("2006-01-02"), PartyID: f.customer, Lines: line(f.product, "1", "200")}
		d1, e := f.s.SaveDraft(ctx, f.a, doc, "unique-key")
		if e != nil {
			t.Fatal(e)
		}
		d2, e := f.s.SaveDraft(ctx, f.a, doc, "unique-key")
		if e != nil || d1.ID != d2.ID {
			t.Fatal("idempotency broken")
		}
		doc.Note = "changed"
		if _, e = f.s.SaveDraft(ctx, f.a, doc, "unique-key"); e == nil {
			t.Fatal("key reused")
		}
	})
	t.Run("HTTP_session_csrf_and_tenant", func(t *testing.T) {
		api := &Server{Store: f.s, Origin: "http://localhost:5173"}
		token, e := f.s.NewSession(ctx, f.a.UserID)
		if e != nil {
			t.Fatal(e)
		}
		request := func(method, path, body, origin, tenant string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, path, strings.NewReader(body))
			r.AddCookie(&http.Cookie{Name: "daftar_session", Value: token})
			r.Header.Set("X-Tenant-ID", tenant)
			r.Header.Set("Origin", origin)
			w := httptest.NewRecorder()
			api.Handler().ServeHTTP(w, r)
			return w
		}
		if w := request("GET", "/api/resources/products", "", "", fmt.Sprint(other.a.TenantID)); w.Code != 404 {
			t.Fatalf("isolation status %d", w.Code)
		}
		if w := request("POST", "/api/documents", "{}", "https://attacker.example", fmt.Sprint(f.a.TenantID)); w.Code != 403 {
			t.Fatal("CSRF accepted")
		}
		if w := request("GET", "/api/resources/products", "", "", fmt.Sprint(f.a.TenantID)); w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		w := request("POST", "/api/auth/logout", "{}", "", fmt.Sprint(f.a.TenantID))
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		if w = request("GET", "/api/me", "", "", ""); w.Code != 401 {
			t.Fatal("session still valid")
		}
	})
	t.Run("expired_subscription_and_export", func(t *testing.T) {
		if _, e := f.s.DB.Exec("UPDATE tenants SET status='expired' WHERE id=?", f.a.TenantID); e != nil {
			t.Fatal(e)
		}
		if _, e := f.s.SaveResource(ctx, f.a, Resource{Kind: "products", Name: "blocked", Code: "blocked", Active: true}); e == nil {
			t.Fatal("expired write accepted")
		}
		api := &Server{Store: f.s}
		v, e := api.export(ctx, f.a)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := json.Marshal(v)
		if !strings.Contains(string(b), "resources") {
			t.Fatal("export missing")
		}
	})
}
