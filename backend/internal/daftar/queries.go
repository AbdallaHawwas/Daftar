package daftar

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

func (s *Store) Query(ctx context.Context, q string, args ...any) ([]map[string]any, error) {
	rows, e := s.DB.QueryContext(ctx, q, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	cols, e := rows.Columns()
	if e != nil {
		return nil, e
	}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range vals {
			ptr[i] = &vals[i]
		}
		if e = rows.Scan(ptr...); e != nil {
			return nil, e
		}
		m := map[string]any{}
		for i, k := range cols {
			v := vals[i]
			switch x := v.(type) {
			case []byte:
				v = string(x)
				if k == "data" || k == "detail" || k == "settings" {
					var obj any
					if json.Unmarshal(x, &obj) == nil {
						v = obj
					}
				}
			case time.Time:
				v = x.Format("2006-01-02T15:04:05Z")
			}
			m[k] = v
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (s *Store) Documents(ctx context.Context, a Actor, kind string, offset int) ([]map[string]any, error) {
	rows, e := s.Query(ctx, "SELECT id,number,kind,status,date,party_id,warehouse_id,total,paid,credited,data FROM documents WHERE tenant_id=? AND (?='' OR kind=?) ORDER BY id DESC LIMIT 100 OFFSET ?", a.TenantID, kind, kind, offset)
	if e == nil && !costAccess(a.Role) {
		for _, r := range rows {
			if d, ok := r["data"].(map[string]any); ok {
				if lines, ok := d["lines"].([]any); ok {
					for _, l := range lines {
						if lm, ok := l.(map[string]any); ok {
							delete(lm, "cost")
						}
					}
				}
			}
		}
	}
	return rows, e
}
func (s *Store) Report(ctx context.Context, a Actor, kind, from, to string) (any, error) {
	if from == "" {
		from = "2000-01-01"
	}
	now := time.Now()
	var timezone, today, yesterday string
	if to == "" || kind == "dashboard" {
		var err error
		timezone, err = s.companyTimezone(ctx, a.TenantID)
		if err != nil {
			return nil, err
		}
		today, yesterday, err = companyReportDates(now, timezone)
		if err != nil {
			return nil, err
		}
	}
	if to == "" {
		to = today
	}
	if _, e := time.Parse("2006-01-02", from); e != nil {
		return nil, invalid("تاريخ البداية غير صالح")
	}
	if _, e := time.Parse("2006-01-02", to); e != nil {
		return nil, invalid("تاريخ النهاية غير صالح")
	}
	if from > to {
		return nil, invalid("نطاق التاريخ غير صالح")
	}
	if !costAccess(a.Role) && kind != "stock" && kind != "dashboard" {
		return nil, ErrForbidden
	}
	switch kind {
	case "trial-balance":
		return s.Query(ctx, "SELECT r.code,r.name,COALESCE(SUM(l.debit),0) debit,COALESCE(SUM(l.credit),0) credit,COALESCE(SUM(l.debit-l.credit),0) balance FROM resources r LEFT JOIN ledger l ON l.tenant_id=r.tenant_id AND l.account=r.code AND l.date BETWEEN ? AND ? WHERE r.tenant_id=? AND r.kind='accounts' GROUP BY r.id ORDER BY r.code", from, to, a.TenantID)
	case "ledger":
		return s.Query(ctx, "SELECT l.*,d.number FROM ledger l JOIN documents d ON d.id=l.document_id AND d.tenant_id=l.tenant_id WHERE l.tenant_id=? AND l.date BETWEEN ? AND ? ORDER BY l.id DESC LIMIT 1000", a.TenantID, from, to)
	case "stock":
		q := "SELECT s.product_id,p.code,p.name,s.warehouse_id,COALESCE(w.name,'بالطريق') warehouse,s.quantity,JSON_UNQUOTE(JSON_EXTRACT(p.data,'$.reorder_level')) reorder_level FROM stocks s JOIN resources p ON p.id=s.product_id AND p.tenant_id=s.tenant_id LEFT JOIN resources w ON w.id=s.warehouse_id AND w.tenant_id=s.tenant_id WHERE s.tenant_id=? ORDER BY p.name,s.warehouse_id"
		return s.Query(ctx, q, a.TenantID)
	case "valuation":
		return s.Query(ctx, "SELECT b.product_id,r.code,r.name,b.quantity,b.value,IF(b.quantity=0,0,b.value/b.quantity) average_cost FROM product_balances b JOIN resources r ON r.id=b.product_id AND r.tenant_id=b.tenant_id WHERE b.tenant_id=?", a.TenantID)
	case "movements":
		return s.Query(ctx, "SELECT m.*,r.name,d.number FROM movements m JOIN resources r ON r.id=m.product_id AND r.tenant_id=m.tenant_id JOIN documents d ON d.id=m.document_id AND d.tenant_id=m.tenant_id WHERE m.tenant_id=? AND m.date BETWEEN ? AND ? ORDER BY m.id DESC LIMIT 1000", a.TenantID, from, to)
	case "receivables":
		return s.Query(ctx, "SELECT r.id,r.name,COALESCE(SUM(l.debit-l.credit),0) balance FROM resources r LEFT JOIN ledger l ON l.tenant_id=r.tenant_id AND l.party_id=r.id AND l.account='1100' AND l.date<=? WHERE r.tenant_id=? AND r.kind='parties' GROUP BY r.id", to, a.TenantID)
	case "payables":
		return s.Query(ctx, "SELECT r.id,r.name,COALESCE(SUM(l.credit-l.debit),0) balance FROM resources r LEFT JOIN ledger l ON l.tenant_id=r.tenant_id AND l.party_id=r.id AND l.account='2000' AND l.date<=? WHERE r.tenant_id=? AND r.kind='parties' GROUP BY r.id", to, a.TenantID)
	case "aging":
		return s.Query(ctx, "SELECT id,number,party_id,date,JSON_UNQUOTE(JSON_EXTRACT(data,'$.due_date')) due_date,total-paid-credited outstanding,DATEDIFF(?,COALESCE(NULLIF(JSON_UNQUOTE(JSON_EXTRACT(data,'$.due_date')),''),date)) days_overdue FROM documents WHERE tenant_id=? AND status='posted' AND kind IN ('sale','purchase','bill') AND date<=? AND total-paid-credited>0 ORDER BY date", to, a.TenantID, to)
	case "profit-loss":
		return s.Query(ctx, "SELECT account,SUM(credit-debit) result FROM ledger WHERE tenant_id=? AND date BETWEEN ? AND ? AND LEFT(account,1) IN ('4','5','6','7') GROUP BY account ORDER BY account", a.TenantID, from, to)
	case "balance-sheet":
		return s.Query(ctx, "SELECT account,SUM(debit-credit) balance FROM ledger WHERE tenant_id=? AND date<=? GROUP BY account ORDER BY account", a.TenantID, to)
	case "tax":
		return s.Query(ctx, "SELECT account,SUM(debit) debit,SUM(credit) credit FROM ledger WHERE tenant_id=? AND date BETWEEN ? AND ? AND account IN ('1300','2100') GROUP BY account", a.TenantID, from, to)
	case "reconciliation":
		return s.Query(ctx, "SELECT (SELECT COALESCE(SUM(value),0) FROM product_balances WHERE tenant_id=?) inventory_value,(SELECT COALESCE(SUM(debit-credit),0) FROM ledger WHERE tenant_id=? AND account='1200') inventory_ledger,(SELECT COALESCE(SUM(debit-credit),0) FROM ledger WHERE tenant_id=?) ledger_difference", a.TenantID, a.TenantID, a.TenantID)
	case "dashboard":
		rows, e := s.Query(ctx, "SELECT COALESCE(SUM(CASE WHEN account='4000' THEN credit-debit ELSE 0 END),0) sales,COALESCE(SUM(CASE WHEN account IN ('1000','1010') THEN debit ELSE 0 END),0) collections,COALESCE(SUM(CASE WHEN account='5000' THEN debit-credit ELSE 0 END),0) cost FROM ledger WHERE tenant_id=? AND date BETWEEN ? AND ?", a.TenantID, from, to)
		if e != nil {
			return nil, e
		}
		m := rows[0]
		b, e := s.Query(ctx, "SELECT COALESCE(SUM(CASE WHEN account='1100' THEN debit-credit ELSE 0 END),0) receivables,COALESCE(SUM(CASE WHEN account='2000' THEN credit-debit ELSE 0 END),0) payables FROM ledger WHERE tenant_id=?", a.TenantID)
		if e != nil {
			return nil, e
		}
		for k, v := range b[0] {
			m[k] = v
		}
		if costAccess(a.Role) {
			m["gross_profit"] = money(D(fmt.Sprint(m["sales"])).Sub(D(fmt.Sprint(m["cost"]))))
		} else {
			delete(m, "cost")
		}
		m["series"], e = s.Query(ctx, "SELECT date, SUM(CASE WHEN account='4000' THEN credit-debit ELSE 0 END) sales,SUM(CASE WHEN account IN ('1000','1010') THEN debit ELSE 0 END) collections FROM ledger WHERE tenant_id=? AND date BETWEEN ? AND ? GROUP BY date ORDER BY date", a.TenantID, from, to)
		if e != nil {
			return nil, e
		}
		current, e := s.dashboardDay(ctx, a, today)
		if e != nil {
			return nil, e
		}
		previous, e := s.dashboardDay(ctx, a, yesterday)
		if e != nil {
			return nil, e
		}
		m["timezone"] = timezone
		m["today"] = current
		m["yesterday"] = previous
		m["change"] = current.changeFrom(previous)
		m["updated_at"] = now.UTC().Format(time.RFC3339)
		return m, nil
	default:
		return nil, ErrNotFound
	}
}
func (s *Store) CancelDraft(ctx context.Context, a Actor, id int64) error {
	return s.write(ctx, a, func(tx *sql.Tx) error {
		d, e := document(tx, a.TenantID, id)
		if e != nil {
			return e
		}
		if !allowed(a.Role, d.Kind) {
			return ErrForbidden
		}
		if d.Status != "draft" {
			return conflict("لا يمكن إلغاء مستند مرحل؛ استخدم مستند تصحيح مرتبط")
		}
		if _, e = tx.Exec("UPDATE documents SET status='cancelled' WHERE tenant_id=? AND id=?", a.TenantID, id); e != nil {
			return e
		}
		return audit(tx, a, "document.cancel", id, map[string]string{"kind": d.Kind})
	})
}
func parseID(s string) int64 { id, _ := strconv.ParseInt(s, 10, 64); return id }
