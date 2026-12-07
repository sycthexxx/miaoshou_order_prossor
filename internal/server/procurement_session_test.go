package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"order_processor/internal/store"
)

func TestProcurementSessionIsSeparateAndRevocable(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "session.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	role := testEmployeeRole(t, db, "procurement")
	for _, in := range []store.UserInput{{Username: "buyer", Password: "test", RoleID: &role}, {Username: "viewer", Password: "test"}} {
		if _, err = store.SaveUser(t.Context(), db, 0, in); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/users", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	auth := authentication{db: db, sessions: map[string]loginSession{}}
	h := auth.protect(mux)
	web := adminSession(t, h)
	check := func(method, path, token string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s status %d want %d", method, path, w.Code, want)
		}
		return w
	}
	login := func(user, password string, want int) string {
		t.Helper()
		w := authRequest(h, web, "POST", "/api/procurement/session/login", `{"username":"`+user+`","password":"`+password+`"}`)
		if w.Code != want || len(w.Result().Cookies()) != 0 {
			t.Fatalf("plugin login status %d: %s", w.Code, user)
		}
		if want != 200 {
			return ""
		}
		var data struct {
			Token string
			User  loginUser
		}
		if json.Unmarshal(w.Body.Bytes(), &data) != nil || data.Token == "" || data.User.Username != user {
			t.Fatal("invalid plugin login result")
		}
		return data.Token
	}
	login("buyer", "wrong", 401)
	login("viewer", "test", 403)
	token := login("buyer", "test", 200)
	check("GET", "/api/session", web.Value, nil, 401)
	check("GET", "/api/session", "", &http.Cookie{Name: sessionCookie, Value: token}, 401)
	check("GET", "/api/session", "wrong", web, 401)
	if got := check("GET", "/api/session", token, web, 200); !strings.Contains(got.Body.String(), `"username":"buyer"`) {
		t.Fatal("browser cookie overrode plugin identity")
	}
	check("GET", "/api/users", login("admin", "123456", 200), nil, 403)
	check("GET", "/api/users", "", web, 200)
	if w := check("POST", "/api/logout", token, web, 200); len(w.Result().Cookies()) != 0 {
		t.Fatal("plugin logout changed browser cookie")
	}
	check("GET", "/api/session", token, web, 401)
	check("GET", "/api/session", "", web, 200)
	token = login("buyer", "test", 200)
	s := auth.sessions[token]
	s.expires = time.Now().Add(-time.Second)
	auth.sessions[token] = s
	check("GET", "/api/session", token, nil, 401)
	token = login("buyer", "test", 200)
	if _, err = db.Exec("UPDATE app_users SET auth_version=auth_version+1 WHERE username='buyer'"); err != nil {
		t.Fatal(err)
	}
	check("GET", "/api/session", token, nil, 401)
	token = login("buyer", "test", 200)
	if _, err = db.Exec("UPDATE app_roles SET permissions='[]' WHERE id=?", role); err != nil {
		t.Fatal(err)
	}
	check("GET", "/api/session", token, nil, 401)
}
