package daftar

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"
)

const csvImportRows = 250
const csvImportBytes = 256 << 10

type ImportCSVRequest struct {
	Kind string `json:"kind"`
	CSV  string `json:"csv"`
}

type ImportCSVRow struct {
	Line   int      `json:"line"`
	Code   string   `json:"code"`
	Name   string   `json:"name"`
	Errors []string `json:"errors"`
}

type ImportCSVResult struct {
	Rows     []ImportCSVRow `json:"rows"`
	Ready    bool           `json:"ready"`
	Imported int            `json:"imported"`
}

type csvResource struct {
	summary  ImportCSVRow
	resource Resource
}

func parseResourceCSV(kind, source string) ([]csvResource, error) {
	if kind != "products" && kind != "parties" {
		return nil, invalid("اختر استيراد المنتجات أو العملاء")
	}
	if len(source) == 0 || len(source) > csvImportBytes || !utf8.ValidString(source) {
		return nil, invalid("استخدم ملف UTF-8 CSV بحجم لا يتجاوز 256 كيلوبايت")
	}
	source = strings.TrimPrefix(source, "\uFEFF")
	open := func(comma rune) (*csv.Reader, []string, error) {
		r := csv.NewReader(strings.NewReader(source))
		r.Comma = comma
		header, e := r.Read()
		return r, header, e
	}
	r, header, err := open(',')
	if err != nil || len(header) < 2 {
		if other, h, e := open(';'); e == nil && len(h) >= 2 {
			r, header, err = other, h, nil
		}
	}
	if err != nil || len(header) < 2 {
		return nil, invalid("صف العناوين غير صالح. نزّل القالب لمعرفة الأعمدة")
	}
	allowed := map[string]bool{"code": true, "name": true}
	fields := []string{"email", "phone", "credit_limit"}
	if kind == "products" {
		fields = []string{"barcode", "type", "unit", "retail_price", "wholesale_price", "tax", "reorder_level", "category", "price_includes_tax"}
	}
	for _, field := range fields {
		allowed[field] = true
	}
	seenHeaders := map[string]bool{}
	for i, field := range header {
		field = strings.ToLower(strings.TrimSpace(field))
		if !allowed[field] || seenHeaders[field] {
			return nil, invalid("أعمدة الملف غير مدعومة أو مكررة. استخدم عناوين القالب")
		}
		header[i], seenHeaders[field] = field, true
	}
	if !seenHeaders["code"] || !seenHeaders["name"] {
		return nil, invalid("عمودا code وname مطلوبان")
	}
	rows := []csvResource{}
	codes, barcodes := map[string]int{}, map[string]int{}
	for {
		fields, e := r.Read()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			var pe *csv.ParseError
			if errors.As(e, &pe) {
				return nil, invalid(fmt.Sprintf("صيغة CSV غير صالحة عند السطر %d", pe.Line))
			}
			return nil, invalid("تعذر قراءة ملف CSV")
		}
		if len(rows) >= csvImportRows {
			return nil, invalid("الحد الأقصى 250 صف بيانات في الملف الواحد")
		}
		line, _ := r.FieldPos(0)
		v := map[string]string{}
		for i, val := range fields {
			v[header[i]] = strings.TrimSpace(val)
		}
		row := csvResource{
			summary:  ImportCSVRow{Line: line, Code: v["code"], Name: v["name"], Errors: []string{}},
			resource: Resource{Kind: kind, Code: v["code"], Name: v["name"], Active: true, Data: map[string]any{}},
		}
		problem := func(msg string) { row.summary.Errors = append(row.summary.Errors, msg) }
		clean := func(s string, lim int) bool { return len(s) <= lim && !strings.ContainsFunc(s, unicode.IsControl) }
		if v["code"] == "" || !clean(v["code"], 100) {
			problem("الكود مطلوب وبحد أقصى 100 بايت من دون علامات تحكم")
		}
		if v["name"] == "" || !clean(v["name"], 190) {
			problem("الاسم مطلوب وبحد أقصى 190 بايت من دون علامات تحكم")
		}
		normalizedCode := strings.ToLower(v["code"])
		if normalizedCode != "" {
			if prev := codes[normalizedCode]; prev > 0 {
				problem(fmt.Sprintf("الكود مكرر مع السطر %d", prev))
			} else {
				codes[normalizedCode] = line
			}
		}
		if kind == "products" {
			vt := v["type"]
			if vt == "" {
				vt = "stock"
			}
			unit := v["unit"]
			if unit == "" {
				unit = "قطعة"
			}
			row.resource.Data["type"], row.resource.Data["unit"] = vt, unit
			if vt != "stock" && vt != "service" {
				problem("النوع يجب أن يكون stock أو service")
			}
			for _, field := range []string{"unit", "category", "barcode"} {
				if !clean(v[field], 100) {
					problem("قيمة " + field + " أطول من المسموح أو تحتوي علامات تحكم")
				}
			}
			row.resource.Data["category"] = v["category"]
			row.resource.Data["barcode"] = v["barcode"]
			if b := strings.ToLower(v["barcode"]); b != "" {
				if prev := barcodes[b]; prev > 0 {
					problem(fmt.Sprintf("الباركود مكرر مع السطر %d", prev))
				} else {
					barcodes[b] = line
				}
			}
			for _, field := range []string{"retail_price", "wholesale_price", "tax", "reorder_level"} {
				n, e := number(v[field], false, 6)
				if e != nil || (field == "tax" && n.GreaterThan(D("100"))) {
					problem("قيمة " + field + " غير صالحة")
				} else {
					row.resource.Data[field] = n.String()
				}
			}
			switch strings.ToLower(v["price_includes_tax"]) {
			case "", "false", "0":
				row.resource.Data["price_includes_tax"] = false
			case "true", "1":
				row.resource.Data["price_includes_tax"] = true
			default:
				problem("price_includes_tax يجب أن يكون true أو false")
			}
		} else {
			if normalizedCode == "daftar-walk-in" {
				problem("كود العميل النقدي محجوز للنظام")
			}
			row.resource.Data["type"] = "customer"
			if e := v["email"]; e != "" {
				parsed, err := mail.ParseAddress(e)
				if !clean(e, 190) || err != nil || parsed.Address != e {
					problem("عنوان البريد الإلكتروني غير صالح")
				} else {
					row.resource.Data["email"] = e
				}
			}
			if !clean(v["phone"], 50) {
				problem("رقم الهاتف أطول من المسموح أو يحتوي علامات تحكم")
			}
			row.resource.Data["phone"] = v["phone"]
			n, e := number(v["credit_limit"], false, 2)
			if e != nil {
				problem("حد الائتمان غير صالح")
			} else {
				row.resource.Data["credit_limit"] = n.String()
			}
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, invalid("الملف لا يحتوي على صفوف بيانات")
	}
	return rows, nil
}

func (s *Store) ImportCSV(ctx context.Context, a Actor, req ImportCSVRequest, apply bool) (ImportCSVResult, error) {
	result := ImportCSVResult{Rows: []ImportCSVRow{}}
	if req.Kind != "products" && req.Kind != "parties" {
		return result, invalid("اختر استيراد المنتجات أو العملاء")
	}
	if !allowed(a.Role, req.Kind) {
		return result, ErrForbidden
	}
	rows, e := parseResourceCSV(req.Kind, req.CSV)
	if e != nil {
		return result, e
	}
	e = s.write(ctx, a, func(tx *sql.Tx) error {
		if e := checkQuota(tx, a.TenantID, req.Kind); e != nil {
			return e
		}
		result.Ready = true
		for _, r := range rows {
			summary := r.summary
			if len(summary.Errors) == 0 {
				var duplicate bool
				if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM resources WHERE tenant_id=? AND kind=? AND code=?)", a.TenantID, req.Kind, r.resource.Code).Scan(&duplicate); e != nil {
					return e
				}
				if duplicate {
					summary.Errors = append(summary.Errors, "الكود موجود بالفعل في الشركة")
				}
				if barcode := str(r.resource.Data, "barcode"); barcode != "" {
					if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM resources WHERE tenant_id=? AND kind='products' AND JSON_UNQUOTE(JSON_EXTRACT(data,'$.barcode'))=?)", a.TenantID, barcode).Scan(&duplicate); e != nil {
						return e
					}
					if duplicate {
						summary.Errors = append(summary.Errors, "الباركود مستخدم بالفعل في الشركة")
					}
				}
			}
			if len(summary.Errors) > 0 {
				result.Ready = false
			}
			result.Rows = append(result.Rows, summary)
		}
		if !result.Ready {
			return nil
		}
		if e := checkQuota(tx, a.TenantID, req.Kind, len(rows)); e != nil {
			return e
		}
		if !apply {
			return nil
		}
		ids := make([]int64, 0, len(rows))
		for _, r := range rows {
			// Recheck after each prior insert with MySQL's comparison rules. In
			// unusual collations, two barcodes can compare equal even if the
			// Go preflight comparison treated them as distinct.
			if barcode := str(r.resource.Data, "barcode"); barcode != "" {
				var duplicate bool
				if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM resources WHERE tenant_id=? AND kind='products' AND JSON_UNQUOTE(JSON_EXTRACT(data,'$.barcode'))=?)", a.TenantID, barcode).Scan(&duplicate); e != nil {
					return e
				}
				if duplicate {
					return conflict("الباركود مكرر وفق إعدادات المقارنة في قاعدة البيانات")
				}
			}
			res, e := tx.ExecContext(ctx, "INSERT INTO resources(tenant_id,kind,code,name,active,data) VALUES(?,?,?,?,?,?)", a.TenantID, req.Kind, r.resource.Code, r.resource.Name, r.resource.Active, jsonBytes(r.resource.Data))
			if e != nil {
				return mapDBError(e)
			}
			id, e := res.LastInsertId()
			if e != nil {
				return e
			}
			ids = append(ids, id)
		}
		if e := audit(tx, a, "resource.csv_import", 0, map[string]any{"kind": req.Kind, "ids": ids}); e != nil {
			return e
		}
		result.Imported = len(ids)
		return nil
	})
	if e != nil {
		result.Imported = 0
	}
	return result, e
}
