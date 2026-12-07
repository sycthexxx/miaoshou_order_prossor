package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"order_processor/internal/store"
)

func TestOrderImportProgressNeedsThisJobsPagesAndScopeVersions(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "test")
	if err != nil {
		t.Fatal(err)
	}
	g := browserGateway{db: db, dataDir: dir}
	run := "2026-11-30T04:00:00.000Z"
	second := "2026-11-30T04:01:00.000Z"
	key := "test-key"
	status := func(want string) {
		t.Helper()
		if got := g.orderImportState(context.Background(), account, key, run); got != want {
			t.Fatalf("status = %s, want %s", got, want)
		}
	}
	jobDir := filepath.Join(dir, "runtime", key)
	if err := os.MkdirAll(jobDir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(jobDir, "sync.json")
	proof := store.OrderImportProof{Files: []string{"page-1.json", "page-2.json"}, Scopes: map[string]string{"waitPurchase": second}}
	save := func(start, state string) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"startedAt": start, "state": state, "orderImport": proof})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	status("pending")
	if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	status("unknown")
	save(second, "completed")
	status("pending")
	save(run, "running")
	status("pending")
	save(run, "completed")
	const insert = "INSERT INTO imported_archives(account_id,file,parser_version) VALUES(?,?,6)"
	exec(insert, account, "page-1.json")
	other, err := store.Create(db, "other")
	if err != nil {
		t.Fatal(err)
	}
	exec(insert, other, "page-2.json")
	const scope = "INSERT INTO order_scope_snapshots(account_id,scope,captured_at,source_files,package_ids) VALUES(?,?,?,'[]','[]')"
	exec(scope, account, "waitPurchase", second)
	status("pending")
	exec(insert, account, "page-2.json")
	status("partial")
	run = "2026-11-30T04:00:00.500Z"
	proof.Scopes["hasPurchase"] = second
	save(run, "completed")
	exec(scope, other, "hasPurchase", second)
	exec(scope, account, "hasPurchase", run)
	status("pending")
	exec("UPDATE order_scope_snapshots SET captured_at=? WHERE account_id=? AND scope='hasPurchase'", second, account)
	status("imported")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	status("imported")
	run = "2026-11-30T05:00:00.000Z"
	status("pending")
}
