package server

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"order_processor/internal/store"
)

// The auth middleware and WebSocket both read the workspace connection. They
// must be able to report progress even while the importer holds a write lock.
func TestSettlementProgressDuringTransaction(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	db, err := store.Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	writer, closeWriter, err := settlementConnection(ctx, db, true)
	if err != nil {
		t.Fatal(err)
	}
	defer closeWriter()
	tx, err := writer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM app_users").Scan(&count); err != nil || count == 0 {
		t.Fatalf("workspace reader blocked by the importer: count=%d err=%v", count, err)
	}
	events := &orderEventNotifications{}
	wake := make(chan struct{}, 1)
	events.subscribers = map[chan struct{}]string{wake: "1"}
	jobs := newSettlementJobs(ctx, db, events)
	const user int64 = 42
	job, err := jobs.start(user, "broken.xlsx", []byte("incomplete spreadsheet"))
	if err != nil || job.State != "queued" {
		t.Fatalf("upload should only enqueue: %v %v", job, err)
	}
	for {
		select {
		case <-ctx.Done():
			t.Fatal("missing final progress notification")
		case <-wake:
			report := jobs.status(user)
			if report != nil && report.State == "failed" {
				if report.Message == "" || report.ID != job.ID || report.Version <= job.Version {
					t.Fatal(report)
				}
				if jobs.revision(user) == "0" || jobs.revision(43) != "0" {
					t.Fatal("unexpected revision for another user/account")
				}
				if _, err := jobs.confirm(user, job.ID); err == nil {
					t.Fatal("failed preview accepted")
				}
				return
			}
		}
	}
}

func TestSettlementTaskRespectsRevokedShop(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "finance")
	if err != nil {
		t.Fatal(err)
	}
	role := testEmployeeRole(t, db, "settlement-import")
	res, err := db.Exec(`INSERT INTO app_users(username,password,role_id) VALUES('importer','fixture',?)`, role)
	if err != nil {
		t.Fatal(err)
	}
	user, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(?,?,'A')`, user, account); err != nil {
		t.Fatal(err)
	}
	jobs := newSettlementJobs(t.Context(), db, nil)
	jobs.tasks[user] = &settlementTask{settlementJobStatus: settlementJobStatus{
		ID: "prepared", State: "ready", AssignedShop: store.AssignedShop{AccountID: account, ShopID: "A"},
	}}
	mux := http.NewServeMux()
	registerSettlements(mux, jobs, nil)
	auth := &authentication{db: db, sessions: map[string]loginSession{}}
	h := auth.protect(mux)
	login := authRequest(h, nil, http.MethodPost, "/api/login", `{"username":"importer","password":"fixture"}`)
	if login.Code != http.StatusOK {
		t.Fatal(login.Code, login.Body)
	}
	cookie := login.Result().Cookies()[0]
	if resp := authRequest(h, cookie, http.MethodGet, "/api/workspace/settlements/job", ""); resp.Code != http.StatusOK {
		t.Fatal(resp.Code, resp.Body)
	}
	if _, err := db.Exec(`DELETE FROM user_shops WHERE user_id=?`, user); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []struct{ method, path string }{
		{http.MethodGet, "/api/workspace/settlements/job"},
		{http.MethodPost, "/api/workspace/settlements/import?job=prepared"},
	} {
		if resp := authRequest(h, cookie, endpoint.method, endpoint.path, ""); resp.Code != http.StatusForbidden {
			t.Fatal(resp.Code, resp.Body)
		}
	}
	if state := jobs.status(user).State; state != "ready" {
		t.Fatalf("revoked task changed state: %s", state)
	}
}
