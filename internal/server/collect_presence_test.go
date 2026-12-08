package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"order_processor/internal/store"
)

func TestCollectPresenceSharesHistoryAndViewersAcrossAccounts(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	first, err := store.Create(db, "First shop")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Create(db, "Second shop")
	if err != nil {
		t.Fatal(err)
	}
	auth := &authentication{db: db, sessions: map[string]loginSession{}}
	mux := http.NewServeMux()
	registerCollectBox(nil, mux, &browserGateway{db: db})
	registerCollectPresence(mux, auth)
	for _, account := range []string{first, second} {
		err := saveCollectBox(t.Context(), db, account, []collectBoxItem{
			{ID: "1", Source: "1688", SourceID: "123"}, {ID: "2", Source: "1688", SourceID: "123"},
			{ID: "3", Source: "temu", SourceID: "123"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	role := testEmployeeRole(t, db, "procurement")
	for i, staff := range []string{"alice", "bob", "carol"} {
		r, err := db.Exec("INSERT INTO app_users(username,password,role_id) VALUES(?,'test-only',?)", staff, role)
		if err != nil {
			t.Fatal(err)
		}
		id, err := r.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			continue
		}
		account := first
		if i == 2 {
			account = second
		}
		if _, err = db.Exec("INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(?,?,'shop')", id, account); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(requestBoundary(auth.protect(mux), ""))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/workspace/collect-box/offers/123/ws"
	if _, response, err := websocket.Dial(ctx, endpoint, nil); err == nil || response.StatusCode != 401 {
		t.Fatal(response, err)
	}
	dial := func(staff string) (*websocket.Conn, string) {
		t.Helper()
		login, err := http.Post(server.URL+"/api/procurement/session/login", "application/json", strings.NewReader(`{"username":"`+staff+`","password":"test-only"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer login.Body.Close()
		var data struct{ Token string }
		if err = json.NewDecoder(login.Body).Decode(&data); err != nil || data.Token == "" {
			t.Fatal(login.StatusCode, err)
		}
		ws, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{
			Subprotocols: []string{collectPresenceProtocol, data.Token},
			HTTPHeader:   http.Header{"Origin": {server.URL}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if ws.Subprotocol() != collectPresenceProtocol {
			t.Fatal(ws.Subprotocol())
		}
		t.Cleanup(func() { ws.CloseNow() })
		return ws, data.Token
	}
	read := func(ws *websocket.Conn, viewers int) collectOfferSummary {
		t.Helper()
		var summary collectOfferSummary
		if err := wsjson.Read(ctx, ws, &summary); err != nil {
			t.Fatal(err)
		}
		if summary.Viewers != viewers || summary.Count != 4 || len(summary.Latest) != 4 {
			t.Fatalf("unexpected summary: %+v", summary)
		}
		accounts := map[string]int{}
		for _, row := range summary.Latest {
			accounts[row.Account]++
		}
		if accounts["First shop"] != 2 || accounts["Second shop"] != 2 {
			t.Fatalf("missing team history: %+v", summary)
		}
		return summary
	}
	alice, aliceToken := dial("alice")
	read(alice, 0)
	carol, _ := dial("carol")
	read(carol, 1)
	read(alice, 1)
	bob, _ := dial("bob")
	read(bob, 2)
	read(alice, 2)
	read(carol, 2)
	postClick := func() {
		req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/workspace/collect-box/offers/123/clicks", strings.NewReader(`{"id":"12e8abf5-2c2d-44c0-b0d3-1e92cecf46ea"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+aliceToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal(resp.StatusCode)
		}
	}
	for range 2 {
		postClick()
		got := read(alice, 2).Clicks
		if len(got) != 1 || got[0].Employee != "alice" || !got[0].Mine || got[0].At.IsZero() {
			t.Fatalf("own click: %+v", got)
		}
		got = read(bob, 2).Clicks
		if len(got) != 1 || got[0].Employee != "alice" || got[0].Mine {
			t.Fatalf("peer click: %+v", got)
		}
		if got := read(carol, 2).Clicks; len(got) != 1 || got[0].Employee != "alice" || got[0].Mine {
			t.Fatalf("team click: %+v", got)
		}
	}
	bob.CloseNow()
	read(alice, 1)
}
