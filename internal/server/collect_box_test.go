package server

import (
	"net/http"
	"path/filepath"
	"testing"

	"order_processor/internal/store"
)

func TestCollectBoxImportPreservesHistoryAndRejectsPartialBatch(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "采集测试")
	if err != nil {
		t.Fatal(err)
	}
	registerCollectBox(nil, http.NewServeMux(), &browserGateway{db: db})
	first := []collectBoxItem{
		{ID: "12", Source: "1688", SourceID: "101", Title: "旧名称"},
		{ID: "13", Source: "1688", SourceID: "101", Title: "历史记录", Owner: "选品组", PublishedShops: "A店、B店"},
		{ID: "15", Source: "1688", SourceID: "102"},
	}
	if err = saveCollectBox(t.Context(), db, account, first); err != nil {
		t.Fatal(err)
	}
	first[0].Title = "更新后"
	if err = saveCollectBox(t.Context(), db, account, first[:1]); err != nil {
		t.Fatal(err)
	}
	if err = saveCollectBox(t.Context(), db, account, []collectBoxItem{{ID: "14"}, {ID: "invalid"}}); err == nil {
		t.Fatal("invalid batch accepted")
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM collect_box_items WHERE account_id=?", account).Scan(&count); err != nil || count != 3 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	var title string
	if err = db.QueryRow("SELECT title FROM collect_box_items WHERE account_id=? AND item_id='12'", account).Scan(&title); err != nil || title != "更新后" {
		t.Fatalf("title=%q err=%v", title, err)
	}
	items, total, err := readCollectBoxItems(t.Context(), db, account, "", true, "", 1)
	if err != nil || total != 2 || len(items) != 2 || items[0].ID == items[1].ID ||
		items[0].Occurrences != 2 || items[1].Occurrences != 2 {
		t.Fatalf("duplicate results=%+v total=%d err=%v", items, total, err)
	}
	items, total, err = readCollectBoxItems(t.Context(), db, account, "历史", true, "published", 1)
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != "13" || items[0].Occurrences != 2 || items[0].Owner != "选品组" {
		t.Fatalf("search results=%+v total=%d err=%v", items, total, err)
	}
	if !items[0].Published || items[0].PublishedShops != "A店、B店" {
		t.Fatalf("published shops=%q", items[0].PublishedShops)
	}
	items, total, err = readCollectBoxItems(t.Context(), db, account, "", true, "unpublished", 1)
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != "12" || items[0].Published || items[0].Occurrences != 2 {
		t.Fatalf("unpublished duplicates=%+v total=%d err=%v", items, total, err)
	}
}
