package daftar

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/shopspring/decimal"
)

type POSLine struct {
	ProductID int64  `json:"product_id"`
	Quantity  string `json:"quantity"`
}

type POSTender struct {
	Method string `json:"method"`
	Amount string `json:"amount"`
}

type POSRequest struct {
	WarehouseID int64       `json:"warehouse_id"`
	CustomerID  int64       `json:"customer_id"`
	Lines       []POSLine   `json:"lines"`
	Payments    []POSTender `json:"payments"`
	QuotedTotal string      `json:"quoted_total"`
	OnCredit    bool        `json:"on_credit"`
}

type POSReceipt struct {
	DocumentID int64       `json:"document_id"`
	Number     string      `json:"number"`
	Company    string      `json:"company"`
	Currency   string      `json:"currency"`
	Date       string      `json:"date"`
	Customer   string      `json:"customer"`
	Lines      []Line      `json:"lines"`
	Net        string      `json:"net"`
	Tax        string      `json:"tax"`
	Total      string      `json:"total"`
	Paid       string      `json:"paid"`
	Due        string      `json:"due"`
	Payments   []POSTender `json:"payments"`
}

func posRole(role string) bool {
	switch role {
	case "owner", "accountant", "cashier":
		return true
	default:
		return false
	}
}

func tenantBusinessDate(t time.Time, zone string) (string, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "" {
		return "", invalid("المنطقة الزمنية للشركة غير صالحة")
	}
	return t.In(loc).Format("2006-01-02"), nil
}

func lineAmounts(grossBeforeTax, rate decimal.Decimal, inclusive bool) (decimal.Decimal, decimal.Decimal) {
	if inclusive {
		net := grossBeforeTax.DivRound(decimal.NewFromInt(1).Add(rate.Shift(-2)), 2)
		return net, grossBeforeTax.Sub(net)
	}
	return grossBeforeTax, grossBeforeTax.Mul(rate.Shift(-2)).Round(2)
}

func preparePOS(tx *sql.Tx, a Actor, req POSRequest) (Document, POSReceipt, error) {
	doc := Document{Kind: "sale", WarehouseID: req.WarehouseID, PartyID: req.CustomerID}
	receipt := POSReceipt{}
	if req.WarehouseID <= 0 || req.CustomerID < 0 || len(req.Lines) == 0 || len(req.Lines) > 200 {
		return doc, receipt, invalid("اختر مخزنًا وأضف من صنف واحد إلى 200 صنف")
	}
	warehouse, err := resource(tx, a.TenantID, req.WarehouseID, "warehouses")
	if err != nil {
		return doc, receipt, err
	}
	if !warehouse.Active {
		return doc, receipt, invalid("المخزن موقوف")
	}
	var zone string
	if err := tx.QueryRow("SELECT name,currency,timezone FROM tenants WHERE id=?", a.TenantID).Scan(&receipt.Company, &receipt.Currency, &zone); err != nil {
		return doc, receipt, err
	}
	doc.Date, err = tenantBusinessDate(time.Now(), zone)
	if err != nil {
		return doc, receipt, err
	}
	receipt.Date = doc.Date
	receipt.Customer = "عميل نقدي"
	if req.CustomerID > 0 {
		customer, e := resource(tx, a.TenantID, req.CustomerID, "parties")
		if e != nil {
			return doc, receipt, e
		}
		kind := str(customer.Data, "type")
		if !customer.Active || (kind != "customer" && kind != "both") {
			return doc, receipt, invalid("اختر عميلًا نشطًا")
		}
		receipt.Customer = customer.Name
	}
	net, tax := decimal.Zero, decimal.Zero
	seen := make(map[int64]bool)
	for _, item := range req.Lines {
		if seen[item.ProductID] {
			return doc, receipt, invalid("ادمج كميات الصنف المكرر")
		}
		seen[item.ProductID] = true
		r, err := resource(tx, a.TenantID, item.ProductID, "products")
		if err != nil {
			return doc, receipt, err
		}
		if !r.Active {
			return doc, receipt, invalid("صنف موقوف: " + r.Name)
		}
		q, err := number(item.Quantity, true, 6)
		if err != nil {
			return doc, receipt, err
		}
		if str(r.Data, "integer_only") == "true" && !q.Equal(q.Truncate(0)) {
			return doc, receipt, invalid("الصنف لا يقبل كسر وحدة: " + r.Name)
		}
		price, err := number(str(r.Data, "retail_price"), true, 6)
		if err != nil {
			return doc, receipt, invalid("سعر التجزئة غير معتمد للصنف: " + r.Name)
		}
		rate, err := number(str(r.Data, "tax"), false, 6)
		if err != nil || rate.GreaterThan(D("100")) {
			return doc, receipt, invalid("نسبة ضريبة الصنف غير صالحة")
		}
		inclusive := str(r.Data, "price_includes_tax") == "true"
		n, t := lineAmounts(q.Mul(price).Round(2), rate, inclusive)
		net, tax = net.Add(n), tax.Add(t)
		doc.Lines = append(doc.Lines, Line{ProductID: r.ID, Quantity: qty(q), Price: price.String(), Unit: str(r.Data, "unit"),
			Name: r.Name, SKU: r.Code, Tax: rate.String(), TaxInclusive: inclusive, Net: money(n), TaxAmount: money(t)})
	}
	if !net.Add(tax).IsPositive() || net.Add(tax).GreaterThan(D("999999999999")) {
		return doc, receipt, invalid("إجمالي البيع غير صالح")
	}
	receipt.Lines, receipt.Net, receipt.Tax = doc.Lines, money(net), money(tax)
	receipt.Total = money(net.Add(tax))
	return doc, receipt, nil
}

func (s *Store) QuotePOS(ctx context.Context, a Actor, req POSRequest) (receipt POSReceipt, err error) {
	if !posRole(a.Role) {
		return receipt, ErrForbidden
	}
	err = s.write(ctx, a, func(tx *sql.Tx) error {
		_, quote, e := preparePOS(tx, a, req)
		receipt = quote
		return e
	})
	return receipt, err
}

func (s *Store) CheckoutPOS(ctx context.Context, a Actor, req POSRequest, key string) (receipt POSReceipt, err error) {
	if !posRole(a.Role) {
		return receipt, ErrForbidden
	}
	if len(key) < 8 || len(key) > 100 || strings.ContainsAny(key, "\r\n") || len(req.Payments) > 8 {
		return receipt, invalid("مفتاح البيع غير صالح أو عدد الدفعات أكبر من الحد المسموح")
	}
	digest := sha256.Sum256(jsonBytes(req))
	requestHash := hex.EncodeToString(digest[:])
	err = s.write(ctx, a, func(tx *sql.Tx) error {
		var previousHash string
		var previous []byte
		e := tx.QueryRow("SELECT request_hash,result FROM pos_checkouts WHERE tenant_id=? AND request_key=?", a.TenantID, key).Scan(&previousHash, &previous)
		if e == nil {
			if requestHash != previousHash {
				return conflict("مفتاح التكرار مستخدم لبيع مختلف")
			}
			return json.Unmarshal(previous, &receipt)
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if e = checkQuota(tx, a.TenantID, "documents"); e != nil {
			return e
		}
		doc, result, e := preparePOS(tx, a, req)
		if e != nil {
			return e
		}
		total, e := number(req.QuotedTotal, true, 2)
		if e != nil || !total.Equal(D(result.Total)) {
			return conflict("الإجمالي اتغيّر؛ راجع المعاينة قبل إتمام البيع")
		}
		accounts := map[string]string{"cash": "1000", "card": "1010", "wallet": "1010", "instapay": "1010", "bank": "1010"}
		labels := map[string]string{"cash": "نقدي", "card": "بطاقة", "wallet": "محفظة", "instapay": "إنستاباي", "bank": "تحويل"}
		paid := decimal.Zero
		for _, tender := range req.Payments {
			if _, ok := accounts[tender.Method]; !ok {
				return invalid("طريقة الدفع غير صالحة")
			}
			n, e := number(tender.Amount, true, 2)
			if e != nil {
				return e
			}
			paid = paid.Add(n)
			result.Payments = append(result.Payments, POSTender{Method: tender.Method, Amount: money(n)})
		}
		if paid.GreaterThan(total) || (!req.OnCredit && !paid.Equal(total)) {
			return invalid("المدفوع لازم يساوي الإجمالي إلا لو البيع آجل لعميل مسجل")
		}
		if req.OnCredit && a.Role == "cashier" {
			return ErrForbidden
		}
		if req.OnCredit && req.CustomerID == 0 {
			return invalid("البيع الآجل يتطلب عميلًا مسجلًا")
		}
		if doc.PartyID == 0 {
			doc.PartyID, e = posWalkIn(tx, a)
			if e != nil {
				return e
			}
		}
		keyDigest := sha256.Sum256([]byte(key))
		docKey := "POS:" + hex.EncodeToString(keyDigest[:])
		if e = insertPOSDraft(tx, a, &doc, docKey+":sale", requestHash); e != nil {
			return e
		}
		if e = postWithSaleCollected(tx, a, &doc, paid); e != nil {
			return e
		}
		if !D(doc.Total).Equal(total) {
			return conflict("الإجمالي المحاسبي اختلف عن المعاينة")
		}
		for i, tender := range result.Payments {
			payment := Document{Kind: "payment_in", Date: doc.Date, PartyID: doc.PartyID, Amount: tender.Amount,
				CashAccount: accounts[tender.Method], Note: "نقطة البيع: " + labels[tender.Method],
				Allocations: []Allocation{{InvoiceID: doc.ID, Amount: tender.Amount}}}
			if e = insertPOSDraft(tx, a, &payment, fmt.Sprintf("%s:p%d", docKey, i), requestHash); e != nil {
				return e
			}
			if e = post(tx, a, &payment); e != nil {
				return e
			}
		}
		result.DocumentID, result.Number = doc.ID, doc.Number
		result.Paid, result.Due = money(paid), money(total.Sub(paid))
		if result.Payments == nil {
			result.Payments = []POSTender{}
		}
		if _, e = tx.Exec("INSERT INTO pos_checkouts(tenant_id,request_key,request_hash,document_id,result) VALUES(?,?,?,?,?)", a.TenantID, key, requestHash, doc.ID, jsonBytes(result)); e != nil {
			return e
		}
		receipt = result
		return audit(tx, a, "pos.checkout", doc.ID, map[string]string{"paid": result.Paid, "due": result.Due})
	})
	return receipt, err
}

func insertPOSDraft(tx *sql.Tx, a Actor, doc *Document, key, digest string) error {
	doc.Status, doc.Total, doc.Paid, doc.Credited = "draft", "0.00", "0.00", "0.00"
	res, e := tx.Exec("INSERT INTO documents(tenant_id,kind,date,party_id,warehouse_id,data,request_key,request_hash,created_by) VALUES(?,?,?,?,?,?,?,?,?)", a.TenantID, doc.Kind, doc.Date, doc.PartyID, doc.WarehouseID, jsonBytes(doc), key, digest, a.UserID)
	if e != nil {
		return e
	}
	doc.ID, e = res.LastInsertId()
	return e
}

const posWalkInCode = "DAFTAR-WALK-IN"

func posWalkIn(tx *sql.Tx, a Actor) (int64, error) {
	const code = posWalkInCode
	var id int64
	var marker string
	var active bool
	e := tx.QueryRow("SELECT id,active,COALESCE(JSON_UNQUOTE(JSON_EXTRACT(data,'$.system_walk_in')),'') FROM resources WHERE tenant_id=? AND kind='parties' AND code=?", a.TenantID, code).Scan(&id, &active, &marker)
	if e == nil {
		if marker != "true" || !active {
			return 0, conflict("كود العميل النقدي محجوز وقد استُخدم لعميل آخر أو موقوف")
		}
		return id, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return 0, e
	}
	r, e := tx.Exec("INSERT INTO resources(tenant_id,kind,code,name,data) VALUES(?,'parties',?,?,?)", a.TenantID, code, "عميل نقدي", jsonBytes(map[string]any{"type": "customer", "system_walk_in": true}))
	if e != nil {
		return 0, e
	}
	id, e = r.LastInsertId()
	if e != nil {
		return 0, e
	}
	return id, audit(tx, a, "pos.walk_in_created", id, nil)
}
