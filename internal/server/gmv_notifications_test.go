package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"order_processor/internal/store"
)

func TestGMVNotificationSettingsAndDeliveryClaim(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "Test account")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerGMVNotifications(nil, mux, db, dir, nil, nil)
	request := func(method, body string, admin bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/workspace/gmv-notifications", strings.NewReader(body))
		r = r.WithContext(context.WithValue(r.Context(), userContextKey{}, loginUser{IsAdmin: admin}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := request("GET", "", false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	legacyFile := filepath.Join(dir, "runtime", store.StorageKey(db, account), "gmv-notifications.json")
	if err := saveSyncSettings(legacyFile, gmvNotificationSettings{Webhook: "https://open.feishu.cn/open-apis/bot/v2/hook/test-token", Times: []string{"18:30"}}); err != nil {
		t.Fatal(err)
	}
	if w := request("GET", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"times":["18:30"]`) || strings.Contains(w.Body.String(), "test-token") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("PUT", `{"enabled":true,"times":["07:00"],"webhook":"https://example.org"}`, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	for _, body := range []string{
		`{"enabled":true,"times":["12:00","07:00","07:00"],"webhook":"https://open.feishu.cn/open-apis/bot/v2/hook/test-token"}`,
		`{"enabled":true,"times":["07:00","12:00"],"webhook":""}`,
	} {
		w := request("PUT", body, true)
		var config struct {
			Configured bool
			Times      []string
		}
		if w.Code != 200 || strings.Contains(w.Body.String(), "test-token") ||
			json.Unmarshal(w.Body.Bytes(), &config) != nil || !config.Configured || strings.Join(config.Times, ",") != "07:00,12:00" {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	claimed := 0
	if _, err := db.Exec("INSERT INTO gmv_notification_sends(account_id,slot,status) VALUES(?,'2026-11-29 06:00','sent')", account); err != nil {
		t.Fatal(err)
	}
	for _, slot := range []string{"2026-11-29 06:00", "2026-11-29 07:00", "2026-11-29 07:00", "2026-11-29 12:00"} {
		if err := dispatchGMVNotification(context.Background(), db, slot, func() error {
			claimed++
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if w := request("GET", "", true); claimed != 2 || w.Code != 200 || !strings.Contains(w.Body.String(), `"slot":"2026-11-29 12:00","status":"sent"`) {
		t.Fatal(claimed, w.Code, w.Body.String())
	}
}

type notificationTransport func(*http.Request) (*http.Response, error)

func (f notificationTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestManualGMVNotificationUsesCachedCardWhileSchedulePaused(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "Test")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Create(db, "Other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO packages(account_id,package_id,payload,captured_at,source_file)
	 VALUES(?,'fixture','{"shopId":"shop-1","shopName":"Shop 1"}','2026','fixture')`, other); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveUser(t.Context(), db, 0, store.UserInput{Username: "员工", Password: "fixture", Shops: []store.AssignedShop{{AccountID: other, ShopID: "shop-1"}}}); err != nil {
		t.Fatal(err)
	}
	cache := &dailySalesCache{db: db, notifications: &orderEventNotifications{}}
	delivered := 0
	refreshedAt := time.Date(2026, time.November, 30, 6, 23, 11, 0, time.UTC)
	client := &http.Client{Transport: notificationTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		payload, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(payload), "20.00") || !strings.Contains(string(payload), "7.66") || !strings.Contains(string(payload), "员工") || !strings.Contains(string(payload), "interactive") {
			t.Fatalf("unexpected card: %s, %v", payload, err)
		}
		if !strings.Contains(string(payload), "GMV 统计时间 2026-11-30 14:23:11 北京时间") {
			t.Fatalf("card did not use the latest GMV snapshot time: %s", payload)
		}
		delivered++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0}`))}, nil
	})}
	mux := http.NewServeMux()
	registerGMVNotifications(nil, mux, db, dir, cache, client)
	request := func(method, suffix, body string, admin bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/workspace/gmv-notifications"+suffix, strings.NewReader(body))
		r = r.WithContext(context.WithValue(r.Context(), userContextKey{}, loginUser{IsAdmin: admin}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := request("POST", "/send", "", false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/send", "", true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := request("PUT", "", `{"enabled":false,"times":["07:00"],"webhook":"https://open.feishu.cn/open-apis/bot/v2/hook/test-token"}`, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("POST", "/send", "", true); w.Code != 503 {
		t.Fatal(w.Code)
	}
	day := store.SalesDate(time.Now())
	cache.entries.Store(account, &dailySalesEntry{snapshot: dailySalesSnapshot{
		Days: map[string]*store.DailySales{day: {CNYCents: 1234}}, RefreshedAt: refreshedAt.Add(-time.Minute),
	}})
	if w := request("POST", "/send", "", true); w.Code != 503 || delivered != 0 {
		t.Fatal(delivered, w.Code, w.Body.String())
	}
	otherDay := &store.DailySales{CNYCents: 766}
	cache.entries.Store(other, &dailySalesEntry{snapshot: dailySalesSnapshot{
		Days:        map[string]*store.DailySales{day: otherDay},
		Shops:       map[string]map[string]*store.DailySales{day: {"shop-1": otherDay}},
		RefreshedAt: refreshedAt,
	}})
	if w := request("POST", "/send", "", true); delivered != 1 || w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"sent"`) || strings.Contains(w.Body.String(), "test-token") {
		t.Fatal(delivered, w.Code, w.Body.String())
	}
}

func TestNotificationReadsOnlySharedSalesMap(t *testing.T) {
	notices := &orderEventNotifications{}
	cache := &dailySalesCache{notifications: notices}
	cache.entries.Store("1", &dailySalesEntry{snapshot: dailySalesSnapshot{Days: map[string]*store.DailySales{"2026-11-29": {CNYCents: 321}}}})
	got, err := cache.snapshot("1", false, true)
	if err != nil || got.Days["2026-11-29"].CNYCents != 321 {
		t.Fatal(got, err)
	}
	notices.publishChanges("1", store.OrderViewsChanged)
	got, err = cache.snapshot("1", false, true)
	if err != nil || got.Days["2026-11-29"].CNYCents != 321 {
		t.Fatal("物流或厂家更新不应使 GMV 缓存失效", got, err)
	}
	notices.publishChanges("1", store.OrderViewsChanged|store.SalesChanged)
	got, err = cache.snapshot("1", false, true)
	if err != nil || got.Days != nil {
		t.Fatal(got, err)
	}
}

func TestPausedNotificationsKeepManualSendWarmOnlyOnSalesOrShopChanges(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "local")
	if err != nil {
		t.Fatal(err)
	}
	notices := &orderEventNotifications{}
	cache := &dailySalesCache{db: db, notifications: notices}
	settings := func() (gmvNotificationSettings, error) {
		return gmvNotificationSettings{Webhook: "https://open.feishu.cn/open-apis/bot/v2/hook/fixture"}, nil
	}
	var warm gmvWarmState
	if err := processGMVNotification(t.Context(), db, cache, nil, settings, &warm); err != nil {
		t.Fatal(err)
	}
	if cached, _ := cache.snapshot(account, false, true); cached.Days == nil {
		t.Fatal("manual send cache is cold")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	notices.publishChanges(account, store.OrderViewsChanged)
	if err := processGMVNotification(t.Context(), db, cache, nil, settings, &warm); err != nil {
		t.Fatal("paused scheduler queried the database for a logistics change", err)
	}
	notices.publishChanges(account, store.SalesChanged)
	before := warm
	if err := processGMVNotification(t.Context(), db, cache, nil, settings, &warm); err == nil || warm != before {
		t.Fatal("failed refresh must remain retryable")
	}
}
