package store

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"order_processor/internal/adapters/miaoshou/web"
	"order_processor/internal/domain/orders"
)

type countingArchiveDecoder struct {
	web.Decoder
	reads int
}

func (d *countingArchiveDecoder) DecodeArchive(raw []byte, key, name string) (*orders.Archive, error) {
	d.reads++
	return d.Decoder.DecodeArchive(raw, key, name)
}

func TestArchivePollerRetriesReplacementDatabaseAndScopeDependency(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, err := Create(db, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"raw", "snapshots"} {
		if err := os.MkdirAll(filepath.Join(dir, folder, a), 0700); err != nil {
			t.Fatal(err)
		}
	}
	const name = "private-file.json"
	file := filepath.Join(dir, "raw", a, name)
	manifest := `{"version":1,"accountId":"` + a + `","scope":"waitPurchase","capturedAt":"2026-02-03","total":1,"archives":["` + name + `"],"packageIds":["p"]}`
	if err := os.WriteFile(filepath.Join(dir, "snapshots", a, "private-scope.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	body := base64.StdEncoding.EncodeToString([]byte(`{"result":"success","total":1,"page":1,"packageList":[{"opOrderPackageId":"p"}]}`))
	fixed, err := json.Marshal(object{"accountId": a, "capturedAt": "2026-02-01", "endpoint": listEndpoint, "status": 200,
		"requestBody": "source=orderProcess&appPackageTab=waitProcess&purchaseTab=waitPurchase&page=1&pageSize=1", "bodyBase64": body})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1800000000, 0)
	replace := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(file+".tmp", data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file+".tmp", at, at); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(file+".tmp", file); err != nil {
			t.Fatal(err)
		}
	}
	replace(make([]byte, len(fixed)))
	var poller ArchivePoller
	var decoder countingArchiveDecoder
	for i := 0; i < 2; i++ {
		_, err := poller.Replay(db, dir, &decoder, nil)
		if err == nil || !strings.Contains(err.Error(), "2 项归档") || strings.Contains(err.Error(), "private") || decoder.reads != 1 {
			t.Fatalf("pass %d: reads=%d err=%v", i, decoder.reads, err)
		}
	}
	// The explicit replay is independent of the poller's stamps and reports files.
	if _, err := ReplayArchives(db, dir, &decoder); err == nil || !strings.Contains(err.Error(), name) || decoder.reads != 2 {
		t.Fatalf("manual replay: reads=%d err=%v", decoder.reads, err)
	}
	replace(fixed)
	if _, err := db.Exec(`CREATE TRIGGER fail_package BEFORE INSERT ON packages BEGIN SELECT RAISE(ABORT,'test'); END`); err != nil {
		t.Fatal(err)
	}
	if n, err := poller.Replay(db, dir, &decoder, nil); err == nil || n != 0 || decoder.reads != 3 {
		t.Fatalf("replacement not retried: count=%d reads=%d err=%v", n, decoder.reads, err)
	}
	if _, err := db.Exec("DROP TRIGGER fail_package"); err != nil {
		t.Fatal(err)
	}
	if n, err := poller.Replay(db, dir, &decoder, nil); err != nil || n != 1 || decoder.reads != 4 {
		t.Fatalf("recovery: count=%d reads=%d err=%v", n, decoder.reads, err)
	}
	var scopeTime string
	if err := db.QueryRow("SELECT captured_at FROM order_scope_snapshots WHERE account_id=? AND scope='waitPurchase'", a).Scan(&scopeTime); err != nil || scopeTime != "2026-02-03" {
		t.Fatalf("unchanged manifest failed to recover: %q %v", scopeTime, err)
	}
}

func TestReplayContinuesPastFailedFilesAndAccounts(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, err := Create(db, "first")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Create(db, "second")
	if err != nil {
		t.Fatal(err)
	}
	write := func(account, name, endpoint string, status int, body string) {
		t.Helper()
		location := filepath.Join(dir, "raw", StorageKey(db, account))
		if err := os.MkdirAll(location, 0700); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(object{"accountId": StorageKey(db, account), "endpoint": endpoint, "capturedAt": "2026-01-01T00:00:00Z", "status": status, "bodyBase64": base64.StdEncoding.EncodeToString([]byte(body))})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(location, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(a, "01.json", listEndpoint, 502, "<html>bad gateway</html>")
	write(a, "02-broken.json", listEndpoint, 200, "{")
	write(a, "03.json", listEndpoint, 200, `{"result":"success","packageList":[{"opOrderPackageId":"p1","shopId":"s"}]}`)
	write(b, "04.json", productEndpoint, 200, `{"result":"success","itemList":[{"platform":"tiktok","shopId":"s","platformItemId":"p"}]}`)
	published := map[string]OrderChanges{}
	callback := func(account string, c OrderChanges) { published[account] |= c }
	n, err := ReplayArchivesWithOrderUpdates(db, dir, web.Decoder{}, callback)
	if n != 2 || err == nil || !strings.Contains(err.Error(), "02-broken.json") || strings.Contains(err.Error(), "01.json") {
		t.Fatalf("count %d, replay error %v", n, err)
	}
	if published[a] != OrderViewsChanged|ProcurementChanged|SalesChanged|ShopMetadataChanged ||
		published[b] != OrderViewsChanged|ProcurementChanged|ShopMetadataChanged {
		t.Fatalf("committed changes: %v", published)
	}
	clear(published)
	write(a, "02-broken.json", listEndpoint, 200, `{"result":"success","packageList":[{"opOrderPackageId":"recovered"}]}`)
	n, err = ReplayArchivesWithOrderUpdates(db, dir, web.Decoder{}, callback)
	if err != nil || n != 1 || len(published) != 1 || published[a]&SalesChanged == 0 {
		t.Fatalf("retry %d, %v, %v", n, published, err)
	}
}

func TestOldAllHistoryManifestDoesNotReadArchivedPages(t *testing.T) {
	raw := []byte(`{"version":1,"accountId":"test","scope":"all","capturedAt":"2026-01-01T00:00:00Z","total":1,"archives":["old.json"],"packageIds":["p1"]}`)
	scope, err := (web.Decoder{}).DecodeScope(raw, "test", func(file string) ([]byte, error) {
		t.Fatalf("read unused all-history page %s", file)
		return nil, nil
	})
	if err != nil || scope != nil {
		t.Fatal(scope, err)
	}
}
