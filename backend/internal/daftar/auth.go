package daftar

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"golang.org/x/crypto/bcrypt"
	"net/mail"
	"strings"
	"time"
)

type Registration struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
	Company  string `json:"company"`
	Country  string `json:"country"`
}

var accounts = map[string]string{"1000": "الخزينة", "1010": "البنك", "1100": "العملاء", "1150": "دفعات مقدمة للموردين", "1200": "المخزون", "1300": "ضريبة المدخلات", "2000": "الموردون", "2050": "بضائع مستلمة غير مفوترة", "2100": "ضريبة المخرجات", "3000": "رأس المال والأرصدة الافتتاحية", "4000": "المبيعات", "5000": "تكلفة المبيعات", "6000": "فروق المخزون والتكلفة", "6100": "مصروفات تشغيل"}

func (s *Store) Register(ctx context.Context, r Registration) (int64, error) {
	r.Email = strings.ToLower(strings.TrimSpace(r.Email))
	m, e := mail.ParseAddress(r.Email)
	if e != nil || m.Address != r.Email || len(r.Email) > 190 {
		return 0, invalid("البريد الإلكتروني غير صالح")
	}
	if len(r.Password) < 12 || len(r.Password) > 72 || r.Name == "" || r.Company == "" || len(r.Name) > 120 || len(r.Company) > 190 {
		return 0, invalid("الاسم والشركة وكلمة مرور من 12 إلى 72 حرفًا مطلوبة")
	}
	if r.Country == "" {
		r.Country = "EG"
	}
	if r.Country != "EG" {
		return 0, invalid("حزمة البلد المتاحة حاليًا مصر؛ الدول الأخرى تحتاج تفعيل حزمة معتمدة")
	}
	hash, e := bcrypt.GenerateFromPassword([]byte(r.Password), 12)
	if e != nil {
		return 0, e
	}
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	res, e := tx.Exec("INSERT INTO users(email,name,password_hash) VALUES(?,?,?)", r.Email, r.Name, hash)
	if e != nil {
		return 0, mapDBError(e)
	}
	uid, _ := res.LastInsertId()
	res, e = tx.Exec("INSERT INTO tenants(name,trial_ends,settings) VALUES(?,DATE_ADD(UTC_TIMESTAMP(),INTERVAL 21 DAY),'{}')", r.Company)
	if e != nil {
		return 0, e
	}
	tid, _ := res.LastInsertId()
	if _, e = tx.Exec("INSERT INTO memberships VALUES(?,?,'owner')", tid, uid); e != nil {
		return 0, e
	}
	for code, name := range accounts {
		if _, e = tx.Exec("INSERT INTO resources(tenant_id,kind,code,name,data) VALUES(?,'accounts',?,?,'{}')", tid, code, name); e != nil {
			return 0, e
		}
	}
	res, e = tx.Exec("INSERT INTO resources(tenant_id,kind,code,name,data) VALUES(?,'branches','MAIN','الفرع الرئيسي','{}')", tid)
	if e != nil {
		return 0, e
	}
	bid, _ := res.LastInsertId()
	if _, e = tx.Exec("INSERT INTO resources(tenant_id,kind,code,name,data) VALUES(?,'warehouses','MAIN','المخزن الرئيسي',JSON_OBJECT('branch_id',?))", tid, bid); e != nil {
		return 0, e
	}
	if e = audit(tx, Actor{uid, tid, "owner"}, "tenant.created", tid, map[string]string{"country": "EG"}); e != nil {
		return 0, e
	}
	return uid, tx.Commit()
}
func tokenHash(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }
func (s *Store) NewSession(ctx context.Context, uid int64) (string, error) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	token := hex.EncodeToString(b)
	_, e := s.DB.ExecContext(ctx, "INSERT INTO sessions VALUES(?,?,DATE_ADD(UTC_TIMESTAMP(),INTERVAL 12 HOUR))", tokenHash(token), uid)
	return token, e
}
func (s *Store) Login(ctx context.Context, email, password string) (int64, error) {
	var uid int64
	var hash string
	e := s.DB.QueryRowContext(ctx, "SELECT id,password_hash FROM users WHERE email=?", strings.ToLower(strings.TrimSpace(email))).Scan(&uid, &hash)
	if e != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return 0, &APIError{401, "credentials", "البريد أو كلمة المرور غير صحيحة"}
	}
	return uid, nil
}
func (s *Store) Authenticate(ctx context.Context, token string, tenant int64) (Actor, error) {
	var a Actor
	e := s.DB.QueryRowContext(ctx, "SELECT user_id FROM sessions WHERE token_hash=? AND expires_at>UTC_TIMESTAMP()", tokenHash(token)).Scan(&a.UserID)
	if e != nil {
		return a, &APIError{401, "unauthenticated", "سجل الدخول أولًا"}
	}
	if tenant == 0 {
		return a, nil
	}
	a.TenantID = tenant
	e = s.DB.QueryRowContext(ctx, "SELECT role FROM memberships WHERE tenant_id=? AND user_id=?", tenant, a.UserID).Scan(&a.Role)
	if e != nil {
		return a, ErrNotFound
	}
	return a, nil
}
func (s *Store) AddMember(ctx context.Context, a Actor, email, role string) error {
	if !allowed(a.Role, "members") {
		return ErrForbidden
	}
	if !strings.Contains(",accountant,sales,warehouse,cashier,auditor,admin,purchasing,", ","+role+",") {
		return invalid("الدور غير صالح")
	}
	return s.write(ctx, a, func(tx *sql.Tx) error {
		if e := checkQuota(tx, a.TenantID, "members"); e != nil {
			return e
		}
		var uid int64
		if e := tx.QueryRow("SELECT id FROM users WHERE email=?", strings.ToLower(strings.TrimSpace(email))).Scan(&uid); e != nil {
			return invalid("يجب أن ينشئ المستخدم حسابًا أولًا")
		}
		if _, e := tx.Exec("INSERT INTO memberships VALUES(?,?,?)", a.TenantID, uid, role); e != nil {
			return mapDBError(e)
		}
		return audit(tx, a, "member.add", uid, map[string]string{"role": role})
	})
}
func (s *Store) RateLimit(ctx context.Context, bucket string) error {
	_, e := s.DB.ExecContext(ctx, "INSERT INTO rate_limits(bucket,attempts,resets_at) VALUES(?,1,DATE_ADD(UTC_TIMESTAMP(),INTERVAL 15 MINUTE)) ON DUPLICATE KEY UPDATE attempts=IF(resets_at<UTC_TIMESTAMP(),1,attempts+1),resets_at=IF(resets_at<UTC_TIMESTAMP(),DATE_ADD(UTC_TIMESTAMP(),INTERVAL 15 MINUTE),resets_at)", bucket)
	if e != nil {
		return e
	}
	var n int
	if e = s.DB.QueryRowContext(ctx, "SELECT attempts FROM rate_limits WHERE bucket=?", bucket).Scan(&n); e != nil {
		return e
	}
	if n > 20 {
		return &APIError{429, "rate_limit", "محاولات كثيرة؛ حاول بعد 15 دقيقة"}
	}
	return nil
}
func (s *Store) ChangePassword(ctx context.Context, a Actor, old, next string) error {
	if len(next) < 12 || len(next) > 72 {
		return invalid("كلمة المرور من 12 إلى 72 حرفًا")
	}
	var hash string
	if e := s.DB.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id=?", a.UserID).Scan(&hash); e != nil {
		return e
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(old)) != nil {
		return ErrForbidden
	}
	h, e := bcrypt.GenerateFromPassword([]byte(next), 12)
	if e != nil {
		return e
	}
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("UPDATE users SET password_hash=? WHERE id=?", h, a.UserID); e != nil {
		return e
	}
	if _, e = tx.Exec("DELETE FROM sessions WHERE user_id=?", a.UserID); e != nil {
		return e
	}
	return tx.Commit()
}

var _ = time.Now
