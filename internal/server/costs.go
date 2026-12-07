package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"order_processor/internal/store"
)

var costAmountPattern = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,2})?$`)

const maxCostReceipt = 10 << 20

func validCostName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 80
}

func readCostReceipt(file io.Reader) ([]byte, string, error) {
	data, err := io.ReadAll(io.LimitReader(file, maxCostReceipt+1))
	if err != nil || len(data) == 0 || len(data) > maxCostReceipt {
		return nil, "", errors.New("凭据文件读取失败或超过 10 MB")
	}
	if http.DetectContentType(data) == "application/pdf" && bytes.HasSuffix(bytes.TrimRight(data, "\x00\t\n\f\r "), []byte("%%EOF")) {
		return data, "application/pdf", nil
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || int64(config.Width)*int64(config.Height) > 64000000 {
		return nil, "", errors.New("请选择有效的 PDF、PNG、JPEG 或 GIF 文件")
	}
	return data, "image/" + format, nil
}

// Read and spool one receipt at a time before acquiring the database write lock.
func readCostMultipart(r *http.Request) (map[string]string, store.CostReceiptChanges, func(), error) {
	fields := map[string]string{}
	var changes store.CostReceiptChanges
	var dir string
	cleanup := func() {
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
	}
	read := func() error {
		parts, err := r.MultipartReader()
		if err != nil {
			return err
		}
		for {
			part, err := parts.NextPart()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			key := part.FormName()
			if key == "receipt" {
				name := part.FileName()
				if name == "" || len(name) > 512 {
					return errors.New("凭据文件名无效")
				}
				data, kind, err := readCostReceipt(part)
				if err != nil {
					return err
				}
				if dir == "" {
					dir, err = os.MkdirTemp("", "cost-receipts-")
					if err != nil {
						return errors.New("暂时无法保存凭据")
					}
				}
				path := filepath.Join(dir, strconv.Itoa(len(changes.Uploads)))
				if err := os.WriteFile(path, data, 0600); err != nil {
					return errors.New("暂时无法保存凭据")
				}
				changes.Uploads = append(changes.Uploads, store.CostReceiptUpload{Name: name, Type: kind, Path: path})
				continue
			}
			switch key {
			case "kind", "name", "amount", "costDate", "employeeId", "accountId", "shopId", "removeReceipt", "removeReceiptId":
			default:
				return errors.New("成本表单字段无效")
			}
			value, err := io.ReadAll(io.LimitReader(part, 4097))
			if err != nil || len(value) > 4096 || part.FileName() != "" {
				return errors.New("成本表单字段无效")
			}
			if key == "removeReceiptId" {
				id, err := strconv.ParseInt(string(value), 10, 64)
				if err != nil || id < 0 {
					return errors.New("凭据编号无效")
				}
				changes.Removed = append(changes.Removed, id)
			} else {
				fields[key] = string(value)
			}
		}
	}
	err := read()
	return fields, changes, cleanup, err
}

func allowCostKind(w http.ResponseWriter, r *http.Request, kind string) bool {
	if !store.ValidCostKind(kind) {
		send(w, 400, map[string]string{"error": "成本类别无效"})
		return false
	}
	if kind == store.NonShopCostKind && !currentUser(r).IsAdmin {
		send(w, 403, map[string]string{"error": "仅管理员可管理非店铺运营成本"})
		return false
	}
	return true
}

func costRequestKind(r *http.Request, kind string) string {
	if kind == "" && !currentUser(r).IsAdmin {
		return store.ShopCostKind
	}
	return kind
}

func registerCosts(mux *http.ServeMux, db *sql.DB, shopCostsChanged func()) {
	mux.HandleFunc("GET /api/workspace/costs", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		kind := costRequestKind(r, q.Get("kind"))
		if !allowCostKind(w, r, kind) {
			return
		}
		filter := store.CostFilter{Kind: kind, ViewerID: shopScopeUser(r), From: q.Get("from"), To: q.Get("to"),
			AssignedShop: store.AssignedShop{AccountID: q.Get("accountId"), ShopID: q.Get("shopId")}}
		for _, date := range []string{filter.From, filter.To} {
			if parsed, err := time.Parse(time.DateOnly, date); date != "" && (err != nil || parsed.Year() < 1) {
				send(w, 400, map[string]string{"error": "成本日期格式无效"})
				return
			}
		}
		if filter.To != "" && filter.From > filter.To {
			send(w, 400, map[string]string{"error": "开始日期不能晚于结束日期"})
			return
		}
		if (filter.AccountID == "") != (filter.ShopID == "") || len(filter.AccountID) > 32 || len(filter.ShopID) > 128 {
			send(w, 400, map[string]string{"error": "店铺筛选无效"})
			return
		}
		for name, target := range map[string]*int64{"nameId": &filter.NameID, "employeeId": &filter.EmployeeID} {
			if value := q.Get(name); value != "" {
				id, err := strconv.ParseInt(value, 10, 64)
				if err != nil || id <= 0 {
					send(w, 400, map[string]string{"error": "成本名称或员工筛选无效"})
					return
				}
				*target = id
			}
		}
		report, err := store.ReadCosts(r.Context(), db, workspacePage(r), filter)
		if err != nil {
			send(w, http.StatusInternalServerError, map[string]string{"error": "读取成本明细失败"})
			return
		}
		send(w, http.StatusOK, report)
	})
	save := func(w http.ResponseWriter, r *http.Request) {
		var id int64
		if r.Method == http.MethodPut {
			var err error
			id, err = strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				http.NotFound(w, r)
				return
			}
		}
		var input struct {
			store.CostTarget
			Kind          string `json:"kind"`
			Name          string `json:"name"`
			Amount        string `json:"amount"`
			CostDate      string `json:"costDate"`
			RemoveReceipt bool   `json:"removeReceipt"`
		}
		var receipts store.CostReceiptChanges
		contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if contentType == "multipart/form-data" {
			fields, changes, cleanup, err := readCostMultipart(r)
			defer cleanup()
			if err != nil {
				send(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			receipts = changes
			input.Kind, input.Name, input.Amount, input.CostDate = fields["kind"], fields["name"], fields["amount"], fields["costDate"]
			input.RemoveReceipt = fields["removeReceipt"] == "true"
			input.AccountID, input.ShopID = fields["accountId"], fields["shopId"]
			if value := fields["employeeId"]; value != "" {
				input.EmployeeID, err = strconv.ParseInt(value, 10, 64)
				if err != nil || input.EmployeeID <= 0 {
					send(w, 400, map[string]string{"error": "员工编号无效"})
					return
				}
			}
		} else {
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				send(w, http.StatusBadRequest, map[string]string{"error": "成本数据格式无效"})
				return
			}
		}
		input.Kind = costRequestKind(r, input.Kind)
		if !allowCostKind(w, r, input.Kind) {
			return
		}
		name, amount := strings.TrimSpace(input.Name), strings.TrimSpace(input.Amount)
		if !validCostName(name) {
			send(w, http.StatusBadRequest, map[string]string{"error": "请输入成本名称，最多 80 个字符"})
			return
		}
		if !costAmountPattern.MatchString(amount) {
			send(w, http.StatusBadRequest, map[string]string{"error": "请输入金额，最多两位小数"})
			return
		}
		whole, fraction, _ := strings.Cut(amount, ".")
		cents, _ := strconv.ParseInt(whole+(fraction + "00")[:2], 10, 64)
		if cents == 0 {
			send(w, http.StatusBadRequest, map[string]string{"error": "成本金额须大于零"})
			return
		}
		date := strings.TrimSpace(input.CostDate)
		layout := time.DateOnly
		if len(date) == 7 {
			layout = "2006-01"
		}
		if parsed, err := time.Parse(layout, date); date != "" && (err != nil || parsed.Year() < 1) {
			send(w, http.StatusBadRequest, map[string]string{"error": "成本日期无效"})
			return
		}
		receipts.RemoveAll = input.RemoveReceipt
		entry, err := store.SaveCost(r.Context(), db, store.CostEntry{ID: id, Kind: input.Kind, Name: name, AmountCents: cents, CostDate: date,
			CreatedBy: currentUser(r).Username, CostTarget: input.CostTarget}, receipts, shopScopeUser(r))
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if errors.Is(err, store.ErrCostKindMismatch) {
			send(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if errors.Is(err, store.ErrCostNameInactive) || errors.Is(err, store.ErrCostTargetNotAllowed) {
			send(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		if err != nil {
			send(w, http.StatusInternalServerError, map[string]string{"error": "保存成本失败"})
			return
		}
		status := http.StatusCreated
		if id != 0 {
			status = http.StatusOK
		}
		if entry.Kind == store.ShopCostKind || (id != 0 && input.Kind == "") {
			shopCostsChanged()
		}
		send(w, status, entry)
	}
	mux.HandleFunc("POST /api/workspace/costs", save)
	mux.HandleFunc("PUT /api/workspace/costs/{id}", save)
	mux.HandleFunc("DELETE /api/workspace/costs/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			http.NotFound(w, r)
			return
		}
		kind := costRequestKind(r, r.URL.Query().Get("kind"))
		if !allowCostKind(w, r, kind) {
			return
		}
		err = store.DeleteCost(r.Context(), db, id, currentUser(r).Username, kind, shopScopeUser(r))
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			send(w, 500, map[string]string{"error": "删除成本失败"})
			return
		}
		if kind != store.NonShopCostKind {
			shopCostsChanged()
		}
		send(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/workspace/costs/{id}/receipt", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			http.NotFound(w, r)
			return
		}
		receiptID := int64(-1)
		if value := r.URL.Query().Get("file"); value != "" {
			receiptID, err = strconv.ParseInt(value, 10, 64)
			if err != nil || receiptID < 0 {
				http.NotFound(w, r)
				return
			}
		}
		kind := costRequestKind(r, r.URL.Query().Get("kind"))
		if !allowCostKind(w, r, kind) {
			return
		}
		data, receipt, err := store.ReadCostReceipt(r.Context(), db, id, receiptID, kind, shopScopeUser(r))
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			send(w, http.StatusInternalServerError, map[string]string{"error": "读取报销凭据失败"})
			return
		}
		filename := receipt.Name
		if receipt.ID == 0 && receipt.Type == "application/pdf" {
			filename += ".pdf"
		}
		w.Header().Set("Content-Type", receipt.Type)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": filename}))
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if receipt.Type == "application/pdf" {
			w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'self'")
		} else {
			w.Header().Set("Content-Security-Policy", "sandbox; frame-ancestors 'self'")
		}
		_, _ = w.Write(data)
	})
	mux.HandleFunc("GET /api/workspace/cost-targets", func(w http.ResponseWriter, r *http.Request) {
		employees, err := store.ReadCostTargets(r.Context(), db, shopScopeUser(r))
		if err != nil {
			send(w, 500, map[string]string{"error": "读取员工店铺失败"})
			return
		}
		send(w, 200, employees)
	})
	mux.HandleFunc("PATCH /api/workspace/cost-names/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			http.NotFound(w, r)
			return
		}
		var settings struct {
			AllowEmployee *bool `json:"allowEmployee"`
			AllowShop     *bool `json:"allowShop"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := json.NewDecoder(r.Body).Decode(&settings); err != nil || settings.AllowEmployee == nil || settings.AllowShop == nil {
			send(w, 400, map[string]string{"error": "请选择有效的关联设置"})
			return
		}
		kind := costRequestKind(r, r.URL.Query().Get("kind"))
		if !allowCostKind(w, r, kind) {
			return
		}
		if kind == store.NonShopCostKind {
			send(w, 400, map[string]string{"error": "非店铺运营成本无需设置关联"})
			return
		}
		err = store.SetCostNameLinkage(r.Context(), db, id, kind, *settings.AllowEmployee, *settings.AllowShop)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			send(w, 500, map[string]string{"error": "保存关联设置失败"})
			return
		}
		send(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/workspace/cost-names", func(w http.ResponseWriter, r *http.Request) {
		kind := costRequestKind(r, r.URL.Query().Get("kind"))
		if !allowCostKind(w, r, kind) {
			return
		}
		names, err := store.ReadCostNames(r.Context(), db, kind)
		if err != nil {
			send(w, 500, map[string]string{"error": "读取成本名称失败"})
			return
		}
		send(w, 200, names)
	})
	mux.HandleFunc("POST /api/workspace/cost-names", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			send(w, 400, map[string]string{"error": "成本名称格式无效"})
			return
		}
		name := strings.TrimSpace(body.Name)
		if !validCostName(name) {
			send(w, 400, map[string]string{"error": "请输入成本名称，最多 80 个字符"})
			return
		}
		body.Kind = costRequestKind(r, body.Kind)
		if !allowCostKind(w, r, body.Kind) {
			return
		}
		if err := store.SaveCostName(r.Context(), db, name, body.Kind); err != nil {
			send(w, 500, map[string]string{"error": "保存成本名称失败"})
			return
		}
		send(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("DELETE /api/workspace/cost-names/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			http.NotFound(w, r)
			return
		}
		kind := costRequestKind(r, r.URL.Query().Get("kind"))
		if !allowCostKind(w, r, kind) {
			return
		}
		if err := store.RemoveCostName(r.Context(), db, id, kind); errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		} else if err != nil {
			send(w, 500, map[string]string{"error": "删除成本名称失败"})
			return
		}
		send(w, 200, map[string]bool{"ok": true})
	})
}
