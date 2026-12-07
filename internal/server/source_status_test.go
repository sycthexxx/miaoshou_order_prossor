package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"order_processor/internal/store"
	"path/filepath"
	"strings"
	"testing"
)

func TestMarkUnassignedDeadSourceWithoutURL(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, _ := store.Create(db, "a")
	other, _ := store.Create(db, "b")
	if _, err = db.Exec(`INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file)
		VALUES(?,'tiktok','s','p','{"sourceList":[{"source":"1688","sourceSite":"cn","sourceItemId":"dead-link"}]}','2026','fixture');
		INSERT INTO packages(account_id,package_id,payload,captured_at,source_file)
		VALUES(?,'pkg','{"opOrderPackageId":"pkg","platform":"tiktok","shopId":"s","appPackageStatus":"wait_seller_send","appPackageOperateStatus":"wait_process","appPurchaseStatus":"0","items":[{"opOrderItemId":"item","platformItemId":"p","quantity":"2"}]}','2026','fixture')`, account, account); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	cache := procurementRoutes(mux, db)
	sourceStatusRoutes(mux, db, cache)
	key := `source:["1688","cn","dead-link"]`
	check := func(wantState string, wantUnassigned int) {
		t.Helper()
		d, err := cache.get(procurementCacheKey{account: account}, false)
		if err != nil {
			t.Fatal(err)
		}
		groups := d["groups"].([]map[string]any)
		if len(groups) != 1 || groups[0]["key"] != key || groups[0]["sourceStatus"].(store.SourceStatus).State != wantState ||
			d["quantity"] != int64(2) || d["unassignedSources"] != wantUnassigned {
			t.Fatalf("unexpected summary: %#v", d)
		}
	}
	put := func(id, sourceKey, state string, code int) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"sourceKey": sourceKey, "state": state})
		r := httptest.NewRequest("PUT", "/api/accounts/"+id+"/procurement/source-status", strings.NewReader(string(body)))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	check("unknown", 1)
	put(other, key, "invalid", 400)
	put(account, `source:["1688","","dead-link"]`, "invalid", 400)
	put(account, key, "invalid", 200)
	check("invalid", 0)
	put(account, key, "valid", 200)
	check("valid", 1)
}

func TestSourceStatusUpdatesWholeCachedSummaryAndPreservesTotal(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, _ := store.Create(db, "a")
	other, _ := store.Create(db, "b")
	_, err = db.Exec(`INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file) VALUES(?,'tiktok','s','p','{"sourceList":[{"source":"1688","sourceItemId":"100"}]}','2026','fixture')`, a)
	if err != nil {
		t.Fatal(err)
	}
	loads := 0
	failGift := false
	cache := &procurementCache{load: func(key procurementCacheKey) (map[string]any, error) {
		account := key.account
		loads++
		if failGift && key.gifts {
			return nil, errors.New("temporary failure")
		}
		status, err := store.GetSourceStatus(db, account, "100")
		return map[string]any{"groups": []map[string]any{{"sourceStatus": status, "url": "https://detail.1688.com/offer/100.html", "variants": []map[string]any{{"spec": "M", "quantity": int64(8)}}}}, "quantity": 8, "packages": 3}, err
	}}
	ch, stop, err := cache.subscribe(procurementCacheKey{account: a})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	initial := takeSnapshot(t, ch)
	gift, stopGift, err := cache.subscribe(procurementCacheKey{account: a, gifts: true})
	if err != nil {
		t.Fatal(err)
	}
	defer stopGift()
	takeSnapshot(t, gift)
	mux := http.NewServeMux()
	sourceStatusRoutes(mux, db, cache)
	put := func(account, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("PUT", "/api/accounts/"+account+"/source-status/100", strings.NewReader(body))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	body := `{"state":"invalid","source":"plugin","reason":"商品已下架","evidence":"offer_removed"}`
	w := put(a, body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"changed":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, updates := range []<-chan map[string]any{ch, gift} {
		d := takeSnapshot(t, updates)
		if d["quantity"] != 8 || d["packages"] != 3 || d["revision"].(int64) <= initial["revision"].(int64) || d["groups"].([]map[string]any)[0]["sourceStatus"].(store.SourceStatus).State != "invalid" {
			t.Fatal(d)
		}
	}
	cached, _ := cache.get(procurementCacheKey{account: a}, false)
	snapshot, found := summaryOfferSnapshot(cached, a, "100")
	if !found || snapshot["sourceStatus"].(store.SourceStatus).State != "invalid" {
		t.Fatal("direct-open snapshot lost source status", snapshot)
	}
	before := loads
	w = put(a, body)
	if w.Code != 200 || loads != before {
		t.Fatal("same status rebuilt summary", loads, before)
	}
	select {
	case <-ch:
		t.Fatal("same status pushed duplicate")
	default:
	}
	if w = put(other, body); w.Code != 400 {
		t.Fatal("foreign source accepted", w.Code)
	}
	if w = put(a, `{"state":"invalid","source":"plugin","reason":"login failed"}`); w.Code != 400 {
		t.Fatal("inconclusive failure accepted", w.Code)
	}
	w = put(a, `{"state":"invalid","source":"manual","reason":"人工确认"}`)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	takeSnapshot(t, ch)
	takeSnapshot(t, gift)
	before = loads
	w = put(a, `{"state":"valid","source":"plugin"}`)
	if w.Code != 200 || loads != before || !strings.Contains(w.Body.String(), `"retainedManual":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	failGift = true
	w = put(a, `{"state":"valid","source":"manual"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"cacheRefreshed":false`) {
		t.Fatal(w.Body.String())
	}
	d := takeSnapshot(t, ch)
	if d["groups"].([]map[string]any)[0]["sourceStatus"].(store.SourceStatus).State != "valid" {
		t.Fatal(d)
	}
	before, failGift = loads, false
	if err := replaySyncedOrders(db, t.TempDir(), cache, &orderEventNotifications{}, &store.ArchivePoller{}); err != nil {
		t.Fatal(err)
	}
	d = takeSnapshot(t, gift)
	if loads != before+1 || d["groups"].([]map[string]any)[0]["sourceStatus"].(store.SourceStatus).State != "valid" {
		t.Fatal("failed gift scope did not recover on its own", loads-before, d)
	}
}
