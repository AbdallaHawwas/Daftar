package daftar

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/shopspring/decimal"
	"strings"
	"time"
)

func (s *Store) SaveDraft(ctx context.Context, a Actor, d Document, key string) (Document, error) {
	if !allowed(a.Role, d.Kind) {
		return d, ErrForbidden
	}
	if len(key) < 8 || len(key) > 100 || strings.HasPrefix(strings.ToUpper(key), "POS:") {
		return d, invalid("مفتاح منع التكرار مطلوب (8–100 حرف)")
	}
	if e := validateDate(d.Date); e != nil {
		return d, e
	}
	if len(d.Lines) > 200 {
		return d, invalid("الحد الأقصى 200 سطر")
	}
	d.ID = 0
	d.Number = ""
	d.Status = "draft"
	d.Total = "0.00"
	d.Paid = "0.00"
	d.Credited = "0.00"
	sum := sha256.Sum256(jsonBytes(d))
	hash := hex.EncodeToString(sum[:])
	e := s.write(ctx, a, func(tx *sql.Tx) error {
		var existing int64
		var h string
		e := tx.QueryRow("SELECT id,request_hash FROM documents WHERE tenant_id=? AND request_key=?", a.TenantID, key).Scan(&existing, &h)
		if e == nil {
			if h != hash {
				return conflict("مفتاح التكرار مستخدم لطلب مختلف")
			}
			d, e = document(tx, a.TenantID, existing)
			return e
		}
		if e != sql.ErrNoRows {
			return e
		}
		if e = checkQuota(tx, a.TenantID, "documents"); e != nil && d.Kind != "sale_return" && d.Kind != "purchase_return" && d.Kind != "refund" {
			return e
		}
		res, e := tx.Exec("INSERT INTO documents(tenant_id,kind,date,party_id,warehouse_id,reference_id,data,request_key,request_hash,created_by) VALUES(?,?,?,?,?,?,?,?,?,?)", a.TenantID, d.Kind, d.Date, d.PartyID, d.WarehouseID, d.ReferenceID, jsonBytes(d), key, hash, a.UserID)
		if e != nil {
			return e
		}
		d.ID, _ = res.LastInsertId()
		return audit(tx, a, "document.draft", d.ID, map[string]any{"kind": d.Kind})
	})
	return d, e
}
func (s *Store) Post(ctx context.Context, a Actor, id int64) (Document, error) {
	var d Document
	e := s.write(ctx, a, func(tx *sql.Tx) error {
		var e error
		d, e = document(tx, a.TenantID, id)
		if e != nil {
			return e
		}
		if !allowed(a.Role, d.Kind) {
			return ErrForbidden
		}
		if d.Status == "posted" {
			return nil
		}
		if d.Status != "draft" {
			return conflict("المستند غير قابل للترحيل")
		}
		if e = checkQuota(tx, a.TenantID, "documents"); e != nil && d.Kind != "sale_return" && d.Kind != "purchase_return" && d.Kind != "refund" {
			return e
		}
		return post(tx, a, &d)
	})
	return d, e
}
func post(tx *sql.Tx, a Actor, d *Document) error {
	return postWithSaleCollected(tx, a, d, decimal.Zero)
}

func postWithSaleCollected(tx *sql.Tx, a Actor, d *Document, collected decimal.Decimal) error {
	var closed, stockDate sql.NullString
	if e := tx.QueryRow("SELECT name,currency,closed_through,stock_date FROM tenants WHERE id=?", a.TenantID).Scan(&d.CompanyName, &d.Currency, &closed, &stockDate); e != nil {
		return e
	}
	if closed.Valid && d.Date <= closed.String[:10] {
		return conflict("الفترة المالية مغلقة")
	}
	moving := strings.Contains(",sale,purchase,opening,receipt,sale_return,purchase_return,adjustment,transfer,transfer_receive,", ","+d.Kind+",")
	if moving && stockDate.Valid && d.Date < stockDate.String[:10] {
		return conflict("تاريخ الحركة أقدم من آخر حركة مخزون؛ استخدم تاريخًا حاليًا")
	}
	if d.PartyID > 0 {
		p, e := resource(tx, a.TenantID, d.PartyID, "parties")
		if e != nil {
			return e
		}
		if !p.Active {
			return invalid("الطرف موقوف")
		}
		d.PartyName = p.Name
		typ := str(p.Data, "type")
		if (d.Kind == "sale" || d.Kind == "payment_in") && typ != "customer" && typ != "both" {
			return invalid("الطرف ليس عميلًا")
		}
		if strings.Contains(",purchase,purchase_order,receipt,bill,payment_out,", ","+d.Kind+",") && typ != "supplier" && typ != "both" {
			return invalid("الطرف ليس موردًا")
		}
	}
	if strings.Contains(",sale,purchase,purchase_order,receipt,bill,sale_return,purchase_return,payment_in,payment_out,refund,", ","+d.Kind+",") && d.PartyID == 0 {
		return invalid("يجب تحديد العميل أو المورد")
	}
	entries := []Entry{}
	add := func(account string, dr, cr decimal.Decimal, party int64) {
		if !dr.IsZero() || !cr.IsZero() {
			entries = append(entries, Entry{account, money(dr), money(cr), party})
		}
	}
	net, tax, totalCost := decimal.Zero, decimal.Zero, decimal.Zero
	if d.Kind == "journal" {
		if len(d.Lines) < 2 || d.Note == "" {
			return invalid("القيد يحتاج سطرين وسببًا")
		}
		for _, l := range d.Lines {
			if !strings.HasPrefix(l.Account, "6") && !strings.HasPrefix(l.Account, "7") && l.Account != "3000" && l.Account != "1000" && l.Account != "1010" {
				return invalid("الحساب الرقابي لا يقبل قيودًا يدوية")
			}
			entries = append(entries, Entry{l.Account, l.Debit, l.Credit, 0})
		}
		d.Total = "0.00"
	} else if d.Kind == "payment_in" || d.Kind == "payment_out" || d.Kind == "refund" {
		amount, e := number(d.Amount, true, 2)
		if e != nil {
			return e
		}
		account := d.CashAccount
		if account == "" {
			account = "1000"
		}
		if account != "1000" && account != "1010" {
			return invalid("اختر خزينة أو بنكًا")
		}
		sum := decimal.Zero
		seen := map[int64]bool{}
		for _, al := range d.Allocations {
			if seen[al.InvoiceID] {
				return invalid("الفاتورة مكررة في التخصيص")
			}
			seen[al.InvoiceID] = true
			v, e := number(al.Amount, true, 2)
			if e != nil {
				return e
			}
			inv, e := document(tx, a.TenantID, al.InvoiceID)
			if e != nil {
				return e
			}
			want := "sale"
			if d.Kind == "payment_out" {
				want = "purchase"
			}
			if inv.Status != "posted" || inv.PartyID != d.PartyID || (inv.Kind != want && !(want == "purchase" && inv.Kind == "bill")) {
				return invalid("لا يمكن تخصيص الدفعة لهذا المستند")
			}
			if d.Kind == "refund" {
				return invalid("رد النقد يتم على رصيد العميل الدائن دون تخصيص")
			}
			if v.GreaterThan(D(inv.Total).Sub(D(inv.Paid)).Sub(D(inv.Credited))) {
				return conflict("التخصيص أكبر من المستحق")
			}
			if _, e = tx.Exec("UPDATE documents SET paid=paid+? WHERE tenant_id=? AND id=?", money(v), a.TenantID, inv.ID); e != nil {
				return e
			}
			if _, e = tx.Exec("INSERT INTO allocations VALUES(?,?,?,?)", a.TenantID, d.ID, inv.ID, money(v)); e != nil {
				return e
			}
			sum = sum.Add(v)
		}
		if sum.GreaterThan(amount) {
			return invalid("التخصيص أكبر من الدفعة")
		}
		if d.Kind == "refund" {
			var bal string
			if e = tx.QueryRow("SELECT COALESCE(SUM(credit-debit),0) FROM ledger WHERE tenant_id=? AND party_id=? AND account='1100'", a.TenantID, d.PartyID).Scan(&bal); e != nil {
				return e
			}
			if amount.GreaterThan(D(bal)) {
				return conflict("لا يوجد رصيد دائن كافٍ للرد")
			}
			add("1100", amount, decimal.Zero, d.PartyID)
			add(account, decimal.Zero, amount, 0)
		} else if d.Kind == "payment_in" {
			add(account, amount, decimal.Zero, 0)
			add("1100", decimal.Zero, amount, d.PartyID)
		} else {
			add("2000", sum, decimal.Zero, d.PartyID)
			add("1150", amount.Sub(sum), decimal.Zero, d.PartyID)
			add(account, decimal.Zero, amount, 0)
		}
		d.Total = money(amount)
	} else {
		if len(d.Lines) == 0 {
			return invalid("أضف سطرًا واحدًا على الأقل")
		}
		var ref Document
		var e error
		linked := strings.Contains(",sale_return,purchase_return,bill,transfer_receive,", ","+d.Kind+",") || d.ReferenceID > 0
		used := map[int]decimal.Decimal{}
		if linked {
			ref, e = document(tx, a.TenantID, d.ReferenceID)
			if e != nil {
				return e
			}
			if ref.Status != "posted" {
				return invalid("المستند المرجعي غير مرحل")
			}
			if d.PartyID != ref.PartyID {
				return invalid("طرف المستند مختلف عن الأصل")
			}
			want := map[string]string{"sale_return": "sale", "purchase_return": "purchase", "bill": "receipt", "receipt": "purchase_order", "transfer_receive": "transfer"}
			if w := want[d.Kind]; w != "" && ref.Kind != w && !(d.Kind == "purchase_return" && ref.Kind == "bill") {
				return invalid("نوع المستند المرجعي غير صحيح")
			}
			used, e = referencedQuantities(tx, a.TenantID, d.ReferenceID, d.Kind)
			if e != nil {
				return e
			}
		}
		for i := range d.Lines {
			l := &d.Lines[i]
			q, e := number(l.Quantity, true, 6)
			if e != nil {
				return e
			}
			factor := decimal.NewFromInt(1)
			unit := l.Unit
			var p Resource
			stock := false
			if d.Kind != "expense" {
				p, e = resource(tx, a.TenantID, l.ProductID, "products")
				if e != nil {
					return e
				}
				if !p.Active && d.Kind != "sale_return" && d.Kind != "purchase_return" {
					return invalid("المنتج موقوف")
				}
				stock = str(p.Data, "type") != "service"
				l.Name = p.Name
				l.SKU = p.Code
				if unit == "" {
					unit = str(p.Data, "unit")
				}
				if unit != str(p.Data, "unit") {
					units, _ := p.Data["units"].(map[string]any)
					f := str(units, unit)
					if f == "" {
						return invalid("وحدة المنتج غير معروفة")
					}
					factor, e = number(f, true, 6)
					if e != nil {
						return e
					}
				}
				l.Unit = unit
				l.Factor = qty(factor)
			}
			base := q.Mul(factor)
			if !base.Equal(base.Round(6)) {
				return invalid("دقة كمية الوحدة أكبر من المسموح")
			}
			if str(p.Data, "integer_only") == "true" && !base.Equal(base.Truncate(0)) {
				return invalid("المنتج لا يقبل كسر وحدة")
			}
			l.BaseQuantity = qty(base)
			price, e := number(l.Price, false, 6)
			if e != nil {
				return e
			}
			discount, e := number(l.Discount, false, 2)
			if e != nil {
				return e
			}
			rate, e := number(l.Tax, false, 6)
			if e != nil || rate.GreaterThan(D("100")) {
				return invalid("الضريبة غير صالحة")
			}
			l.TaxInclusive = false
			var origin Line
			if linked {
				if l.OriginLine < 0 || l.OriginLine >= len(ref.Lines) {
					return invalid("سطر المرجع غير صحيح")
				}
				origin = ref.Lines[l.OriginLine]
				if origin.ProductID != l.ProductID || origin.Unit != l.Unit {
					return invalid("المنتج أو الوحدة مختلف عن الأصل")
				}
				if used[l.OriginLine].Add(q).GreaterThan(D(origin.Quantity)) {
					return conflict("الكمية تتجاوز المتبقي من المرجع")
				}
				used[l.OriginLine] = used[l.OriginLine].Add(q)
				if d.Kind != "receipt" {
					price = D(origin.Price)
					rate = D(origin.Tax)
					discount = D(origin.Discount).Mul(q).Div(D(origin.Quantity)).Round(2)
					l.Price = origin.Price
					l.Tax = origin.Tax
					l.TaxInclusive = origin.TaxInclusive
					l.Discount = money(discount)
				}
			}
			if d.Kind == "sale" {
				rate = D(str(p.Data, "tax"))
				l.Tax = rate.String()
				l.TaxInclusive = str(p.Data, "price_includes_tax") == "true"
				if a.Role == "sales" {
					if !price.Equal(D(str(p.Data, "retail_price"))) && !price.Equal(D(str(p.Data, "wholesale_price"))) {
						return ErrForbidden
					}
					if discount.IsPositive() {
						return ErrForbidden
					}
				}
			}
			n := q.Mul(price).Round(2).Sub(discount)
			if n.IsNegative() {
				return invalid("الخصم أكبر من قيمة السطر")
			}
			n, t := lineAmounts(n, rate, l.TaxInclusive)
			l.Net = money(n)
			l.TaxAmount = money(t)
			net = net.Add(n)
			tax = tax.Add(t)
			cost := decimal.Zero
			if stock && moving {
				w := d.WarehouseID
				delta := base
				var fixed *decimal.Decimal
				switch d.Kind {
				case "opening", "purchase", "receipt":
					v := n
					fixed = &v
				case "sale", "purchase_return", "transfer":
					delta = base.Neg()
				case "sale_return":
					v := D(origin.Cost).Mul(q).Div(D(origin.Quantity)).Round(2)
					if q.Equal(D(origin.Quantity)) {
						v = D(origin.Cost)
					}
					fixed = &v
				case "adjustment":
					if d.Note == "" {
						return invalid("سبب التسوية مطلوب")
					}
					if l.Account == "decrease" {
						delta = base.Neg()
					} else {
						v := n
						fixed = &v
					}
				case "transfer_receive":
					if d.WarehouseID != ref.DestinationID {
						return invalid("مخزن الاستلام مختلف عن وجهة التحويل")
					}
					if _, e = moveStock(tx, a, d, l.ProductID, 0, base.Neg(), nil, false); e != nil {
						return e
					}
				}
				company := d.Kind != "transfer" && d.Kind != "transfer_receive"
				cost, e = moveStock(tx, a, d, l.ProductID, w, delta, fixed, company)
				if e != nil {
					return e
				}
				if d.Kind == "transfer" {
					if d.DestinationID == w {
						return invalid("المصدر والوجهة متطابقان")
					}
					dest, e := resource(tx, a.TenantID, d.DestinationID, "warehouses")
					if e != nil || !dest.Active {
						return invalid("مخزن الوجهة غير صالح")
					}
					if _, e = moveStock(tx, a, d, l.ProductID, 0, base, nil, false); e != nil {
						return e
					}
				}
			}
			l.Cost = money(cost)
			totalCost = totalCost.Add(cost)
			if d.Kind == "expense" {
				if !strings.HasPrefix(l.Account, "6") && !strings.HasPrefix(l.Account, "7") {
					return invalid("اختر حساب مصروف")
				}
				add(l.Account, n, decimal.Zero, 0)
			}
		}
		total := net.Add(tax)
		d.Total = money(total)
		switch d.Kind {
		case "sale":
			p, e := resource(tx, a.TenantID, d.PartyID, "parties")
			if e != nil {
				return e
			}
			limit := D(str(p.Data, "credit_limit"))
			if limit.IsPositive() {
				var bal string
				if e = tx.QueryRow("SELECT COALESCE(SUM(debit-credit),0) FROM ledger WHERE tenant_id=? AND party_id=? AND account='1100'", a.TenantID, d.PartyID).Scan(&bal); e != nil {
					return e
				}
				if D(bal).Add(total).Sub(collected).GreaterThan(limit) {
					return conflict("تم تجاوز حد الائتمان")
				}
			}
			add("1100", total, decimal.Zero, d.PartyID)
			add("4000", decimal.Zero, net, 0)
			add("2100", decimal.Zero, tax, 0)
			add("5000", totalCost, decimal.Zero, 0)
			add("1200", decimal.Zero, totalCost, 0)
		case "purchase":
			add("1200", totalCost, decimal.Zero, 0)
			if !totalCost.Equal(net) {
				return invalid("استخدم مستند مصروف للخدمات")
			}
			add("1300", tax, decimal.Zero, 0)
			add("2000", decimal.Zero, total, d.PartyID)
		case "receipt":
			if !totalCost.Equal(net) {
				return invalid("الاستلام للمنتجات المخزنية فقط")
			}
			add("1200", net, decimal.Zero, 0)
			add("2050", decimal.Zero, net, d.PartyID)
			d.Total = money(net)
		case "bill":
			add("2050", net, decimal.Zero, d.PartyID)
			add("1300", tax, decimal.Zero, 0)
			add("2000", decimal.Zero, total, d.PartyID)
			if d.SupplierNumber == "" {
				return invalid("رقم فاتورة المورد مطلوب")
			}
			var n int
			if e = tx.QueryRow("SELECT COUNT(*) FROM documents WHERE tenant_id=? AND party_id=? AND kind IN ('bill','purchase') AND status='posted' AND YEAR(date)=YEAR(?) AND JSON_UNQUOTE(JSON_EXTRACT(data,'$.supplier_number'))=?", a.TenantID, d.PartyID, d.Date, d.SupplierNumber).Scan(&n); e != nil {
				return e
			}
			if n > 0 {
				return conflict("رقم فاتورة المورد مكرر")
			}
		case "sale_return":
			add("4000", net, decimal.Zero, 0)
			add("2100", tax, decimal.Zero, 0)
			add("1100", decimal.Zero, total, d.PartyID)
			add("1200", totalCost, decimal.Zero, 0)
			add("5000", decimal.Zero, totalCost, 0)
			if _, e = tx.Exec("UPDATE documents SET credited=credited+? WHERE tenant_id=? AND id=?", money(total), a.TenantID, ref.ID); e != nil {
				return e
			}
		case "purchase_return":
			add("2000", total, decimal.Zero, d.PartyID)
			add("1300", decimal.Zero, tax, 0)
			add("1200", decimal.Zero, totalCost, 0)
			diff := totalCost.Sub(net)
			if diff.IsPositive() {
				add("6000", diff, decimal.Zero, 0)
			} else {
				add("6000", decimal.Zero, diff.Neg(), 0)
			}
			if _, e = tx.Exec("UPDATE documents SET credited=credited+? WHERE tenant_id=? AND id=?", money(total), a.TenantID, ref.ID); e != nil {
				return e
			}
		case "opening":
			if d.Note == "" {
				return invalid("مرجع الرصيد الافتتاحي مطلوب")
			}
			add("1200", totalCost, decimal.Zero, 0)
			add("3000", decimal.Zero, totalCost, 0)
		case "adjustment":
			for _, l := range d.Lines {
				v := D(l.Cost)
				if l.Account == "decrease" {
					add("6000", v, decimal.Zero, 0)
					add("1200", decimal.Zero, v, 0)
				} else {
					add("1200", v, decimal.Zero, 0)
					add("6000", decimal.Zero, v, 0)
				}
			}
		case "expense":
			add("1300", tax, decimal.Zero, 0)
			account := d.CashAccount
			if account == "" {
				account = "1000"
			}
			if account != "1000" && account != "1010" {
				return invalid("اختر خزينة أو بنك")
			}
			add(account, decimal.Zero, total, 0)
		case "purchase_order", "transfer", "transfer_receive":
		default:
			return invalid("نوع المستند غير مدعوم")
		}
	}
	if len(entries) > 0 {
		if e := checkBalanced(entries); e != nil {
			return e
		}
		for _, en := range entries {
			var n int
			if e := tx.QueryRow("SELECT COUNT(*) FROM resources WHERE tenant_id=? AND kind='accounts' AND code=? AND active=1", a.TenantID, en.Account).Scan(&n); e != nil {
				return e
			}
			if n != 1 {
				return invalid("حساب غير موجود: " + en.Account)
			}
			if _, e := tx.Exec("INSERT INTO ledger(tenant_id,document_id,account,party_id,debit,credit,date) VALUES(?,?,?,?,?,?,?)", a.TenantID, d.ID, en.Account, en.PartyID, money(D(en.Debit)), money(D(en.Credit)), d.Date); e != nil {
				return e
			}
		}
	}
	if _, e := tx.Exec("UPDATE tenants SET sequence=sequence+1 WHERE id=?", a.TenantID); e != nil {
		return e
	}
	var seq int64
	if e := tx.QueryRow("SELECT sequence FROM tenants WHERE id=?", a.TenantID).Scan(&seq); e != nil {
		return e
	}
	d.Number = fmt.Sprintf("%s-%06d", strings.ToUpper(d.Kind), seq)
	d.Status = "posted"
	if _, e := tx.Exec("UPDATE documents SET number=?,status='posted',total=?,data=?,posted_at=UTC_TIMESTAMP() WHERE tenant_id=? AND id=?", d.Number, d.Total, jsonBytes(d), a.TenantID, d.ID); e != nil {
		return e
	}
	if moving {
		if _, e := tx.Exec("UPDATE tenants SET stock_date=? WHERE id=?", d.Date, a.TenantID); e != nil {
			return e
		}
	}
	if d.Kind == "sale" || d.Kind == "sale_return" {
		if _, e := tx.Exec("INSERT INTO outbox(tenant_id,document_id,topic) VALUES(?,?,'eta.document')", a.TenantID, d.ID); e != nil {
			return e
		}
	}
	return audit(tx, a, "document.post", d.ID, map[string]any{"number": d.Number, "total": d.Total})
}
func referencedQuantities(tx *sql.Tx, tenant, ref int64, kind string) (map[int]decimal.Decimal, error) {
	rows, e := tx.Query("SELECT data FROM documents WHERE tenant_id=? AND reference_id=? AND kind=? AND status='posted'", tenant, ref, kind)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	m := map[int]decimal.Decimal{}
	for rows.Next() {
		var b []byte
		var d Document
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		if e = json.Unmarshal(b, &d); e != nil {
			return nil, e
		}
		for _, l := range d.Lines {
			m[l.OriginLine] = m[l.OriginLine].Add(D(l.Quantity))
		}
	}
	return m, rows.Err()
}
func moveStock(tx *sql.Tx, a Actor, d *Document, product, warehouse int64, delta decimal.Decimal, fixed *decimal.Decimal, company bool) (decimal.Decimal, error) {
	if warehouse != 0 {
		r, e := resource(tx, a.TenantID, warehouse, "warehouses")
		if e != nil {
			return decimal.Zero, e
		}
		if !r.Active {
			return decimal.Zero, invalid("المخزن موقوف")
		}
		var n int
		if e = tx.QueryRow("SELECT COUNT(*) FROM count_sessions WHERE tenant_id=? AND warehouse_id=? AND status='counting'", a.TenantID, warehouse).Scan(&n); e != nil {
			return decimal.Zero, e
		}
		if n > 0 {
			return decimal.Zero, conflict("المخزن مجمد للجرد")
		}
	}
	if _, e := tx.Exec("INSERT IGNORE INTO stocks(tenant_id,product_id,warehouse_id) VALUES(?,?,?)", a.TenantID, product, warehouse); e != nil {
		return decimal.Zero, e
	}
	var balance string
	if e := tx.QueryRow("SELECT quantity FROM stocks WHERE tenant_id=? AND product_id=? AND warehouse_id=?", a.TenantID, product, warehouse).Scan(&balance); e != nil {
		return decimal.Zero, e
	}
	if D(balance).Add(delta).IsNegative() {
		return decimal.Zero, conflict("رصيد المخزن غير كافٍ")
	}
	if _, e := tx.Exec("INSERT IGNORE INTO product_balances(tenant_id,product_id) VALUES(?,?)", a.TenantID, product); e != nil {
		return decimal.Zero, e
	}
	var q, v string
	if e := tx.QueryRow("SELECT quantity,value FROM product_balances WHERE tenant_id=? AND product_id=?", a.TenantID, product).Scan(&q, &v); e != nil {
		return decimal.Zero, e
	}
	cost := decimal.Zero
	if fixed != nil {
		cost = *fixed
	} else if D(q).IsPositive() {
		cost = D(v).Mul(delta.Abs()).Div(D(q)).Round(2)
	}
	if company && delta.IsNegative() && delta.Abs().Equal(D(q)) {
		cost = D(v)
	}
	if company {
		valueDelta := cost
		if delta.IsNegative() {
			valueDelta = cost.Neg()
		}
		if D(q).Add(delta).IsNegative() || D(v).Add(valueDelta).IsNegative() {
			return decimal.Zero, conflict("قيمة أو كمية المخزون غير كافية")
		}
		if _, e := tx.Exec("UPDATE product_balances SET quantity=quantity+?,value=value+? WHERE tenant_id=? AND product_id=?", qty(delta), money(valueDelta), a.TenantID, product); e != nil {
			return decimal.Zero, e
		}
	}
	if _, e := tx.Exec("UPDATE stocks SET quantity=quantity+? WHERE tenant_id=? AND product_id=? AND warehouse_id=?", qty(delta), a.TenantID, product, warehouse); e != nil {
		return decimal.Zero, e
	}
	movementValue := cost
	if delta.IsNegative() {
		movementValue = cost.Neg()
	}
	if _, e := tx.Exec("INSERT INTO movements(tenant_id,document_id,product_id,warehouse_id,quantity,value,date) VALUES(?,?,?,?,?,?,?)", a.TenantID, d.ID, product, warehouse, qty(delta), money(movementValue), d.Date); e != nil {
		return decimal.Zero, e
	}
	return cost, nil
}
func (s *Store) ClosePeriod(ctx context.Context, a Actor, date string) error {
	if !allowed(a.Role, "close") {
		return ErrForbidden
	}
	if e := validateDate(date); e != nil {
		return e
	}
	if date >= time.Now().UTC().Format("2006-01-02") {
		return invalid("أقفل الفترات المنتهية فقط")
	}
	return s.write(ctx, a, func(tx *sql.Tx) error {
		var old sql.NullString
		if e := tx.QueryRow("SELECT closed_through FROM tenants WHERE id=?", a.TenantID).Scan(&old); e != nil {
			return e
		}
		if old.Valid && date < old.String[:10] {
			return conflict("لا يمكن إعادة فتح الفترة بهذه العملية")
		}
		if _, e := tx.Exec("UPDATE tenants SET closed_through=? WHERE id=?", date, a.TenantID); e != nil {
			return e
		}
		return audit(tx, a, "period.close", 0, map[string]string{"through": date})
	})
}
