package daftar

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

type ProductPage struct {
	Items    []Resource `json:"items"`
	Total    int        `json:"total"`
	Page     int        `json:"page"`
	PageSize int        `json:"page_size"`
}

type catalogFilter struct {
	query      string
	page, size int
	activeOnly bool
}

func catalogQuery(values url.Values) (catalogFilter, error) {
	f := catalogFilter{query: strings.TrimSpace(values.Get("q")), page: 1, size: 30}
	if !utf8.ValidString(f.query) || utf8.RuneCountInString(f.query) > 100 {
		return f, invalid("البحث لا يتجاوز 100 حرف")
	}
	for _, option := range []struct {
		key string
		max int
		out *int
	}{{"page", 50001, &f.page}, {"page_size", 100, &f.size}} {
		if raw := values.Get(option.key); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > option.max {
				return f, invalid("معامل تقسيم الصفحات غير صالح")
			}
			*option.out = n
		}
	}
	switch values.Get("active_only") {
	case "", "false":
	case "true":
		f.activeOnly = true
	default:
		return f, invalid("اختيار حالة المنتج غير صالح")
	}
	return f, nil
}

func catalogPattern(q string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(q) + "%"
}

// CatalogProducts provides bounded, tenant-scoped search without changing legacy resource responses.
func (s *Store) CatalogProducts(ctx context.Context, a Actor, values url.Values) (ProductPage, error) {
	f, err := catalogQuery(values)
	p := ProductPage{Items: []Resource{}, Page: f.page, PageSize: f.size}
	if err != nil {
		return p, err
	}
	if a.TenantID <= 0 {
		return p, ErrForbidden
	}
	where := " WHERE tenant_id=? AND kind='products'"
	args := []any{a.TenantID}
	if f.activeOnly {
		where += " AND active=1"
	}
	if f.query != "" {
		where += " AND (name LIKE ? ESCAPE '!' OR code LIKE ? ESCAPE '!' OR JSON_UNQUOTE(JSON_EXTRACT(data,'$.barcode')) LIKE ? ESCAPE '!')"
		pattern := catalogPattern(f.query)
		args = append(args, pattern, pattern, pattern)
	}
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM resources"+where, args...).Scan(&p.Total); err != nil {
		return p, err
	}
	args = append(args, f.size, (f.page-1)*f.size)
	rows, err := s.DB.QueryContext(ctx, "SELECT id,kind,code,name,active,data FROM resources"+where+" ORDER BY id DESC LIMIT ? OFFSET ?", args...)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Resource
		var data []byte
		if err := rows.Scan(&r.ID, &r.Kind, &r.Code, &r.Name, &r.Active, &data); err != nil {
			return p, err
		}
		if err := json.Unmarshal(data, &r.Data); err != nil {
			return p, err
		}
		if !costAccess(a.Role) {
			for _, key := range []string{"cost", "cost_price", "average_cost", "purchase_price", "last_purchase_price"} {
				delete(r.Data, key)
			}
		}
		p.Items = append(p.Items, r)
	}
	return p, rows.Err()
}
