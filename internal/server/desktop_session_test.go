package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"order_processor/internal/adapters/miaoshou/web/browser"
	"order_processor/internal/store"
)

func TestRemoteDesktopSharesOneSessionAcrossAuthorizedShops(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "shared")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Create(db, "other")
	if err != nil {
		t.Fatal(err)
	}
	role := testEmployeeRole(t, db, "desktop")
	for _, shop := range []string{"alice", "bob"} {
		if _, err := db.Exec(`INSERT INTO packages(account_id,package_id,payload,captured_at,source_file)
		 VALUES(?,?,json_object('shopId',?), '2026','fixture')`, account, shop, shop); err != nil {
			t.Fatal(err)
		}
		if _, err := store.SaveUser(t.Context(), db, 0, store.UserInput{
			RoleID: &role, Username: shop, Password: "fixture", Shops: []store.AssignedShop{{AccountID: account, ShopID: shop}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/websockify" {
			conn, err := websocket.Accept(w, r, nil)
			if err == nil {
				defer conn.CloseNow()
				<-conn.CloseRead(r.Context()).Done()
			}
			return
		}
		if r.URL.Path == "/vnc.html" {
			_, _ = w.Write([]byte("remote browser fixture"))
			return
		}
		send(w, 200, map[string]string{"state": "waiting_login"})
	}))
	defer worker.Close()
	target, _ := url.Parse(worker.URL)
	handler := NewWithRuntimeContext(nil, db, dir, fixedRuntime{browser.Target{API: target, Desktop: target}}, "")
	host := httptest.NewServer(handler)
	defer host.Close()
	signIn := func(name string) *http.Cookie {
		t.Helper()
		w := authRequest(handler, nil, "POST", "/api/login", `{"username":"`+name+`","password":"fixture"}`)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Result().Cookies()[0]
	}
	alice, bob := signIn("alice"), signIn("bob")
	path := "/api/accounts/" + account + "/desktop-session"
	desktopPath := "/desktop/" + account
	for _, access := range []struct{ method, path string }{
		{"POST", "/api/accounts/" + other + "/desktop-session"},
		{"GET", "/api/accounts/" + other + "/desktop-session/ws"},
		{"GET", "/desktop/" + other + "/vnc.html"},
		{"POST", "/api/accounts/" + account + "/restart-container"},
	} {
		if w := authRequest(handler, alice, access.method, access.path, ""); w.Code != 403 {
			t.Fatalf("%s: %d, want 403", access.path, w.Code)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dial := func(cookie *http.Cookie, path string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, "ws"+strings.TrimPrefix(host.URL, "http")+path,
			&websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {cookie.String()}}})
	}
	watch := func(cookie *http.Cookie) *websocket.Conn {
		t.Helper()
		ws, _, err := dial(cookie, path+"/ws")
		if err != nil {
			t.Fatal(err)
		}
		return ws
	}
	first, second := watch(alice), watch(bob)
	defer first.CloseNow()
	defer second.CloseNow()
	wantOccupied := func(ws *websocket.Conn, occupied bool, user string) {
		t.Helper()
		for {
			_, raw, err := ws.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var message struct {
				Occupied *bool
				User     string
			}
			if err := json.Unmarshal(raw, &message); err != nil || message.Occupied == nil {
				t.Fatal(string(raw), err)
			}
			if *message.Occupied == occupied {
				if message.User != user {
					t.Fatalf("occupant = %q, want %q", message.User, user)
				}
				return
			}
		}
	}
	wantOccupied(first, false, "")
	wantOccupied(second, false, "")
	if w := authRequest(handler, alice, "POST", path, ""); w.Code != 200 || !strings.Contains(w.Body.String(), desktopPath+"/vnc.html") {
		t.Fatal(w.Code, w.Body.String())
	}
	wantOccupied(first, true, "alice")
	wantOccupied(second, true, "alice")
	if w := authRequest(handler, bob, "POST", path, ""); w.Code != 409 || !strings.Contains(w.Body.String(), "alice") {
		t.Fatal(w.Code, w.Body.String())
	}
	if ws, response, err := dial(bob, desktopPath+"/websockify"); err == nil || response == nil || response.StatusCode != 409 {
		if ws != nil {
			ws.CloseNow()
		}
		t.Fatal(response, err)
	}
	desk, _, err := dial(alice, desktopPath+"/websockify")
	if err != nil {
		t.Fatal(err)
	}
	wantOccupied(second, true, "alice")
	desk.CloseNow()
	wantOccupied(second, false, "")
	wantOccupied(first, false, "")
	if w := authRequest(handler, bob, "POST", path, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	desk, _, err = dial(bob, desktopPath+"/websockify")
	if err != nil {
		t.Fatal(err)
	}
	defer desk.CloseNow()
	wantOccupied(first, true, "bob")
	if w := authRequest(handler, bob, "POST", "/api/logout", ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	wantOccupied(first, false, "")
}
