package daftar

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	_ "github.com/go-sql-driver/mysql"
	"strings"
	"time"
)

//go:embed schema.sql
var schema string

type Store struct{ DB *sql.DB }

func Open(dsn string) (*Store, error) {
	db, e := sql.Open("mysql", dsn)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(3 * time.Minute)
	s := &Store{db}
	return s, db.Ping()
}
func (s *Store) Migrate(ctx context.Context) error {
	for _, q := range strings.Split(schema, ";") {
		if strings.TrimSpace(q) != "" {
			if _, e := s.DB.ExecContext(ctx, q); e != nil {
				return e
			}
		}
	}
	return nil
}
func (s *Store) write(ctx context.Context, a Actor, fn func(*sql.Tx) error) error {
	tx, e := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var id int64
	if e = tx.QueryRowContext(ctx, "SELECT id FROM tenants WHERE id=? FOR UPDATE", a.TenantID).Scan(&id); e != nil {
		return ErrNotFound
	}
	if e = fn(tx); e != nil {
		return e
	}
	return tx.Commit()
}
func audit(tx *sql.Tx, a Actor, action string, id int64, detail any) error {
	_, e := tx.Exec("INSERT INTO audit(tenant_id,user_id,action,entity_id,detail) VALUES(?,?,?,?,?)", a.TenantID, a.UserID, action, id, jsonBytes(detail))
	return e
}
func resource(tx *sql.Tx, tenant, id int64, kind string) (Resource, error) {
	var r Resource
	var b []byte
	e := tx.QueryRow("SELECT id,kind,code,name,active,data FROM resources WHERE tenant_id=? AND id=? AND kind=?", tenant, id, kind).Scan(&r.ID, &r.Kind, &r.Code, &r.Name, &r.Active, &b)
	if e == sql.ErrNoRows {
		return r, ErrNotFound
	}
	if e == nil {
		e = json.Unmarshal(b, &r.Data)
	}
	return r, e
}
func document(tx *sql.Tx, tenant, id int64) (Document, error) {
	var d Document
	var b []byte
	var number sql.NullString
	e := tx.QueryRow("SELECT id,number,status,data,total,paid,credited FROM documents WHERE tenant_id=? AND id=?", tenant, id).Scan(&d.ID, &number, &d.Status, &b, &d.Total, &d.Paid, &d.Credited)
	if e == sql.ErrNoRows {
		return d, ErrNotFound
	}
	if e != nil {
		return d, e
	}
	status, total, paid, credited := d.Status, d.Total, d.Paid, d.Credited
	e = json.Unmarshal(b, &d)
	d.ID = id
	d.Number = number.String
	d.Status = status
	d.Total = total
	d.Paid = paid
	d.Credited = credited
	return d, e
}
func (s *Store) Resources(ctx context.Context, a Actor, kind string) ([]Resource, error) {
	rows, e := s.DB.QueryContext(ctx, "SELECT id,kind,code,name,active,data FROM resources WHERE tenant_id=? AND kind=? ORDER BY id DESC LIMIT 1000", a.TenantID, kind)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := []Resource{}
	for rows.Next() {
		var r Resource
		var b []byte
		if e = rows.Scan(&r.ID, &r.Kind, &r.Code, &r.Name, &r.Active, &b); e != nil {
			return nil, e
		}
		if e = json.Unmarshal(b, &r.Data); e != nil {
			return nil, e
		}
		result = append(result, r)
	}
	return result, rows.Err()
}
func (s *Store) SaveResource(ctx context.Context, a Actor, r Resource) (Resource, error) {
	action := r.Kind
	if action != "products" && action != "parties" {
		action = "resources"
	}
	if !allowed(a.Role, action) {
		return r, ErrForbidden
	}
	e := s.write(ctx, a, func(tx *sql.Tx) error {
		if r.Name == "" || len(r.Name) > 190 || r.Code == "" || len(r.Code) > 100 {
			return invalid("الاسم والكود مطلوبان وبطول مناسب")
		}
		if r.Data == nil {
			r.Data = map[string]any{}
		}
		switch r.Kind {
		case "products":
			for _, k := range []string{"retail_price", "wholesale_price", "tax", "reorder_level"} {
				if _, e := number(str(r.Data, k), false, 6); e != nil {
					return e
				}
			}
			if D(str(r.Data, "tax")).GreaterThan(D("100")) {
				return invalid("نسبة الضريبة غير صالحة")
			}
			if str(r.Data, "type") == "" {
				r.Data["type"] = "stock"
			}
			if str(r.Data, "type") != "stock" && str(r.Data, "type") != "service" {
				return invalid("نوع المنتج غير صالح")
			}
			if str(r.Data, "unit") == "" {
				r.Data["unit"] = "قطعة"
			}
			if b := str(r.Data, "barcode"); b != "" {
				var n int
				if e := tx.QueryRow("SELECT COUNT(*) FROM resources WHERE tenant_id=? AND kind='products' AND JSON_UNQUOTE(JSON_EXTRACT(data,'$.barcode'))=? AND id<>?", a.TenantID, b, r.ID).Scan(&n); e != nil {
					return e
				}
				if n > 0 {
					return conflict("الباركود مستخدم")
				}
			}
			if r.ID != 0 {
				old, e := resource(tx, a.TenantID, r.ID, r.Kind)
				if e != nil {
					return e
				}
				var n int
				if e = tx.QueryRow("SELECT COUNT(*) FROM movements WHERE tenant_id=? AND product_id=?", a.TenantID, r.ID).Scan(&n); e != nil {
					return e
				}
				if n > 0 && (str(old.Data, "unit") != str(r.Data, "unit") || str(old.Data, "type") != str(r.Data, "type")) {
					return conflict("لا يمكن تغيير وحدة أو نوع منتج له حركة")
				}
			}
		case "warehouses":
			if e := validateWarehouseBranch(tx, a.TenantID, &r); e != nil {
				return e
			}
			if r.ID > 0 && !r.Active {
				var n int
				if e := tx.QueryRow("SELECT COUNT(*) FROM stocks WHERE tenant_id=? AND warehouse_id=? AND quantity<>0", a.TenantID, r.ID).Scan(&n); e != nil {
					return e
				}
				if n > 0 {
					return conflict("المخزن به رصيد")
				}
			}
		case "parties":
			if strings.EqualFold(r.Code, posWalkInCode) || str(r.Data, "system_walk_in") != "" {
				return invalid("بيانات العميل النقدي يديرها نظام الكاشير")
			}
			if r.ID > 0 {
				old, e := resource(tx, a.TenantID, r.ID, r.Kind)
				if e != nil {
					return e
				}
				if str(old.Data, "system_walk_in") == "true" {
					return invalid("بيانات العميل النقدي يديرها نظام الكاشير")
				}
			}
			if str(r.Data, "type") != "customer" && str(r.Data, "type") != "supplier" && str(r.Data, "type") != "both" {
				return invalid("اختر نوع الطرف")
			}
			if _, e := number(str(r.Data, "credit_limit"), false, 2); e != nil {
				return e
			}
		case "accounts":
			if r.ID > 0 {
				return conflict("حسابات الدليل ثابتة بعد الإنشاء؛ أنشئ حسابًا جديدًا")
			}
			if !strings.HasPrefix(r.Code, "6") && !strings.HasPrefix(r.Code, "7") {
				return invalid("الحسابات المخصصة للمصروفات تبدأ بـ6 أو 7")
			}
		case "branches":
			if e := validateBranchUpdate(tx, a.TenantID, r); e != nil {
				return e
			}
		default:
			return invalid("نوع سجل غير مدعوم")
		}
		if r.ID == 0 {
			if e := checkQuota(tx, a.TenantID, r.Kind); e != nil {
				return e
			}
			res, e := tx.Exec("INSERT INTO resources(tenant_id,kind,code,name,active,data) VALUES(?,?,?,?,?,?)", a.TenantID, r.Kind, r.Code, r.Name, r.Active, jsonBytes(r.Data))
			if e != nil {
				return mapDBError(e)
			}
			r.ID, _ = res.LastInsertId()
		} else {
			res, e := tx.Exec("UPDATE resources SET code=?,name=?,active=?,data=? WHERE tenant_id=? AND id=? AND kind=?", r.Code, r.Name, r.Active, jsonBytes(r.Data), a.TenantID, r.ID, r.Kind)
			if e != nil {
				return mapDBError(e)
			}
			n, _ := res.RowsAffected()
			if n == 0 {
				if _, e = resource(tx, a.TenantID, r.ID, r.Kind); e != nil {
					return e
				}
			}
		}
		return audit(tx, a, "resource.save", r.ID, r)
	})
	return r, e
}
func mapDBError(e error) error {
	if strings.Contains(e.Error(), "Duplicate entry") {
		return conflict("الكود أو المرجع موجود بالفعل")
	}
	return e
}
func checkQuota(tx *sql.Tx, tenant int64, kind string, batchSize ...int) error {
	var plan, status string
	var end time.Time
	if e := tx.QueryRow("SELECT plan,status,trial_ends FROM tenants WHERE id=?", tenant).Scan(&plan, &status, &end); e != nil {
		return e
	}
	if status == "suspended" || status == "expired" || (status == "trial" && time.Now().After(end)) {
		return &APIError{402, "subscription", "الاشتراك للقراءة والتصدير؛ يلزم تجديده لإضافة عمليات"}
	}
	limits := map[string]int{"products": 500, "warehouses": 2, "members": 3}
	if plan == "growth" {
		limits = map[string]int{"products": 10000, "warehouses": 10, "members": 20}
	}
	if plan == "professional" {
		limits = map[string]int{"products": 50000, "warehouses": 50, "members": 100}
	}
	limit, ok := limits[kind]
	if !ok {
		return nil
	}
	var n int
	var e error
	if kind == "members" {
		e = tx.QueryRow("SELECT COUNT(*) FROM memberships WHERE tenant_id=?", tenant).Scan(&n)
	} else {
		e = tx.QueryRow("SELECT COUNT(*) FROM resources WHERE tenant_id=? AND kind=?", tenant, kind).Scan(&n)
	}
	if e != nil {
		return e
	}
	additions := 1
	if len(batchSize) > 0 {
		additions = batchSize[0]
	}
	if n+additions > limit {
		return conflict(fmt.Sprintf("تم بلوغ حد الباقة: %d", limit))
	}
	return nil
}
