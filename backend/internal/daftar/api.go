package daftar

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/redis/go-redis/v9"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type Server struct {
	Store         *Store
	Redis         *redis.Client
	Origin        string
	SecureCookies bool
	OperatorToken string
}

func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serve) }
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, e error) {
	var a *APIError
	if errors.As(e, &a) {
		writeJSON(w, a.Status, map[string]any{"error": map[string]string{"code": a.Code, "message": a.Message}})
		return
	}
	slog.Error("request failed", "error", e)
	writeJSON(w, 500, map[string]any{"error": map[string]string{"code": "internal", "message": "تعذر إتمام العملية؛ حاول مرة أخرى"}})
}
func body(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if e := dec.Decode(v); e != nil {
		return invalid("محتوى الطلب غير صالح")
	}
	var extra any
	if dec.Decode(&extra) != nil {
		return nil
	}
	return invalid("يجب إرسال كائن JSON واحد")
}
func (s *Server) cookie(w http.ResponseWriter, token string, age int) {
	http.SetCookie(w, &http.Cookie{Name: "daftar_session", Value: token, Path: "/", HttpOnly: true, Secure: s.SecureCookies, SameSite: http.SameSiteStrictMode, MaxAge: age})
}
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	defer func() {
		if v := recover(); v != nil {
			slog.Error("panic", "value", v)
			fail(w, fmt.Errorf("panic"))
		}
	}()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/"), "/")
	parts := strings.Split(path, "/")
	method := r.Method
	if method != "GET" && method != "HEAD" {
		origin := r.Header.Get("Origin")
		if (origin != "" && origin != s.Origin) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			fail(w, ErrForbidden)
			return
		}
	}
	if path == "health" && method == "GET" {
		if e := s.Store.DB.PingContext(ctx); e != nil {
			writeJSON(w, 503, map[string]string{"status": "database_unavailable"})
			return
		}
		redisState := "disabled"
		if s.Redis != nil {
			redisState = "available"
			if s.Redis.Ping(ctx).Err() != nil {
				redisState = "unavailable"
			}
		}
		writeJSON(w, 200, map[string]string{"status": "ok", "database": "mysql", "redis": redisState})
		return
	}
	if (path == "auth/register" || path == "auth/login") && method == "POST" {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if e := s.Store.RateLimit(ctx, "auth:"+host); e != nil {
			fail(w, e)
			return
		}
		var uid int64
		var e error
		if path == "auth/register" {
			var v Registration
			if e = body(w, r, &v); e == nil {
				uid, e = s.Store.Register(ctx, v)
			}
		} else {
			var v struct {
				Email    string `json:"email"`
				Password string `json:"password"`
			}
			if e = body(w, r, &v); e == nil {
				uid, e = s.Store.Login(ctx, v.Email, v.Password)
			}
		}
		if e != nil {
			fail(w, e)
			return
		}
		token, e := s.Store.NewSession(ctx, uid)
		if e != nil {
			fail(w, e)
			return
		}
		s.cookie(w, token, 43200)
		writeJSON(w, 200, map[string]int64{"user_id": uid})
		return
	}
	if path == "platform/subscriptions" && method == "POST" {
		header := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if len(s.OperatorToken) < 32 || subtle.ConstantTimeCompare([]byte(header), []byte(s.OperatorToken)) != 1 {
			fail(w, ErrForbidden)
			return
		}
		var v struct {
			TenantID int64  `json:"tenant_id"`
			EventKey string `json:"event_key"`
			Plan     string `json:"plan"`
			Status   string `json:"status"`
		}
		if e := body(w, r, &v); e != nil {
			fail(w, e)
			return
		}
		if !strings.Contains(",starter,growth,professional,", ","+v.Plan+",") || !strings.Contains(",active,grace,expired,suspended,", ","+v.Status+",") || len(v.EventKey) < 8 {
			fail(w, invalid("حدث اشتراك غير صالح"))
			return
		}
		e := s.Store.write(ctx, Actor{TenantID: v.TenantID}, func(tx *sql.Tx) error {
			var tid int64
			var plan, status string
			e := tx.QueryRow("SELECT tenant_id,plan,status FROM subscription_events WHERE event_key=?", v.EventKey).Scan(&tid, &plan, &status)
			if e == nil {
				if tid != v.TenantID || plan != v.Plan || status != v.Status {
					return conflict("معرف الحدث مستخدم لبيانات أخرى")
				}
				return nil
			}
			if e != sql.ErrNoRows {
				return e
			}
			if _, e = tx.Exec("INSERT INTO subscription_events(tenant_id,event_key,plan,status) VALUES(?,?,?,?)", v.TenantID, v.EventKey, v.Plan, v.Status); e != nil {
				return e
			}
			if _, e = tx.Exec("UPDATE tenants SET plan=?,status=? WHERE id=?", v.Plan, v.Status, v.TenantID); e != nil {
				return e
			}
			return audit(tx, Actor{TenantID: v.TenantID}, "subscription.change", v.TenantID, v)
		})
		if e != nil {
			fail(w, e)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	token := ""
	if c, e := r.Cookie("daftar_session"); e == nil {
		token = c.Value
	}
	tenant := parseID(r.Header.Get("X-Tenant-ID"))
	a, e := s.Store.Authenticate(ctx, token, tenant)
	if e != nil {
		fail(w, e)
		return
	}
	if path == "auth/logout" && method == "POST" {
		if _, e = s.Store.DB.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash=?", tokenHash(token)); e != nil {
			fail(w, e)
			return
		}
		s.cookie(w, "", -1)
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if path == "me" && method == "GET" {
		u, e := s.Store.Query(ctx, "SELECT id,name,email FROM users WHERE id=?", a.UserID)
		if e != nil {
			fail(w, e)
			return
		}
		tenants, e := s.Store.Query(ctx, "SELECT t.*,m.role FROM tenants t JOIN memberships m ON m.tenant_id=t.id WHERE m.user_id=?", a.UserID)
		if e != nil {
			fail(w, e)
			return
		}
		writeJSON(w, 200, map[string]any{"user": u[0], "tenants": tenants})
		return
	}
	if path == "auth/password" && method == "POST" {
		var v struct {
			Old  string `json:"old"`
			Next string `json:"next"`
		}
		if e = body(w, r, &v); e == nil {
			e = s.Store.ChangePassword(ctx, a, v.Old, v.Next)
		}
		if e != nil {
			fail(w, e)
			return
		}
		s.cookie(w, "", -1)
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if tenant == 0 {
		fail(w, invalid("حدد الشركة في X-Tenant-ID"))
		return
	}
	var result any
	switch parts[0] {
	case "resources":
		if len(parts) < 2 {
			e = ErrNotFound
			break
		}
		kind := parts[1]
		if method == "GET" {
			result, e = s.Store.Resources(ctx, a, kind)
		} else if method == "POST" || method == "PUT" {
			var v Resource
			if e = body(w, r, &v); e == nil {
				v.Kind = kind
				if len(parts) == 3 {
					v.ID = parseID(parts[2])
				}
				result, e = s.Store.SaveResource(ctx, a, v)
			}
		} else {
			e = ErrNotFound
		}
	case "pos":
		if method != "POST" || (path != "pos/quote" && path != "pos/checkout") {
			e = ErrNotFound
			break
		}
		var v POSRequest
		if e = body(w, r, &v); e == nil {
			if path == "pos/quote" {
				result, e = s.Store.QuotePOS(ctx, a, v)
			} else {
				result, e = s.Store.CheckoutPOS(ctx, a, v, r.Header.Get("Idempotency-Key"))
			}
		}
	case "imports":
		if method != "POST" || (path != "imports/preview" && path != "imports/apply") {
			e = ErrNotFound
			break
		}
		var v ImportCSVRequest
		if e = body(w, r, &v); e == nil {
			result, e = s.Store.ImportCSV(ctx, a, v, path == "imports/apply")
		}
	case "catalog":
		if path != "catalog/products" || method != "GET" {
			e = ErrNotFound
		} else {
			result, e = s.Store.CatalogProducts(ctx, a, r.URL.Query())
		}
	case "documents":
		if method == "GET" && len(parts) == 1 {
			offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			if offset < 0 {
				offset = 0
			}
			kind := r.URL.Query().Get("kind")
			if !costAccess(a.Role) && kind != "sale" && kind != "sale_return" && a.Role != "warehouse" && a.Role != "purchasing" && a.Role != "cashier" {
				e = ErrForbidden
			} else {
				result, e = s.Store.Documents(ctx, a, kind, offset)
			}
		} else if method == "POST" && len(parts) == 1 {
			var v Document
			if e = body(w, r, &v); e == nil {
				result, e = s.Store.SaveDraft(ctx, a, v, r.Header.Get("Idempotency-Key"))
			}
		} else if method == "POST" && len(parts) == 3 {
			switch parts[2] {
			case "post":
				result, e = s.Store.Post(ctx, a, parseID(parts[1]))
			case "cancel":
				e = s.Store.CancelDraft(ctx, a, parseID(parts[1]))
				result = map[string]bool{"ok": e == nil}
			default:
				e = ErrNotFound
			}
		} else {
			e = ErrNotFound
		}
	case "reports":
		if len(parts) == 2 && method == "GET" {
			result, e = s.Store.Report(ctx, a, parts[1], r.URL.Query().Get("from"), r.URL.Query().Get("to"))
			if e == nil && r.URL.Query().Get("format") == "csv" {
				rows, ok := result.([]map[string]any)
				if !ok {
					e = invalid("التقرير غير جدولي")
					break
				}
				csvResponse(w, rows)
				return
			}
		} else {
			e = ErrNotFound
		}
	case "periods":
		if path == "periods/close" && method == "POST" {
			var v struct {
				Through string `json:"through"`
			}
			if e = body(w, r, &v); e == nil {
				e = s.Store.ClosePeriod(ctx, a, v.Through)
			}
			result = map[string]bool{"ok": e == nil}
		} else {
			e = ErrNotFound
		}
	case "members":
		if !allowed(a.Role, "members") {
			e = ErrForbidden
			break
		}
		if method == "GET" {
			result, e = s.Store.Query(ctx, "SELECT u.id,u.name,u.email,m.role FROM memberships m JOIN users u ON u.id=m.user_id WHERE m.tenant_id=?", tenant)
		} else if method == "POST" {
			var v struct {
				Email string `json:"email"`
				Role  string `json:"role"`
			}
			if e = body(w, r, &v); e == nil {
				e = s.Store.AddMember(ctx, a, v.Email, v.Role)
			}
			result = map[string]bool{"ok": e == nil}
		} else {
			e = ErrNotFound
		}
	case "audit":
		if !costAccess(a.Role) {
			e = ErrForbidden
		} else if method == "GET" {
			result, e = s.Store.Query(ctx, "SELECT * FROM audit WHERE tenant_id=? ORDER BY id DESC LIMIT 300", tenant)
		} else {
			e = ErrNotFound
		}
	case "integrations":
		if !costAccess(a.Role) {
			e = ErrForbidden
		} else if method == "GET" {
			result, e = s.Store.Query(ctx, "SELECT * FROM outbox WHERE tenant_id=? ORDER BY id DESC LIMIT 300", tenant)
		} else {
			e = ErrNotFound
		}
	case "scan":
		if method != "GET" {
			e = ErrNotFound
			break
		}
		code := r.URL.Query().Get("code")
		if strings.HasPrefix(code, "DAFTAR:") {
			p := strings.Split(code, ":")
			if len(p) != 3 || parseID(p[1]) != tenant {
				e = ErrNotFound
				break
			}
			result, e = s.Store.Query(ctx, "SELECT id,code,name,data FROM resources WHERE tenant_id=? AND kind='products' AND id=? AND active=1", tenant, parseID(p[2]))
		} else {
			result, e = s.Store.Query(ctx, "SELECT id,code,name,data FROM resources WHERE tenant_id=? AND kind='products' AND active=1 AND (code=? OR JSON_UNQUOTE(JSON_EXTRACT(data,'$.barcode'))=?)", tenant, code, code)
		}
	case "counts":
		result, e = s.counts(ctx, a, w, r, parts)
	case "export":
		if !costAccess(a.Role) || method != "GET" {
			e = ErrForbidden
			break
		}
		result, e = s.export(ctx, a)
	default:
		e = ErrNotFound
	}
	if e != nil {
		fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"data": result})
}
func csvResponse(w http.ResponseWriter, rows []map[string]any) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=daftar-report.csv")
	_, _ = w.Write([]byte{0xef, 0xbb, 0xbf})
	cw := csv.NewWriter(w)
	defer cw.Flush()
	if len(rows) == 0 {
		return
	}
	keys := sortedKeys(rows[0])
	_ = cw.Write(keys)
	for _, r := range rows {
		line := []string{}
		for _, k := range keys {
			v := fmt.Sprint(r[k])
			if strings.ContainsAny(strings.TrimLeft(v, " \t")[:min(1, len(strings.TrimLeft(v, " \t")))], "=+-@\r\n") {
				v = "'" + v
			}
			line = append(line, v)
		}
		_ = cw.Write(line)
	}
}
func (s *Server) export(ctx context.Context, a Actor) (any, error) {
	out := map[string]any{"version": 1, "exported_at": time.Now().UTC().Format(time.RFC3339)}
	for _, table := range []string{"tenants", "resources", "documents", "stocks", "product_balances", "ledger", "movements", "allocations", "audit", "outbox", "count_sessions", "subscription_events"} {
		col := "tenant_id"
		if table == "tenants" {
			col = "id"
		}
		rows, e := s.Store.Query(ctx, "SELECT * FROM "+table+" WHERE "+col+"=?", a.TenantID)
		if e != nil {
			return nil, e
		}
		out[table] = rows
	}
	return out, nil
}
func Env(key, fallback string) string {
	if s := os.Getenv(key); s != "" {
		return s
	}
	return fallback
}
