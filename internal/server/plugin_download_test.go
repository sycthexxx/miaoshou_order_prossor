package server

import (
	"archive/zip"
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"order_processor/internal/store"
)

func TestPluginDownloadAdminUploadAndEmployeeDownload(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	auth := &authentication{db: db, sessions: map[string]loginSession{}}
	mux := http.NewServeMux()
	registerPluginDownload(mux, db)
	app := auth.protect(mux)
	admin := adminSession(t, app)
	role := testEmployeeRole(t, db, "products")
	if _, err = db.Exec("INSERT INTO app_users(username,password,role_id) VALUES('staff','test',?)", role); err != nil {
		t.Fatal(err)
	}
	staff := authRequest(app, nil, "POST", "/api/login", `{"username":"staff","password":"test"}`).Result().Cookies()[0]
	const endpoint = "/api/workspace/procurement-plugin"
	if got := authRequest(app, staff, "GET", endpoint, ""); got.Code != 200 || strings.TrimSpace(got.Body.String()) != "null" {
		t.Fatal(got.Body.String())
	}
	if got := authRequest(app, nil, "GET", endpoint+"/download", ""); got.Code != 401 {
		t.Fatal(got.Code)
	}
	upload := func(cookie *http.Cookie, data []byte) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		file, err := form.CreateFormFile("file", "采购助手.zip")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write(data); err != nil {
			t.Fatal(err)
		}
		if err = form.Close(); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("PUT", endpoint, &body)
		r.AddCookie(cookie)
		r.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		return w
	}
	var payload bytes.Buffer
	z := zip.NewWriter(&payload)
	manifest, err := z.Create("procurement-helper/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = manifest.Write([]byte(`{"manifest_version":3,"name":"采购助手","version":"0.1.42"}`)); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	if w := upload(staff, payload.Bytes()); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := upload(admin, payload.Bytes()); w.Code != 200 || !strings.Contains(w.Body.String(), "0.1.42") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := upload(admin, []byte("not a ZIP")); w.Code != 400 {
		t.Fatal(w.Code)
	}
	w := authRequest(app, staff, "GET", endpoint+"/download", "")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || !bytes.Equal(payload.Bytes(), w.Body.Bytes()) {
		t.Fatalf("download status=%d headers=%v bytes=%d", w.Code, w.Header(), w.Body.Len())
	}
}
