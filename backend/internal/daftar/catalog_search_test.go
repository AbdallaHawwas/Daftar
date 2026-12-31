package daftar

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestCatalogQuery(t *testing.T) {
	f, err := catalogQuery(url.Values{"q": {"   حليب  "}, "page": {"2"}, "page_size": {"100"}, "active_only": {"true"}})
	if err != nil || f.query != "حليب" || f.page != 2 || f.size != 100 || !f.activeOnly {
		t.Fatalf("unexpected filter: %#v %v", f, err)
	}
	if pattern := catalogPattern("x_50%!"); pattern != "%x!_50!%!!%" {
		t.Fatalf("unexpected filter escaping: %q", pattern)
	}
	for _, values := range []url.Values{{"page": {"-1"}}, {"page_size": {"101"}}, {"active_only": {"yes"}}, {"q": {strings.Repeat("أ", 101)}}} {
		if _, err := catalogQuery(values); err == nil {
			t.Fatalf("expected invalid query: %#v", values)
		}
	}
}

func TestMySQLCatalogSearchPaginationAndIsolation(t *testing.T) {
	f, other := setup(t), setup(t)
	ctx := context.Background()
	conflict := other.res(t, "products", "P-other", "حليب", map[string]any{"barcode": "6220040000200"})
	inactive := f.res(t, "products", "milk%10", "حليب مبرد", map[string]any{"barcode": "6220040000200", "purchase_price": "40"})
	if _, err := f.s.DB.Exec("UPDATE resources SET active=0 WHERE tenant_id=? AND id=?", f.a.TenantID, inactive); err != nil {
		t.Fatal(err)
	}

	var clause []string
	var args []any
	for i := 0; i < 1001; i++ {
		clause = append(clause, "(?,'products',?, ?,1,'{}')")
		args = append(args, f.a.TenantID, fmt.Sprintf("K%04d", i), fmt.Sprintf("Sample %d", i))
	}
	if _, err := f.s.DB.Exec("INSERT INTO resources(tenant_id,kind,code,name,active,data) VALUES "+strings.Join(clause, ","), args...); err != nil {
		t.Fatal(err)
	}
	p, err := f.s.CatalogProducts(ctx, f.a, url.Values{"page": {"11"}, "page_size": {"100"}})
	if err != nil || p.Total != 1003 || len(p.Items) != 3 || p.Items[2].ID != f.product {
		t.Fatalf("expected catalog beyond 1000 rows, got %#v %v", p, err)
	}
	a := f.a
	a.Role = "cashier"
	for _, query := range []string{"حليب", "%10", "6220040000200"} {
		result, err := f.s.CatalogProducts(ctx, a, url.Values{"q": {query}})
		if err != nil || result.Total != 1 || len(result.Items) != 1 || result.Items[0].ID != inactive || result.Items[0].ID == conflict {
			t.Fatalf("expected tenant's exact match for %q, got %#v %v", query, result, err)
		}
		if _, visible := result.Items[0].Data["purchase_price"]; visible {
			t.Fatal("purchase price leaked to cashier")
		}
	}
	result, err := f.s.CatalogProducts(ctx, a, url.Values{"q": {"حليب"}, "active_only": {"true"}})
	if err != nil || result.Total != 0 {
		t.Fatalf("inactive or foreign result leaked: %#v %v", result, err)
	}
}
