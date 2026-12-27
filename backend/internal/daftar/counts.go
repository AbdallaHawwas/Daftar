package daftar

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
)

func sortedKeys(m map[string]any) []string {
	k := []string{}
	for s := range m {
		k = append(k, s)
	}
	sort.Strings(k)
	return k
}

type CountLine struct {
	ProductID int64  `json:"product_id"`
	Quantity  string `json:"quantity"`
	Price     string `json:"price"`
}

func (s *Server) counts(ctx context.Context, a Actor, w http.ResponseWriter, r *http.Request, parts []string) (any, error) {
	if !allowed(a.Role, "counts") {
		return nil, ErrForbidden
	}
	if r.Method == "GET" {
		return s.Store.Query(ctx, "SELECT * FROM count_sessions WHERE tenant_id=? ORDER BY id DESC LIMIT 100", a.TenantID)
	}
	if r.Method != "POST" {
		return nil, ErrNotFound
	}
	var v struct {
		WarehouseID int64       `json:"warehouse_id"`
		Lines       []CountLine `json:"lines"`
		Note        string      `json:"note"`
		Date        string      `json:"date"`
	}
	if e := body(w, r, &v); e != nil {
		return nil, e
	}
	var id int64
	if len(parts) > 1 {
		id = parseID(parts[1])
	}
	var out any
	e := s.Store.write(ctx, a, func(tx *sql.Tx) error {
		if id == 0 {
			if _, e := resource(tx, a.TenantID, v.WarehouseID, "warehouses"); e != nil {
				return e
			}
			var n int
			if e := tx.QueryRow("SELECT COUNT(*) FROM count_sessions WHERE tenant_id=? AND warehouse_id=? AND status='counting'", a.TenantID, v.WarehouseID).Scan(&n); e != nil {
				return e
			}
			if n > 0 {
				return conflict("يوجد جرد مفتوح")
			}
			res, e := tx.Exec("INSERT INTO count_sessions(tenant_id,warehouse_id,data,created_by) VALUES(?,?,'{}',?)", a.TenantID, v.WarehouseID, a.UserID)
			if e != nil {
				return e
			}
			id, _ = res.LastInsertId()
			out = map[string]int64{"id": id}
			return audit(tx, a, "count.start", id, v)
		}
		if !costAccess(a.Role) {
			return ErrForbidden
		}
		var warehouse, creator int64
		var status string
		if e := tx.QueryRow("SELECT warehouse_id,status,created_by FROM count_sessions WHERE tenant_id=? AND id=?", a.TenantID, id).Scan(&warehouse, &status, &creator); e != nil {
			return ErrNotFound
		}
		if status != "counting" {
			return conflict("الجرد مغلق")
		}
		if len(v.Lines) == 0 || v.Note == "" {
			return invalid("أدخل نتائج العد وسبب التسوية")
		}
		if e := validateDate(v.Date); e != nil {
			return e
		}
		if _, e := tx.Exec("UPDATE count_sessions SET status='approved',data=? WHERE tenant_id=? AND id=?", jsonBytes(v), a.TenantID, id); e != nil {
			return e
		}
		d := Document{Kind: "adjustment", Date: v.Date, WarehouseID: warehouse, Note: v.Note, Status: "draft"}
		seen := map[int64]bool{}
		for _, l := range v.Lines {
			if seen[l.ProductID] {
				return invalid("صنف مكرر")
			}
			seen[l.ProductID] = true
			actual, e := number(l.Quantity, false, 6)
			if e != nil {
				return e
			}
			var current string
			e = tx.QueryRow("SELECT quantity FROM stocks WHERE tenant_id=? AND warehouse_id=? AND product_id=?", a.TenantID, warehouse, l.ProductID).Scan(&current)
			if e != nil && e != sql.ErrNoRows {
				return e
			}
			diff := actual.Sub(D(current))
			if diff.IsZero() {
				continue
			}
			account := "increase"
			if diff.IsNegative() {
				account = "decrease"
			}
			d.Lines = append(d.Lines, Line{ProductID: l.ProductID, Quantity: qty(diff.Abs()), Price: l.Price, Account: account})
		}
		if len(d.Lines) > 0 {
			res, e := tx.Exec("INSERT INTO documents(tenant_id,kind,date,warehouse_id,data,request_key,request_hash,created_by) VALUES(?,'adjustment',?,?,?,?,'count',?)", a.TenantID, d.Date, warehouse, jsonBytes(d), fmt.Sprintf("count-%d", id), a.UserID)
			if e != nil {
				return e
			}
			d.ID, _ = res.LastInsertId()
			if e = post(tx, a, &d); e != nil {
				return e
			}
		}
		out = d
		return audit(tx, a, "count.approve", id, v)
	})
	return out, e
}

var _ = json.Valid
