package server

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	orderfields "order_processor/internal/domain/orders"
	"order_processor/internal/settlement"
	"order_processor/internal/store"
)

func registerSettlements(mux *http.ServeMux, jobs *settlementJobs, sales *dailySalesCache) {
	mux.HandleFunc("GET /api/workspace/settlements", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f := store.SettlementFilter{Account: q.Get("account"), Shop: q.Get("shop"), Q: strings.TrimSpace(q.Get("q")), Page: workspacePage(r),
			View: q.Get("view"), From: q.Get("from"), To: q.Get("to"), DateBy: q.Get("dateBy"), Match: q.Get("match"),
			StatementID: q.Get("statementId"), PaymentID: q.Get("paymentId"), Currency: q.Get("currency"), NegativeOnly: q.Get("negative") == "1",
			CompareGMV: q.Get("compareGmv") == "1", OrderMonth: q.Get("orderMonth"), Payout: q.Get("payout")}
		if q.Has("statementId") || q.Has("paymentId") {
			id := f.StatementID + f.PaymentID
			if f.Account == "" || f.Shop == "" || len(q["statementId"])+len(q["paymentId"]) != 1 ||
				id == "" || len(id) > 64 || strings.Trim(id, "0123456789") != "" {
				send(w, 400, map[string]string{"error": "请指定所属店铺及一个有效的结算单 ID 或付款 ID"})
				return
			}
		}
		if f.View == "" {
			f.View = "orders"
		}
		if f.DateBy == "" {
			f.DateBy = "settled"
		}
		if (f.View != "orders" && f.View != "statements" && f.View != "payments") || (f.DateBy != "settled" && f.DateBy != "paid") ||
			(f.Match != "" && f.Match != "matched" && f.Match != "pending") || len(f.Q) > 160 ||
			(f.Currency != "" && (len(f.Currency) != 3 || strings.Trim(f.Currency, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "")) ||
			(q.Has("negative") && (!f.NegativeOnly || f.View != "orders")) {
			send(w, 400, map[string]string{"error": "查询条件无效"})
			return
		}
		if f.OrderMonth != "" {
			_, err := time.Parse("2006-01", f.OrderMonth)
			if err != nil || f.View != "orders" || f.From != "" || f.To != "" || f.NegativeOnly ||
				f.StatementID != "" || f.PaymentID != "" || f.Match != "" || f.Currency != "" || q.Get("snapshot") == "1" {
				send(w, 400, map[string]string{"error": "订单付款月份或查询条件无效"})
				return
			}
		}
		if f.Payout != "" && (f.OrderMonth == "" || (f.Payout != "paid" && f.Payout != "unpaid" && f.Payout != "negative")) {
			send(w, 400, map[string]string{"error": "回款状态筛选无效"})
			return
		}
		for _, date := range []string{f.From, f.To} {
			if _, err := time.Parse(time.DateOnly, date); date != "" && err != nil {
				send(w, 400, map[string]string{"error": "日期格式无效"})
				return
			}
		}
		if f.To != "" && f.From > f.To {
			send(w, 400, map[string]string{"error": "开始日期不能晚于结束日期"})
			return
		}
		if _, ok := workspaceAccounts(w, r, jobs.db); !ok {
			return
		}
		if q.Has("shops") {
			if f.OrderMonth == "" || len(q.Get("shops")) > 16384 {
				send(w, 400, map[string]string{"error": "店铺筛选参数无效"})
				return
			}
			if _, ok := workspaceOrderShops(w, r, jobs.db); !ok {
				return
			}
			f.ShopList = q.Get("shops")
		}
		if q.Get("snapshot") == "1" {
			filters := store.SettlementFilter{Account: f.Account, Shop: f.Shop, From: f.From, To: f.To, DateBy: f.DateBy, CompareGMV: true, SummaryOnly: true}
			send(w, 200, jobs.snapshot(settlementStatsKey{user: shopScopeUser(r), SettlementFilter: filters}))
			return
		}
		out, err := store.ReadSettlements(r.Context(), jobs.db, shopScopeUser(r), f)
		if err != nil {
			send(w, 500, map[string]string{"error": "读取回款账单失败"})
			return
		}
		send(w, 200, out)
	})
	mux.HandleFunc("GET /api/workspace/settlements/progress", func(w http.ResponseWriter, r *http.Request) {
		accounts, ok := workspaceAccounts(w, r, jobs.db)
		if !ok {
			return
		}
		q := r.URL.Query()
		scope := store.AssignedShop{AccountID: q.Get("account"), ShopID: q.Get("shop")}
		if q.Get("snapshot") == "1" {
			user := shopScopeUser(r)
			snapshot := jobs.progressSnapshot(user, accounts, scope.ShopID)
			if rows, ready := snapshot.Data.([]store.SettlementMonth); ready {
				metadata, err := sales.salesShops(r.Context())
				if err != nil {
					send(w, 500, map[string]string{"error": "读取店铺员工失败"})
					return
				}
				names := make(map[store.AssignedShop][]string)
				type progressRow struct {
					store.SettlementMonth
					Employees []string `json:"employees,omitempty"`
				}
				enriched := make([]progressRow, 0, len(rows))
				for _, row := range rows {
					shop := row.AssignedShop
					if !metadata.canView(shop, user) {
						continue
					}
					if _, ok := names[shop]; !ok {
						names[shop] = metadata.employeeNames(shop)
					}
					enriched = append(enriched, progressRow{row, names[shop]})
				}
				snapshot.Data = enriched
			}
			send(w, 200, snapshot)
			return
		}
		out, err := store.ReadSettlementProgress(r.Context(), jobs.db, shopScopeUser(r), scope)
		if err != nil {
			send(w, 500, map[string]string{"error": "读取月度结算进度失败"})
			return
		}
		send(w, 200, out)
	})
	settlementCharges := func(w http.ResponseWriter, r *http.Request) {
		if _, ok := workspaceAccounts(w, r, jobs.db); !ok {
			return
		}
		q := r.URL.Query()
		scope := store.AssignedShop{AccountID: q.Get("account"), ShopID: q.Get("shop")}
		bands, err := store.ReadSettlementTax(r.Context(), jobs.db, shopScopeUser(r), scope, strings.HasSuffix(r.URL.Path, "/freight"))
		if err != nil {
			send(w, 500, map[string]string{"error": "读取结算费用失败"})
			return
		}
		send(w, 200, bands)
	}
	mux.HandleFunc("GET /api/workspace/settlements/tax", settlementCharges)
	mux.HandleFunc("GET /api/workspace/settlements/freight", settlementCharges)
	mux.HandleFunc("GET /api/workspace/settlements/analysis", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		productID, group := strings.TrimSpace(q.Get("productId")), q.Get("group")
		if len(productID) > 64 || strings.Trim(productID, "0123456789") != "" {
			send(w, 400, map[string]string{"error": "商品 ID 必须是数字"})
			return
		}
		if group != "" {
			if _, err := hex.DecodeString(group); err != nil || len(group) != 64 {
				send(w, 400, map[string]string{"error": "对比组无效"})
				return
			}
		}
		if _, ok := workspaceAccounts(w, r, jobs.db); !ok {
			return
		}
		scope := store.AssignedShop{AccountID: q.Get("account"), ShopID: q.Get("shop")}
		out, err := store.ReadSettlementAnalysis(r.Context(), jobs.db, shopScopeUser(r), scope, productID, group, workspacePage(r))
		if err != nil {
			send(w, 500, map[string]string{"error": "读取回款分析失败"})
			return
		}
		send(w, 200, out)
	})
	mux.HandleFunc("GET /api/workspace/settlements/order", func(w http.ResponseWriter, r *http.Request) {
		shop, ok := settlementScope(w, r, jobs.db)
		if !ok {
			return
		}
		order := strings.TrimSpace(r.URL.Query().Get("order"))
		if order == "" || len(order) > 160 {
			send(w, 400, map[string]string{"error": "请输入有效的平台订单号"})
			return
		}
		if r.URL.Query().Get("amounts") == "1" {
			amounts, err := store.ReadSettlementOrderAmounts(r.Context(), jobs.db, shopScopeUser(r), shop, order)
			if err != nil {
				send(w, 500, map[string]string{"error": "读取订单金额失败"})
				return
			}
			send(w, 200, amounts)
			return
		}
		out, err := store.ReadSettlementOrder(r.Context(), jobs.db, shopScopeUser(r), shop, order)
		if err != nil {
			send(w, 500, map[string]string{"error": "读取订单结算明细失败"})
			return
		}
		send(w, 200, out)
	})
	mux.HandleFunc("GET /api/workspace/settlements/job", func(w http.ResponseWriter, r *http.Request) {
		job := jobs.status(currentUser(r).ID)
		if settlementTaskAllowed(w, r, jobs.db, job) {
			send(w, 200, job)
		}
	})
	mux.HandleFunc("POST /api/workspace/settlements/preview", func(w http.ResponseWriter, r *http.Request) {
		filename, data, err := readSettlementUpload(w, r)
		if err != nil {
			send(w, 400, map[string]string{"error": err.Error()})
			return
		}
		job, err := jobs.start(currentUser(r).ID, filename, data)
		sendSettlementTask(w, r, jobs.db, job, err)
	})
	mux.HandleFunc("POST /api/workspace/settlements/import", func(w http.ResponseWriter, r *http.Request) {
		userID, jobID := currentUser(r).ID, r.URL.Query().Get("job")
		pending := jobs.status(userID)
		if pending != nil && pending.ID == jobID && !settlementTaskAllowed(w, r, jobs.db, pending) {
			return
		}
		job, err := jobs.confirm(userID, jobID)
		sendSettlementTask(w, r, jobs.db, job, err)
	})
}

func settlementTaskAllowed(w http.ResponseWriter, r *http.Request, db *sql.DB, job *settlementJobStatus) bool {
	if job == nil || job.ShopID == "" {
		return true
	}
	allowed, err := store.CanViewWorkspaceShop(r.Context(), db, shopScopeUser(r), job.AccountID, job.ShopID)
	if err != nil {
		send(w, 500, map[string]string{"error": "无法核对账单所属店铺"})
		return false
	}
	if !allowed {
		send(w, 403, map[string]string{"error": "当前用户无法访问账单所属店铺"})
		return false
	}
	return true
}

func sendSettlementTask(w http.ResponseWriter, r *http.Request, db *sql.DB, job settlementJobStatus, err error) {
	if err != nil {
		send(w, 409, map[string]string{"error": err.Error()})
		return
	}
	if settlementTaskAllowed(w, r, db, &job) {
		send(w, http.StatusAccepted, job)
	}
}

func settlementScope(w http.ResponseWriter, r *http.Request, db *sql.DB) (store.AssignedShop, bool) {
	q := r.URL.Query()
	shop := store.AssignedShop{AccountID: q.Get("account"), ShopID: q.Get("shop")}
	if shop.AccountID == "" || shop.ShopID == "" {
		send(w, 400, map[string]string{"error": "请先选择所属店铺"})
		return shop, false
	}
	_, ok := workspaceAccounts(w, r, db)
	return shop, ok
}

func readSettlementUpload(w http.ResponseWriter, r *http.Request) (string, []byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, settlement.MaxFileSize+(1<<16))
	reader, err := r.MultipartReader()
	if err != nil {
		return "", nil, errors.New("请选择 TikTok 收入账单 Excel 文件")
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" {
		return "", nil, errors.New("缺少账单文件")
	}
	filename := filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
	if len(filename) > 255 || !strings.EqualFold(filepath.Ext(filename), ".xlsx") {
		return "", nil, errors.New("请选择 .xlsx 格式的账单文件")
	}
	data, err := io.ReadAll(io.LimitReader(part, settlement.MaxFileSize+1))
	if err != nil || len(data) == 0 || len(data) > settlement.MaxFileSize {
		return "", nil, errors.New("账单为空、传输不完整或超过 16 MiB")
	}
	if _, err = reader.NextPart(); err != io.EOF {
		return "", nil, errors.New("每次请选择一份完整账单")
	}
	return filename, data, nil
}

func addOrderSettlements(ctx context.Context, tx *sql.Tx, items []map[string]any) error {
	type ref struct {
		shop  store.AssignedShop
		order string
	}
	refs := make([]ref, len(items))
	orders := map[store.AssignedShop][]string{}
	for i, item := range items {
		platform, _ := item["platform"].(string)
		if !strings.EqualFold(platform, "tiktok") {
			continue
		}
		account, _ := item["accountId"].(string)
		shop := store.AssignedShop{AccountID: account, ShopID: orderfields.Text(item["shopId"])}
		order := orderfields.Text(item["platformOrderSn"])
		if order == "" {
			if info, ok := item["orderInfo"].(map[string]any); ok {
				order = orderfields.Text(info["platformOrderSn"])
			}
		}
		if shop.ShopID != "" && order != "" {
			refs[i] = ref{shop, order}
			orders[shop] = append(orders[shop], order)
		}
	}
	totals := make(map[store.AssignedShop]map[string][]store.SettlementTotal, len(orders))
	for shop, numbers := range orders {
		value, err := store.SettlementOrderTotals(ctx, tx, shop, numbers)
		if err != nil {
			return err
		}
		totals[shop] = value
	}
	for i, ref := range refs {
		if values := totals[ref.shop][ref.order]; len(values) > 0 {
			items[i]["settlementTotals"] = values
		}
	}
	return nil
}
