package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"order_processor/internal/store"
	"strconv"
	"strings"
	"sync"
	"time"
)

type loginUser struct {
	ID          int64    `json:"id"`
	Username    string   `json:"username"`
	IsAdmin     bool     `json:"isAdmin"`
	RoleID      int64    `json:"roleId"`
	Permissions []string `json:"permissions"`
	authVersion int64
}
type userContextKey struct{}

func currentUser(r *http.Request) loginUser {
	u, _ := r.Context().Value(userContextKey{}).(loginUser)
	return u
}

const sessionCookie = "order_session"
const sessionLifetime = 24 * time.Hour
const procurementLogin = "POST /api/procurement/session/login"

type loginSession struct {
	userID, version int64
	expires         time.Time
	plugin          bool
}
type authentication struct {
	db       *sql.DB
	mu       sync.Mutex
	accessMu sync.Mutex
	sessions map[string]loginSession
}

func (a *authentication) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in) != nil {
		send(w, 400, map[string]string{"error": "请输入用户名和密码"})
		return
	}
	user, err := readLoginUser(a.db.QueryRowContext(r.Context(), userSelect+" WHERE u.username=? AND u.password=?", strings.TrimSpace(in.Username), in.Password))
	if errors.Is(err, sql.ErrNoRows) {
		send(w, 401, map[string]string{"error": "用户名或密码不正确"})
		return
	}
	if err != nil {
		send(w, 500, map[string]string{"error": "登录失败，请稍后重试"})
		return
	}
	plugin := r.Pattern == procurementLogin
	if plugin && !user.has("procurement") {
		send(w, http.StatusForbidden, map[string]string{"error": "此工作台账号没有采购汇总权限"})
		return
	}
	now := time.Now()
	token := rand.Text()
	a.mu.Lock()
	for key, s := range a.sessions {
		if !now.Before(s.expires) {
			delete(a.sessions, key)
		}
	}
	if cookie, err := r.Cookie(sessionCookie); !plugin && err == nil && !a.sessions[cookie.Value].plugin {
		delete(a.sessions, cookie.Value)
	}
	a.sessions[token] = loginSession{userID: user.ID, version: user.authVersion, expires: now.Add(sessionLifetime), plugin: plugin}
	a.mu.Unlock()
	if plugin {
		send(w, 200, map[string]any{"token": token, "user": map[string]any{"id": user.ID, "username": user.Username}})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil, MaxAge: int(sessionLifetime.Seconds())})
	send(w, 200, user)
}
func (a *authentication) logout(w http.ResponseWriter, r *http.Request) {
	token, plugin := sessionToken(r)
	if token != "" {
		a.mu.Lock()
		delete(a.sessions, token)
		a.mu.Unlock()
	}
	if !plugin {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	}
	send(w, 200, map[string]bool{"ok": true})
}

const userSelect = `SELECT u.id,u.username,u.is_admin,u.auth_version,COALESCE(u.role_id,0),COALESCE(p.permissions,'[]')
	FROM app_users u LEFT JOIN app_roles p ON p.id=u.role_id`

func readLoginUser(row *sql.Row) (loginUser, error) {
	user := loginUser{Permissions: []string{}}
	var permissions string
	err := row.Scan(&user.ID, &user.Username, &user.IsAdmin, &user.authVersion, &user.RoleID, &permissions)
	if err == nil && user.RoleID != 0 && !user.IsAdmin {
		err = json.Unmarshal([]byte(permissions), &user.Permissions)
		if err == nil && user.Permissions == nil {
			user.Permissions = []string{}
		}
	}
	return user, err
}

func sessionToken(r *http.Request) (string, bool) {
	if header := r.Header.Get("Authorization"); header != "" {
		token, ok := strings.CutPrefix(header, "Bearer ")
		if !ok {
			return "", true
		}
		return token, true
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return "", false
	}
	return c.Value, false
}

func procurementSessionAllows(pattern string) bool {
	switch pattern {
	case "GET /api/session", "POST /api/logout", collectPresenceRoute, collectClickRoute,
		"GET /api/workspace/procurement/offers/{offerId}", "GET /api/accounts/{id}/procurement/offers/{offerId}",
		"GET /api/accounts/{id}/procurement-mappings/{offerId}", "PUT /api/accounts/{id}/procurement-mappings/{offerId}",
		"POST /api/accounts/{id}/source-supplier/capture", "PUT /api/accounts/{id}/source-status/{offerId}":
		return true
	}
	return false
}

func (a *authentication) user(r *http.Request) (loginUser, bool) {
	var user loginUser
	token, plugin := sessionToken(r)
	if token == "" {
		return user, false
	}
	a.mu.Lock()
	s, ok := a.sessions[token]
	a.mu.Unlock()
	if !ok || s.plugin != plugin || !time.Now().Before(s.expires) {
		return user, false
	}
	user, err := readLoginUser(a.db.QueryRowContext(r.Context(), userSelect+" WHERE u.id=? AND u.auth_version=?", s.userID, s.version))
	return user, err == nil && (!plugin || user.has("procurement"))
}
func (a *authentication) protect(mux *http.ServeMux) http.Handler {
	mux.HandleFunc("POST /api/login", a.login)
	mux.HandleFunc(procurementLogin, a.login)
	mux.HandleFunc("POST /api/logout", a.logout)
	mux.HandleFunc("GET /api/session", func(w http.ResponseWriter, r *http.Request) { send(w, 200, currentUser(r)) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/desktop/") {
			mux.ServeHTTP(w, r)
			return
		}
		_, pattern := mux.Handler(r)
		if pattern == "POST /api/login" || pattern == procurementLogin {
			mux.ServeHTTP(w, r)
			return
		}
		if pattern == collectPresenceRoute && !collectPresenceAuthorization(r) {
			send(w, http.StatusUnauthorized, map[string]string{"error": "请先登录采购助手"})
			return
		}
		if r.Method != http.MethodGet && (strings.HasPrefix(r.URL.Path, "/api/users") || strings.HasPrefix(r.URL.Path, "/api/roles")) {
			a.accessMu.Lock()
			defer a.accessMu.Unlock()
		}
		user, ok := a.user(r)
		if !ok {
			send(w, 401, map[string]string{"error": "请先登录工作台"})
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), userContextKey{}, user))
		if r.Header.Get("Authorization") != "" && !procurementSessionAllows(pattern) {
			send(w, http.StatusForbidden, map[string]string{"error": "采购助手账号仅可访问采购相关接口"})
			return
		}
		if pattern == collectClickRoute && r.Header.Get("Authorization") == "" {
			send(w, http.StatusUnauthorized, map[string]string{"error": "请先登录采购助手"})
			return
		}
		var account string
		segment := 0
		if strings.Contains(pattern, "/api/accounts/{id}") {
			segment = 3
		} else if pattern == "GET /desktop/{id}/{path...}" {
			segment = 2
		}
		if segment != 0 {
			parts := strings.Split(r.URL.EscapedPath(), "/")
			if len(parts) <= segment {
				http.NotFound(w, r)
				return
			}
			var err error
			account, err = url.PathUnescape(parts[segment])
			numericID, parseErr := strconv.ParseInt(account, 10, 64)
			if err != nil || parseErr != nil || numericID < 1 || account != strconv.FormatInt(numericID, 10) {
				http.NotFound(w, r)
				return
			}
			if (user.IsAdmin || managesAccount(r, user, pattern)) && !store.Exists(a.db, account) {
				send(w, 404, map[string]string{"error": "账户不存在"})
				return
			}
		}
		if !user.IsAdmin && !a.allowed(r, pattern, account, user) {
			send(w, 403, map[string]string{"error": "当前用户没有此操作权限"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func (a *authentication) allowed(r *http.Request, pattern, account string, user loginUser) bool {
	if pattern == "GET /api/accounts/{id}/order-events/ws" {
		revisionsOnly := r.URL.Query().Get("revisionsOnly") == "1"
		if !user.has("orders") && !(revisionsOnly && user.hasAny("daily-sales", "shipped-summary", "settlement-import", "settlements")) {
			return false
		}
	} else if !employeeRouteAllowed(user, pattern) {
		return false
	}
	if account == "" || managesAccount(r, user, pattern) {
		return true
	}
	var allowed bool
	err := a.db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM user_shops s JOIN accounts a ON a.id=s.account_id WHERE s.user_id=? AND a.id=? AND a.deleted=0)`, user.ID, account).Scan(&allowed)
	return err == nil && allowed
}

func managesAccount(r *http.Request, user loginUser, pattern string) bool {
	if !user.has("accounts") {
		return false
	}
	switch pattern {
	case "PUT /api/accounts/{id}", "DELETE /api/accounts/{id}",
		"GET /api/accounts/{id}/docker-memory", "PUT /api/accounts/{id}/docker-memory",
		"POST /api/accounts/{id}/login", "POST /api/accounts/{id}/close", "POST /api/accounts/{id}/restart-container":
		return true
	case "GET /api/accounts/{id}/status":
		return r.URL.Query().Get("management") == "1"
	default:
		return false
	}
}

func accessibleAccounts(db *sql.DB, user loginUser) ([]store.Account, error) {
	if user.IsAdmin {
		return store.Accounts(db)
	}
	if len(user.Permissions) == 0 {
		return []store.Account{}, nil
	}
	rows, err := db.Query(`SELECT a.id,a.name,a.created_at FROM accounts a
	WHERE a.deleted=0 AND EXISTS (SELECT 1 FROM user_shops s WHERE s.user_id=? AND s.account_id=a.id)
	ORDER BY a.id`, user.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	accounts := []store.Account{}
	for rows.Next() {
		var account store.Account
		if err := rows.Scan(&account.ID, &account.Name, &account.CreatedAt); err != nil {
			return nil, err
		}
		accounts = append(accounts, account)
	}
	return accounts, rows.Err()
}
