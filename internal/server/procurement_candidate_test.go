package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"order_processor/internal/store"
)

func TestCandidateHandoffIsLimitedToChosenGroupAndCurrentLease(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := store.Create(db, "first")
	if err != nil {
		t.Fatal(err)
	}
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	role := testEmployeeRole(t, db, "procurement")
	run("INSERT INTO app_users(id,username,password,role_id) VALUES(2,'worker','pw',?)", role)
	run("INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(2,?,'allowed')", account)
	const offer = `{"source":"1688","sourceItemId":"42","sourceItemUrl":"https://detail.1688.com/offer/42.html"}`
	const alternatives = offer + `,{"source":"yangkeduo","sourceItemId":"77","sourceItemUrl":"https://mobile.yangkeduo.com/goods.html?goods_id=77"}`
	add := func(shop, product, sources string, quantities ...int) {
		t.Helper()
		run(`INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file)
			VALUES(?,'tiktok',?,?,?,'2026','fixture')`, account, shop, product, `{"sourceList":[`+sources+`]}`)
		for i, qty := range quantities {
			pkg := shop + product + strconv.Itoa(i)
			payload := fmt.Sprintf(`{"opOrderPackageId":%q,"shopId":%q,"platform":"tiktok","appPackageStatus":"wait_seller_send","appPackageOperateStatus":"wait_audit","appPurchaseStatus":"0","items":[{"opOrderItemId":"i","platformItemId":%q,"skuSubName":"M","quantity":%d}]}`, pkg, shop, product, qty)
			run("INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES(?,?,?,'2026','fixture')", account, pkg, payload)
		}
	}
	add("allowed", "chosen", alternatives, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1)
	add("allowed", "otherCandidate", alternatives, 8)
	add("allowed", "existing", offer, 5)
	add("hidden", "chosen", alternatives, 33)
	mux := http.NewServeMux()
	procurementRoutes(mux, db)
	registerSupplierLocks(mux, db)
	h := (&authentication{db: db, sessions: map[string]loginSession{}}).protect(mux)
	result := authRequest(h, nil, "POST", "/api/procurement/session/login", `{"username":"worker","password":"pw"}`)
	var login struct{ Token string }
	if result.Code != http.StatusOK || json.Unmarshal(result.Body.Bytes(), &login) != nil || login.Token == "" {
		t.Fatal("plugin login failed", result.Code)
	}
	get := func(id, query string, status int) map[string]any {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/accounts/"+account+"/procurement/offers/"+id+query, nil)
		req.Header.Set("Authorization", "Bearer "+login.Token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("GET %s%s: got %d, want %d: %s", id, query, w.Code, status, w.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	quantity := func(r map[string]any) float64 {
		t.Helper()
		return r["snapshot"].(map[string]any)["variants"].([]any)[0].(map[string]any)["quantity"].(float64)
	}
	acquire := func(user, supplier int64) store.SupplierLease {
		t.Helper()
		lease, err := store.AcquireSupplier(t.Context(), db, account, store.SupplierLease{UserID: user, Supplier: supplier})
		if err != nil {
			t.Fatal(err)
		}
		return lease
	}
	lease := acquire(2, 0)
	const key = `unresolved:多个候选货源，待确认:["tiktok","allowed","chosen"]`
	const other = `unresolved:多个候选货源，待确认:["tiktok","allowed","otherCandidate"]`
	const hidden = `unresolved:多个候选货源，待确认:["tiktok","hidden","chosen"]`
	const aliKey = `["1688","","42"]`
	const pddKey = `["yangkeduo","","77"]`
	query := func(group string, id int64) string {
		return "?candidateGroup=" + url.QueryEscape(group) + "&candidateKey=" + url.QueryEscape(aliKey) + "&leaseId=" + strconv.FormatInt(id, 10)
	}
	webLogin := authRequest(h, nil, "POST", "/api/login", `{"username":"worker","password":"pw"}`)
	if webLogin.Code != 200 {
		t.Fatal("web login", webLogin.Code)
	}
	web := webLogin.Result().Cookies()[0]
	admin := adminSession(t, h)
	selectionURL := "/api/accounts/" + account + "/procurement/candidate-selection"
	selectCandidate := func(group, candidate string, id int64, status int) {
		t.Helper()
		body, _ := json.Marshal(store.CandidateSelection{Group: group, Key: candidate, LeaseID: id})
		w := authRequest(h, web, "POST", selectionURL, string(body))
		if w.Code != status {
			t.Fatalf("select %s; %s: %d %s", group, candidate, w.Code, w.Body.String())
		}
	}
	get("42", query(key, lease.ID), 409)
	selectCandidate(hidden, aliKey, lease.ID, 404)
	selectCandidate(key, `["1688","","unknown"]`, lease.ID, 404)
	selectCandidate(key, aliKey, lease.ID+1, 409)
	summaryURL := "/api/accounts/" + account + "/procurement"
	readTotals := func() [3]int {
		t.Helper()
		w := authRequest(h, web, "GET", summaryURL, "")
		var summary struct{ Quantity, UnresolvedQuantity, Packages int }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &summary) != nil {
			t.Fatal("reading totals", w.Code)
		}
		return [3]int{summary.Quantity, summary.UnresolvedQuantity, summary.Packages}
	}
	before := readTotals()
	if before != [3]int{31, 26, 17} {
		t.Fatal("unexpected fixture totals", before)
	}
	selectCandidate(other, aliKey, lease.ID, 200)
	selectCandidate(key, aliKey, lease.ID, 200)
	selectCandidate(key, aliKey, lease.ID, 200)
	request := httptest.NewRequest("POST", selectionURL, strings.NewReader("{}"))
	request.Header.Set("Authorization", "Bearer "+login.Token)
	pluginWrite := httptest.NewRecorder()
	h.ServeHTTP(pluginWrite, request)
	if pluginWrite.Code != 403 {
		t.Fatal("plugin changed web selection", pluginWrite.Code)
	}
	r := get("42", query(key, lease.ID), 200)
	snap := r["snapshot"].(map[string]any)
	if quantity(r) != 18 || snap["candidateGroup"] != key || snap["candidateKey"] != aliKey || snap["leaseId"] != float64(lease.ID) {
		t.Fatal(r)
	}
	selectCandidate(key, pddKey, lease.ID, 200)
	get("42", query(key, lease.ID), 409)
	if quantity(get("42", query(other, lease.ID), 200)) != 8 {
		t.Fatal("changing one card affected a different card")
	}
	lockPath := "/api/accounts/" + account + "/supplier-locks"
	for _, item := range []struct {
		cookie *http.Cookie
		owner  bool
	}{{web, true}, {admin, false}} {
		w := authRequest(h, item.cookie, "GET", lockPath, "")
		var rows []store.SupplierPurchase
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &rows) != nil || len(rows) != 1 {
			t.Fatal("leases", w.Code, w.Body.String())
		}
		if item.owner {
			if rows[0].CandidateSelections[key] != pddKey || rows[0].CandidateSelections[other] != aliKey {
				t.Fatal("missing owner selections", rows)
			}
		} else if rows[0].ID != 0 || len(rows[0].CandidateSelections) != 0 {
			t.Fatal("leaked selections to other employee", rows)
		}
	}
	selectCandidate(key, aliKey, lease.ID, 200)
	if after := readTotals(); after != before {
		t.Fatal("reselecting changed the summary", before, after)
	}
	if quantity(get("42", "", 200)) != 5 {
		t.Fatal("ordinary lookup included unresolved demand")
	}
	if got := get("77", query(key, lease.ID), 200); got["found"] != false {
		t.Fatal(got)
	}
	if got := get("42", query(hidden, lease.ID), 200); got["found"] != false {
		t.Fatal(got)
	}
	get("42", query(key, lease.ID)+"&shop=hidden", 404)
	for _, q := range []string{"?candidateGroup=", "?leaseId=123", "?candidateGroup=%ZZ", query(key, 0), query("invalid", lease.ID), query(key, lease.ID) + "&candidateGroup="} {
		get("42", q, 400)
	}
	// The candidate group's own unassigned lease does not override the offer's actual supplier lock.
	run("INSERT INTO suppliers(id,account_id,platform,name) VALUES(5,?,'1688','supplier')", account)
	run("INSERT INTO source_suppliers(account_id,source,site,product_id,supplier_id,updated_at) VALUES(?,'1688','','42',5,'2026')", account)
	actual := acquire(1, 5)
	get("42", query(key, lease.ID), 409)
	selectCandidate(key, aliKey, lease.ID, 409)
	if err := store.ReleaseSupplier(t.Context(), db, account, actual); err != nil {
		t.Fatal(err)
	}
	if err := store.ReleaseSupplier(t.Context(), db, account, lease); err != nil {
		t.Fatal(err)
	}
	get("42", query(key, lease.ID), 409)
	reacquired := acquire(2, 0)
	get("42", query(key, reacquired.ID), 409)
	if err := store.ReleaseSupplier(t.Context(), db, account, reacquired); err != nil {
		t.Fatal(err)
	}
	next := acquire(1, 0)
	get("42", query(key, next.ID), 409)
}
