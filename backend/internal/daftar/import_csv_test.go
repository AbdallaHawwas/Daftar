package daftar

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestCSVImportParsing(t *testing.T) {
	rows, e := parseResourceCSV("products", "\uFEFFcode;name;barcode;retail_price;price_includes_tax\r\nP-22;\"قهوة، ممتازة\";00123;14.25;true\r\n")
	if e != nil || len(rows) != 1 {
		t.Fatalf("decode %v / %v", rows, e)
	}
	r := rows[0]
	if len(r.summary.Errors) != 0 || r.summary.Line != 2 || r.resource.Name != "قهوة، ممتازة" || str(r.resource.Data, "barcode") != "00123" || str(r.resource.Data, "price_includes_tax") != "true" || str(r.resource.Data, "retail_price") != "14.25" {
		t.Fatalf("row %+v", r)
	}
	rows, e = parseResourceCSV("products", "code,name,barcode,tax\nP-1,صنف,123,0\np-1,مكرر,123,101\n")
	if e != nil || len(rows[1].summary.Errors) != 3 {
		t.Fatalf("duplicates/tax %v %v", rows, e)
	}
	rows, e = parseResourceCSV("parties", "code,name,email\nDAFTAR-WALK-IN,عميل,invalid\n")
	if e != nil || len(rows[0].summary.Errors) != 2 {
		t.Fatalf("reserved code/email %v %v", rows, e)
	}
	for _, src := range []string{
		"name,unknown\nX,Y", "code,name,name\nA,B,C", "code,name\nA,\"truncated",
		"code,name\n" + strings.Repeat("A,X\n", csvImportRows+1),
	} {
		if _, e := parseResourceCSV("products", src); e == nil {
			t.Fatalf("accepted invalid CSV")
		}
	}
}

func TestMySQLCSVImportTenantDuplicateAndRollback(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	req := ImportCSVRequest{Kind: "products", CSV: "code,name,barcode,retail_price\nCSV-1,صنف,088811,50\nCSV-2,صنف جديد,088812,28"}
	preview, e := f.s.ImportCSV(ctx, f.a, req, false)
	if e != nil || !preview.Ready || preview.Imported != 0 {
		t.Fatalf("preview %+v %v", preview, e)
	}
	if n := f.scalar(t, "SELECT COUNT(*) FROM resources WHERE tenant_id=? AND code LIKE 'CSV-%'", f.a.TenantID); n != "0" {
		t.Fatal("preview inserted resources")
	}
	imported, e := f.s.ImportCSV(ctx, f.a, req, true)
	if e != nil || imported.Imported != 2 {
		t.Fatalf("apply %+v %v", imported, e)
	}
	dup, e := f.s.ImportCSV(ctx, f.a, ImportCSVRequest{Kind: "products", CSV: "code,name,barcode\nCSV-3,جديد,088812\nCSV-4,صنف آمن,088814"}, true)
	if e != nil || dup.Ready || dup.Imported != 0 {
		t.Fatalf("partial duplicate import %+v %v", dup, e)
	}
	if n := f.scalar(t, "SELECT COUNT(*) FROM resources WHERE tenant_id=? AND code IN ('CSV-3','CSV-4')", f.a.TenantID); n != "0" {
		t.Fatal("partial import occurred")
	}
	cashier := f.a
	cashier.Role = "cashier"
	if _, e := f.s.ImportCSV(ctx, cashier, req, true); !errors.Is(e, ErrForbidden) {
		t.Fatalf("role gate %v", e)
	}
	other := setup(t)
	remote, e := other.s.ImportCSV(ctx, other.a, req, true)
	if e != nil || remote.Imported != 2 {
		t.Fatalf("cross-tenant false duplicate %+v %v", remote, e)
	}

	tx, e := f.s.DB.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	for i := 0; i < 496; i++ {
		if _, e := tx.Exec("INSERT INTO resources(tenant_id,kind,code,name,data) VALUES(?,'products',?,'Quota fixture','{}')", f.a.TenantID, fmt.Sprintf("QUOTA-%d", i)); e != nil {
			t.Fatal(e)
		}
	}
	if e := tx.Commit(); e != nil {
		t.Fatal(e)
	}
	batch := ImportCSVRequest{Kind: "products", CSV: "code,name\nATOMIC-A,أول\nATOMIC-B,ثاني"}
	if _, e := f.s.ImportCSV(ctx, f.a, batch, false); e == nil {
		t.Fatal("preview failed to surface quota conflict")
	}
	blocked, e := f.s.ImportCSV(ctx, f.a, batch, true)
	if e == nil || blocked.Imported != 0 {
		t.Fatalf("quota allowed a partial batch %+v %v", blocked, e)
	}
	if n := f.scalar(t, "SELECT COUNT(*) FROM resources WHERE tenant_id=? AND code LIKE 'ATOMIC-%'", f.a.TenantID); n != "0" {
		t.Fatal("quota failure did not roll back")
	}
}
