package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"order_processor/internal/store"
)

func TestEmployeeShopAccessAcrossAccounts(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	accounts := make([]string, 2)
	grants := make([]store.AssignedShop, 2)
	for i := range accounts {
		account, err := store.Create(db, fmt.Sprintf("Miaoshou %d", i+1))
		if err != nil {
			t.Fatal(err)
		}
		accounts[i] = account
		// The same shop ID can be observed under distinct accounts.
		granted, other := "s1", "s2"
		if i == 1 {
			granted, other = other, granted
		}
		grants[i] = store.AssignedShop{AccountID: account, ShopID: granted}
		for _, row := range [][2]string{{"visible", granted}, {"hidden", other}} {
			payload := fmt.Sprintf(`{"opOrderPackageId":%q,"shopId":%q,"shopName":%q,"platformOrderSn":%q,"platform":"tiktok","appPackageStatus":"wait_seller_send","appPackageOperateStatus":"wait_process","appPurchaseStatus":"0","items":[{"opOrderItemId":"i","quantity":1}]}`,
				row[0], row[1], row[1], row[0]+"-order")
			exec("INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES(?,?,?,'2026','fixture')", account, row[0], payload)
			exec("INSERT INTO order_events(account_id,message_id,order_number,kind,captured_at) VALUES(?,?,?,'new_order','2026')", account, row[0], row[0]+"-order")
			exec(`INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file)
				VALUES(?,'tiktok',?,'p',?,'2026','fixture')`, account, row[1], fmt.Sprintf(`{"title":%q,"status":"onsale"}`, row[0]+"-product"))
		}
	}
	const publicSupplier = "shared manufacturer"
	exec("INSERT INTO suppliers(id,account_id,platform,name) VALUES(1,?,'1688',?)", accounts[0], publicSupplier)
	exec(`INSERT INTO supplier_evidence(account_id,package_id,purchase_id,supplier_id,order_no,purchase_no,captured_at,source_file)
		VALUES(?,'visible','1',1,'visible-order','1','2026','fixture'),(?,'hidden','2',1,'hidden-order','2','2026','fixture')`, accounts[0], accounts[0])
	exec(`INSERT INTO source_suppliers(account_id,source,site,product_id,supplier_id,updated_at)
		VALUES(?,'1688','','shared-offer',1,'2026')`, accounts[0])
	exec(`INSERT INTO packing_jobs(id,account_id,name,source_key,state,interval_seconds,created_at,updated_at)
		VALUES(1,?,'visible job','s','completed',3,'2026','2026'),(2,?,'mixed job','s','completed',3,'2026','2026')`, accounts[0], accounts[0])
	exec(`INSERT INTO packing_job_items(job_id,package_id,request_json,lines_json,state)
		VALUES(1,'visible','{}','[]','completed'),(2,'visible','{}','[]','completed'),(2,'hidden','{}','[]','completed')`)
	role := testEmployeeRole(t, db, "orders", "products", "procurement", "tasks")
	if _, err := store.SaveUser(t.Context(), db, 0, store.UserInput{RoleID: &role, Username: "staff", Password: "test-password", Shops: grants}); err != nil {
		t.Fatal(err)
	}
	handler := NewWithRuntimeContext(nil, db, dir, nil, "")
	login := func(username, password string) *http.Cookie {
		t.Helper()
		record := httptest.NewRecorder()
		handler.ServeHTTP(record, httptest.NewRequest("POST", "http://localhost/api/login", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, username, password))))
		if record.Code != 200 {
			t.Fatal(record.Code, record.Body.String())
		}
		return record.Result().Cookies()[0]
	}
	staff := login("staff", "test-password")
	admin := login("admin", "123456")
	request := func(cookie *http.Cookie, method, path string, want int) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		r := httptest.NewRequest(method, "http://localhost/api"+path, nil)
		r.AddCookie(cookie)
		handler.ServeHTTP(recorder, r)
		if recorder.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, recorder.Code, want, recorder.Body.String())
		}
		return recorder.Body.String()
	}
	var available []store.Account
	if err := json.Unmarshal([]byte(request(staff, "GET", "/accounts", 200)), &available); err != nil || len(available) != 2 {
		t.Fatal(available, err)
	}
	for _, account := range accounts {
		path := "/accounts/" + account
		for _, resource := range []string{"/orders", "/order-events?after=0"} {
			got := request(staff, "GET", path+resource, 200)
			if !strings.Contains(got, "visible-order") || strings.Contains(got, "hidden-order") {
				t.Fatal(path+resource, got)
			}
		}
		request(staff, "GET", path+"/packages/hidden/amount-detail", 404)
		request(staff, "GET", path+"/packages/hidden/tracking", 404)
		request(staff, "POST", path+"/packages/hidden/packing", 404)
		request(staff, "GET", path+"/first-mile/runs", 403)
	}
	for _, resource := range []string{"orders", "products"} {
		type workspaceReply struct {
			Items []struct {
				AccountID string `json:"accountId"`
				ShopID    string `json:"shopId"`
			}
			Total int
		}
		check := func(path string, want []store.AssignedShop) {
			t.Helper()
			var got workspaceReply
			if err := json.Unmarshal([]byte(request(staff, "GET", path, 200)), &got); err != nil || got.Total != len(want) || len(got.Items) != len(want) {
				t.Fatal(path, got, err)
			}
			owners := map[store.AssignedShop]bool{}
			for _, row := range got.Items {
				owners[store.AssignedShop{AccountID: row.AccountID, ShopID: row.ShopID}] = true
			}
			for _, grant := range want {
				if !owners[grant] {
					t.Fatal(path, owners)
				}
			}
		}
		path := "/workspace/" + resource
		check(path, grants)
		check(path+"?account="+accounts[0]+"&shop=s1", grants[:1])
		request(staff, "GET", path+"?account="+accounts[0]+"&shop=s2", 404)
		if resource == "orders" {
			shopQuery := func(shops []store.AssignedShop) string {
				encoded, err := json.Marshal(shops)
				if err != nil {
					t.Fatal(err)
				}
				return path + "?shops=" + url.QueryEscape(string(encoded))
			}
			check(shopQuery(append(slices.Clone(grants), grants[0])), grants)
			request(staff, "GET", shopQuery([]store.AssignedShop{{AccountID: accounts[0], ShopID: "s2"}}), 403)
			request(staff, "GET", path+"?shops=%5B%5D", 400)
		}
	}
	request(staff, "GET", "/accounts/"+accounts[0]+"/procurement?shop=s2", 404)
	path := "/accounts/" + accounts[0]
	request(staff, "PUT", "/users/shops/alias", 403)
	aliasRequest := httptest.NewRequest("PUT", "http://localhost/api/users/shops/alias",
		strings.NewReader(fmt.Sprintf(`{"accountId":%q,"shopId":"s1","alias":"  测试别名  "}`, accounts[0])))
	aliasRequest.AddCookie(admin)
	aliasResult := httptest.NewRecorder()
	handler.ServeHTTP(aliasResult, aliasRequest)
	if aliasResult.Code != 200 || !strings.Contains(aliasResult.Body.String(), `"alias":"测试别名"`) {
		t.Fatal(aliasResult.Code, aliasResult.Body.String())
	}
	var catalog []store.ShopOption
	if err := json.Unmarshal([]byte(request(admin, "GET", "/users/shops", 200)), &catalog); err != nil {
		t.Fatal(err)
	}
	for _, shop := range catalog {
		want := ""
		if shop.AccountID == accounts[0] && shop.ShopID == "s1" {
			want = "测试别名"
		}
		if shop.Alias != want || shop.Name != shop.ShopID {
			t.Fatal(shop)
		}
	}
	got := request(staff, "GET", path+"/suppliers", 200)
	if !strings.Contains(got, publicSupplier) || !strings.Contains(got, "shared-offer") || !strings.Contains(got, "visible-order") || strings.Contains(got, "hidden-order") {
		t.Fatal(got)
	}
	got = request(staff, "GET", path+"/packing-jobs", 200)
	if !strings.Contains(got, "visible job") || strings.Contains(got, "mixed job") {
		t.Fatal(got)
	}
	request(staff, "GET", path+"/packing-jobs/2", 404)
	request(staff, "POST", path+"/packing-jobs/2/rerun", 404)
	request(staff, "POST", path+"/packing-jobs/2/cancel", 404)
	if got = request(admin, "GET", path+"/orders", 200); !strings.Contains(got, "hidden-order") {
		t.Fatal(got)
	}
}
