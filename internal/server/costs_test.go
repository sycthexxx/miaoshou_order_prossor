package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"order_processor/internal/adapters/miaoshou/web/browser"
	"order_processor/internal/store"
)

func TestCostEntries(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	role := testEmployeeRole(t, db, "costs")
	if _, err := db.Exec(`INSERT INTO app_users(username,password,role_id) VALUES('bookkeeper','fixture',?),('other','fixture',NULL)`, role); err != nil {
		t.Fatal(err)
	}
	h := NewWithRuntimeContext(t.Context(), db, dir, &browser.Docker{}, "")
	entryPath := "/api/workspace/costs"
	cookie := func(user string) *http.Cookie {
		t.Helper()
		response := authRequest(h, nil, http.MethodPost, "/api/login", `{"username":"`+user+`","password":"fixture"}`)
		if response.Code != http.StatusOK {
			t.Fatalf("login %s: %s", user, response.Body)
		}
		return response.Result().Cookies()[0]
	}
	denied := cookie("other")
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if status := authRequest(h, denied, method, entryPath, "").Code; status != http.StatusForbidden {
			t.Fatalf("%s without role permission: %d", method, status)
		}
	}
	allowed := cookie("bookkeeper")
	admin := adminSession(t, h)
	namesPath := "/api/workspace/cost-names"
	if resp := authRequest(h, admin, http.MethodPost, namesPath, `{"name":"广告费","kind":"non-shop"}`); resp.Code != http.StatusOK {
		t.Fatal(resp.Code, resp.Body)
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"name":"广告费","amount":"39.08","costDate":"2026-11-30"}`, http.StatusCreated},
		{`{"name":" 广告费 ","amount":"9.9"}`, http.StatusCreated},
		{`{"name":"采购费","amount":"10","costDate":"2026-11-31"}`, http.StatusBadRequest},
		{`{"name":"采购费","amount":"1.234"}`, http.StatusBadRequest},
		{`{"name":"采购费","amount":"0.00"}`, http.StatusBadRequest},
	} {
		response := authRequest(h, admin, http.MethodPost, entryPath, tc.body)
		if response.Code != tc.status {
			t.Fatalf("POST %s: got %d, want %d, %s", tc.body, response.Code, tc.status, response.Body)
		}
	}
	response := authRequest(h, admin, http.MethodGet, entryPath, "")
	var report store.CostPage
	if err := json.Unmarshal(response.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || report.Count != 2 || report.TotalCents != 4898 || len(report.Items) != 2 {
		t.Fatal(response.Code, report)
	}
	newer, older := report.Items[0], report.Items[1]
	if newer.CostDate != "" || older.CostDate != "2026-11-30" || newer.Name != older.Name ||
		newer.ID == older.ID || newer.CreatedBy != "admin" || older.CreatedBy != "admin" || newer.CreatedAt == "" {
		t.Fatal(report.Items)
	}
	if len(report.Names) != 1 || report.Names[0] != "广告费" || newer.HasReceipt {
		t.Fatal(report)
	}
	upload := func(data []byte, name string) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		if err := form.WriteField("name", name); err != nil {
			t.Fatal(err)
		}
		if err := form.WriteField("amount", "12.50"); err != nil {
			t.Fatal(err)
		}
		file, err := form.CreateFormFile("receipt", "receipt.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+entryPath, &body)
		req.AddCookie(admin)
		req.Header.Set("Content-Type", form.FormDataContentType())
		response := httptest.NewRecorder()
		h.ServeHTTP(response, req)
		return response
	}
	for _, invalid := range []string{"<svg/>", "%PDF-1.4\ntruncated"} {
		if response := upload([]byte(invalid), "无效凭据"); response.Code != http.StatusBadRequest {
			t.Fatal(response.Code, response.Body)
		}
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jSscAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	created := upload(png, "广告费")
	var entry store.CostEntry
	if err := json.Unmarshal(created.Body.Bytes(), &entry); err != nil || created.Code != http.StatusCreated || !entry.HasReceipt || entry.ReceiptType != "image/png" {
		t.Fatal(created.Code, created.Body, err)
	}
	receipt := entryPath + "/" + strconv.FormatInt(entry.ID, 10) + "/receipt"
	imageResponse := authRequest(h, admin, http.MethodGet, receipt, "")
	if imageResponse.Code != http.StatusOK || imageResponse.Header().Get("Content-Type") != "image/png" || !bytes.Equal(imageResponse.Body.Bytes(), png) {
		t.Fatal(imageResponse.Code, imageResponse.Header())
	}
	if status := authRequest(h, denied, http.MethodGet, receipt, "").Code; status != http.StatusForbidden {
		t.Fatal("receipt without costs permission:", status)
	}
	if status := authRequest(h, denied, http.MethodGet, namesPath, "").Code; status != http.StatusForbidden {
		t.Fatal("names without costs permission:", status)
	}
	readNames := func() []store.CostName {
		t.Helper()
		resp := authRequest(h, admin, http.MethodGet, namesPath, "")
		var names []store.CostName
		if err := json.Unmarshal(resp.Body.Bytes(), &names); err != nil || resp.Code != http.StatusOK {
			t.Fatal(resp.Code, resp.Body, err)
		}
		return names
	}
	names := readNames()
	if len(names) != 1 {
		t.Fatal(names)
	}
	if resp := authRequest(h, admin, http.MethodDelete, namesPath+"/"+strconv.FormatInt(names[0].ID, 10), ""); resp.Code != http.StatusOK {
		t.Fatal(resp.Code, resp.Body)
	}
	if listed := readNames(); len(listed) != 0 {
		t.Fatal(listed)
	}
	if resp := authRequest(h, admin, http.MethodPost, entryPath, `{"name":"广告费","amount":"1"}`); resp.Code != http.StatusConflict {
		t.Fatal(resp.Code, resp.Body)
	}
	if resp := authRequest(h, admin, http.MethodGet, entryPath, ""); json.Unmarshal(resp.Body.Bytes(), &report) != nil ||
		len(report.Names) != 0 || report.Count != 3 || report.Items[0].Name != "广告费" || !report.Items[0].HasReceipt {
		t.Fatal(resp.Code, resp.Body)
	}
	if resp := authRequest(h, admin, http.MethodPost, namesPath, `{"name":"广告费"}`); resp.Code != http.StatusOK {
		t.Fatal(resp.Code, resp.Body)
	}
	if restored := readNames(); len(restored) != 1 || restored[0] != names[0] {
		t.Fatal(restored)
	}
	account, err := store.Create(db, "cost test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO shop_directory(account_id,shop_id,name) VALUES(?,'a','甲店'),(?,'b','乙店');
	 INSERT INTO user_shops(user_id,account_id,shop_id)
	 SELECT id,?,'a' FROM app_users WHERE username='bookkeeper'
	 UNION ALL SELECT id,?,'a' FROM app_users WHERE username='other'
	 UNION ALL SELECT id,?,'b' FROM app_users WHERE username='other'`, account, account, account, account, account); err != nil {
		t.Fatal(err)
	}
	var employeeID string
	if err := db.QueryRow(`SELECT id FROM app_users WHERE username='other'`).Scan(&employeeID); err != nil {
		t.Fatal(err)
	}
	if resp := authRequest(h, allowed, http.MethodPost, namesPath, `{"name":"广告费","kind":"shop"}`); resp.Code != http.StatusOK {
		t.Fatal(resp.Code, resp.Body)
	}
	var shopNameID int64
	if err := db.QueryRow(`SELECT id FROM cost_names WHERE name='广告费' AND kind='shop'`).Scan(&shopNameID); err != nil {
		t.Fatal(err)
	}
	target := `{"name":"广告费","amount":"12.00","employeeId":` + employeeID
	add := func(actor *http.Cookie, body string, status int) {
		t.Helper()
		if resp := authRequest(h, actor, http.MethodPost, entryPath, body); resp.Code != status {
			t.Fatalf("expected %d: %d %s", status, resp.Code, resp.Body)
		}
	}
	add(allowed, target+`,"costDate":"2026-12"}`, http.StatusConflict)
	add(allowed, target+`,"accountId":"`+account+`","shopId":"b","costDate":"2026-12"}`, http.StatusConflict)
	add(allowed, target+`,"accountId":"`+account+`","shopId":"a","costDate":"2026-12-02"}`, http.StatusCreated)
	add(admin, target+`}`, http.StatusCreated)
	setName := namesPath + "/" + strconv.FormatInt(shopNameID, 10)
	if resp := authRequest(h, allowed, http.MethodPatch, setName, `{"allowEmployee":false,"allowShop":true}`); resp.Code != http.StatusOK {
		t.Fatal(resp.Code, resp.Body)
	}
	add(admin, target+`}`, http.StatusConflict)
	linked, err := store.ReadCosts(t.Context(), db, 1, store.CostFilter{})
	if err != nil || len(linked.Items) < 2 || linked.Items[0].Employee != "other" || linked.Items[0].Shop != "" ||
		linked.Items[1].Employee != "other" || linked.Items[1].Shop != "甲店" {
		t.Fatal(linked, err)
	}
	visible, hidden := linked.Items[1], linked.Items[0]
	otherShop := authRequest(h, admin, http.MethodPost, entryPath, `{"kind":"shop","name":"广告费","amount":"1","accountId":"`+account+`","shopId":"b","costDate":"2026-01"}`)
	var hiddenShop store.CostEntry
	if err := json.Unmarshal(otherShop.Body.Bytes(), &hiddenShop); otherShop.Code != http.StatusCreated || err != nil {
		t.Fatal(otherShop.Code, otherShop.Body, err)
	}
	resp := authRequest(h, allowed, http.MethodGet, entryPath, "")
	var scoped store.CostPage
	if json.Unmarshal(resp.Body.Bytes(), &scoped) != nil || resp.Code != http.StatusOK ||
		scoped.TotalCents != 1200 || len(scoped.Items) != 1 || scoped.Items[0].ID != visible.ID {
		t.Fatalf("employee cost list: %d %s", resp.Code, resp.Body)
	}
	for _, id := range []int64{hidden.ID, hiddenShop.ID, entry.ID} {
		path := entryPath + "/" + strconv.FormatInt(id, 10)
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			resp := authRequest(h, allowed, method, path, target+`,"accountId":"`+account+`","shopId":"a","costDate":"2026-12"}`)
			if resp.Code != http.StatusNotFound {
				t.Fatalf("cost outside viewer scope: %s %d %s", method, resp.Code, resp.Body)
			}
		}
		if resp := authRequest(h, allowed, http.MethodGet, path+"/receipt", ""); resp.Code != http.StatusNotFound {
			t.Fatalf("receipt outside viewer scope: %d %s", resp.Code, resp.Body)
		}
	}
	if resp := authRequest(h, allowed, http.MethodPost, entryPath, `{"name":"广告费","amount":"12"}`); resp.Code != http.StatusBadRequest {
		t.Fatalf("unscoped non-shop entry: %d %s", resp.Code, resp.Body)
	}
	if resp := authRequest(h, allowed, http.MethodDelete, namesPath+"/"+strconv.FormatInt(names[0].ID, 10), ""); resp.Code != http.StatusNotFound {
		t.Fatalf("unscoped non-shop name removal: %d %s", resp.Code, resp.Body)
	}

	for _, tc := range []struct {
		query string
		count int
		cents int64
	}{
		{"?employeeId=" + employeeID, 2, 2400},
		{"?employeeId=" + employeeID + "&accountId=" + account + "&shopId=a", 1, 1200},
		{"?from=2026-12-02&to=2026-12-02&nameId=" + strconv.FormatInt(shopNameID, 10), 1, 1200},
		{"?from=2026-12-02&to=2026-12-02&page=2", 1, 1200},
		{"?from=2026-12-03", 0, 0},
	} {
		resp := authRequest(h, admin, http.MethodGet, entryPath+tc.query, "")
		var got store.CostPage
		if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil || resp.Code != http.StatusOK || got.Count != tc.count || got.TotalCents != tc.cents {
			t.Fatalf("%s: %d %s", tc.query, resp.Code, resp.Body)
		}
	}
	if resp := authRequest(h, admin, http.MethodGet, entryPath+"?from=2026-12-02&to=2026-12-01", ""); resp.Code != http.StatusBadRequest {
		t.Fatal(resp.Code, resp.Body)
	}
	entryURL := entryPath + "/" + strconv.FormatInt(entry.ID, 10)
	edit := `{"name":"广告费","amount":"23.50","costDate":"2026-12-04"}`
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		if resp := authRequest(h, denied, method, entryURL, edit); resp.Code != http.StatusForbidden {
			t.Fatal(method, resp.Code, resp.Body)
		}
	}
	updated := authRequest(h, admin, http.MethodPut, entryURL, edit)
	var edited store.CostEntry
	if err := json.Unmarshal(updated.Body.Bytes(), &edited); err != nil || updated.Code != http.StatusOK ||
		edited.ID != entry.ID || edited.AmountCents != 2350 || edited.CreatedAt != entry.CreatedAt ||
		edited.CreatedBy != entry.CreatedBy || !edited.HasReceipt || edited.ReceiptType != "image/png" {
		t.Fatal(updated.Code, updated.Body, err)
	}
	filtered := entryPath + "?from=2026-12-04&to=2026-12-04"
	checkTotal := func(count int, cents int64) {
		t.Helper()
		resp := authRequest(h, admin, http.MethodGet, filtered, "")
		var got store.CostPage
		if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil || resp.Code != http.StatusOK ||
			got.Count != count || len(got.Items) != count || got.TotalCents != cents ||
			(count == 1 && got.Items[0].ReceiptType != "image/png") {
			t.Fatal(resp.Code, resp.Body, err)
		}
	}
	checkTotal(1, 2350)
	if resp := authRequest(h, admin, http.MethodDelete, entryURL, ""); resp.Code != http.StatusOK {
		t.Fatal(resp.Code, resp.Body)
	}
	checkTotal(0, 0)
	for _, request := range []struct{ method, path string }{
		{http.MethodPut, entryURL}, {http.MethodDelete, entryURL}, {http.MethodGet, receipt},
	} {
		if resp := authRequest(h, admin, request.method, request.path, edit); resp.Code != http.StatusNotFound {
			t.Fatal(request, resp.Code, resp.Body)
		}
	}

	if resp := authRequest(h, admin, http.MethodPost, namesPath, `{"name":"月度成本","kind":"non-shop"}`); resp.Code != http.StatusOK {
		t.Fatal(resp.Code, resp.Body)
	}
	var batchBody bytes.Buffer
	form := multipart.NewWriter(&batchBody)
	for _, field := range [][2]string{{"name", "月度成本"}, {"amount", "12.30"}, {"costDate", "2026-11"}} {
		if err := form.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, fixture := range []struct {
		name string
		data []byte
	}{
		{"one.png", png},
		{"two.pdf", []byte("%PDF-1.4\n%%EOF\n")},
		{"three.png", png},
	} {
		part, err := form.CreateFormFile("receipt", fixture.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(fixture.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	batchReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+entryPath, &batchBody)
	batchReq.AddCookie(admin)
	batchReq.Header.Set("Content-Type", form.FormDataContentType())
	batch := httptest.NewRecorder()
	h.ServeHTTP(batch, batchReq)
	var monthly store.CostEntry
	if err := json.Unmarshal(batch.Body.Bytes(), &monthly); err != nil || batch.Code != http.StatusCreated ||
		monthly.CostDate != "2026-11" || len(monthly.Receipts) != 3 || monthly.Receipts[1].Type != "application/pdf" {
		t.Fatal(batch.Code, batch.Body, err)
	}
	monthlyURL := entryPath + "/" + strconv.FormatInt(monthly.ID, 10)
	pdfURL := monthlyURL + "/receipt?file=" + strconv.FormatInt(monthly.Receipts[1].ID, 10)
	if resp := authRequest(h, admin, http.MethodGet, pdfURL, ""); resp.Code != 200 || resp.Header().Get("Content-Type") != "application/pdf" {
		t.Fatal(resp.Code, resp.Body)
	}
	overlap := authRequest(h, admin, http.MethodGet, entryPath+"?from=2026-11-15&to=2026-11-16", "")
	var monthlyReport store.CostPage
	if err := json.Unmarshal(overlap.Body.Bytes(), &monthlyReport); err != nil || monthlyReport.Count != 1 || monthlyReport.TotalCents != 1230 {
		t.Fatal(overlap.Code, overlap.Body, err)
	}
	var removeBody bytes.Buffer
	remove := multipart.NewWriter(&removeBody)
	for _, field := range [][2]string{{"name", "月度成本"}, {"amount", "12.30"}, {"costDate", "2026-11"}, {"removeReceiptId", strconv.FormatInt(monthly.Receipts[1].ID, 10)}} {
		if err := remove.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := remove.Close(); err != nil {
		t.Fatal(err)
	}
	removeReq := httptest.NewRequest(http.MethodPut, "http://127.0.0.1"+monthlyURL, &removeBody)
	removeReq.AddCookie(admin)
	removeReq.Header.Set("Content-Type", remove.FormDataContentType())
	removed := httptest.NewRecorder()
	h.ServeHTTP(removed, removeReq)
	if err := json.Unmarshal(removed.Body.Bytes(), &monthly); err != nil || removed.Code != 200 || len(monthly.Receipts) != 2 {
		t.Fatal(removed.Code, removed.Body, err)
	}
	if resp := authRequest(h, admin, http.MethodGet, pdfURL, ""); resp.Code != 404 {
		t.Fatal(resp.Code, resp.Body)
	}

}
