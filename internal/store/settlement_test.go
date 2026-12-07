package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"order_processor/internal/settlement"
)

func TestSettlementLedger(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := Create(db, "test")
	if err != nil {
		t.Fatal(err)
	}
	shop := AssignedShop{AccountID: account, ShopID: "A"}
	if _, err := db.Exec("INSERT INTO shop_directory(account_id,shop_id) VALUES(?,'A')", account); err != nil {
		t.Fatal(err)
	}
	const regular = "587008121669781453"
	book := &settlement.Workbook{Currency: "MXN", Statements: []settlement.Statement{
		{ID: "11", Date: "2026-11-02", PaymentID: "22", Net: 26908, Gross: 40939, Fees: -14031, Lines: []settlement.Line{
			{Row: 2, Kind: "订单", TransactionID: regular, OrderID: regular, SKUID: "red", Gross: 40939, Fees: -7127, Net: 33812, Fields: map[string]string{"佣金费用": "6.00", "结算日期": "2026/11/02"}},
			{Row: 3, Kind: "订单", TransactionID: regular, OrderID: regular, SKUID: "gift", Fees: -6904, Net: -6904},
		}},
		{ID: "112", Date: "2026-11-08", PaymentID: "22", Net: -5000, Fees: -7000, Adjustment: 2000, Lines: []settlement.Line{
			{Row: 4, Kind: "订单", TransactionID: regular, OrderID: regular, Fees: -7000, Net: -7000},
			{Row: 5, Kind: "平台赔付", TransactionID: "70", OrderID: regular, Adjustment: 1000, Net: 1000},
			{Row: 6, Kind: "平台赔付", TransactionID: "71", OrderID: regular, Adjustment: 1000, Net: 1000},
		}},
	}, Payments: []settlement.Payment{{ID: "22", Status: "处理中", Started: "2026-11-08", SettlementAmount: 21908}}}
	process := func(commit bool) SettlementImportResult {
		t.Helper()
		v, err := ProcessSettlementForUser(ctx, db, 1, shop, "original.xlsx", book, commit)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if r := process(false); !r.CanImport || r.Pending != 1 || r.Net != 21908 {
		t.Fatal(r)
	}
	if _, err := ResolveSettlementShop(ctx, db, book); !errors.Is(err, ErrSettlementShopUnknown) {
		t.Fatalf("automatic import should require a matching order: %v", err)
	}
	if r := process(true); !r.CanImport || r.NewStatements != 2 || r.NewNet != 21908 {
		t.Fatal(r)
	}
	exec := func(q string, args ...any) sql.Result {
		t.Helper()
		res, err := db.Exec(q, args...)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	addPackage := func(id, shopID, order string) int64 {
		t.Helper()
		r := exec(`INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES(?,?,json_object('shopId',?,'platform','tiktok','orderInfo',json_object('platformOrderSn',?)),'2026','x')`, account, id, shopID, order)
		pk, _ := r.LastInsertId()
		return pk
	}
	pk := addPackage("p", "A", regular)
	addPackage("split", "A", regular)
	if got, err := ResolveSettlementShop(ctx, db, book); err != nil || got != shop {
		t.Fatalf("resolve a split order by its platform number: %v %v", got, err)
	}
	if got, err := ResolveSettlementShop(ctx, db, &settlement.Workbook{Currency: book.Currency, Payments: book.Payments}); err != nil || got != shop {
		t.Fatalf("resolve an existing linked payout: %v %v", got, err)
	}
	exec(`INSERT INTO order_items(account_id,package_id,external_item_id,platform_sku_id,title,spec,quantity,is_gift,payload) VALUES(?,?,'id','gift','','',1,1,'{}')`, account, pk)
	exec(`INSERT INTO app_users(id, username,password,is_admin) VALUES(2,'staff','hash',0),(3,'other','hash',0)`)
	exec(`INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(2,?,'A'),(3,?,'B')`, account, account)
	addPackage("unsettled", "A", "unsettled")
	addPackage("otherShopUnsettled", "B", "otherShopUnsettled")
	exec(`UPDATE packages SET payload=json_set(payload,'$.orderInfo.gmtPay','2026-10-30T23:00:00Z') WHERE account_id=?`, account)
	exec(`UPDATE packages SET payload=json_set(payload,'$.orderInfo.gmtPay','2026-11-01 01:00:00') WHERE account_id=? AND package_id='split'`, account)
	for _, tc := range []struct {
		user  int64
		scope AssignedShop
		want  []SettlementMonth
	}{
		{0, AssignedShop{}, []SettlementMonth{{AssignedShop: shop, Month: "2026-10", Orders: 2, Settled: 1, CycleOrders: 1, CycleDays: 2}, {AssignedShop: AssignedShop{account, "B"}, Month: "2026-10", Orders: 1}}},
		{2, AssignedShop{}, []SettlementMonth{{AssignedShop: shop, Month: "2026-10", Orders: 2, Settled: 1, CycleOrders: 1, CycleDays: 2}}},
		{0, AssignedShop{account, "B"}, []SettlementMonth{{AssignedShop: AssignedShop{account, "B"}, Month: "2026-10", Orders: 1}}},
	} {
		rows, err := ReadSettlementProgress(ctx, db, tc.user, tc.scope)
		if err != nil || !slices.Equal(rows, tc.want) {
			t.Fatalf("progress for user %d and scope %v: %v, %v", tc.user, tc.scope, rows, err)
		}
	}
	if r := process(true); !r.CanImport || r.Matched != 1 || r.DuplicateStatements != 2 || r.NewNet != 0 {
		t.Fatal(r)
	}
	lines := book.Statements[0].Lines
	lines[0], lines[1] = lines[1], lines[0]
	lines[0].Row, lines[1].Row = 20, 21
	lines[1].Fields = map[string]string{"佣金费用": "6.0", "结算日期": "2026-11-02"}
	if r := process(true); r.DuplicateStatements != 2 || !r.CanImport {
		t.Fatal(r)
	}
	before := book.Payments[0]
	unpaid, err := ReadSettlementOrder(ctx, db, 2, shop, regular)
	if err != nil || len(unpaid.Lines) == 0 || unpaid.Lines[0].PaymentCompleted != "" {
		t.Fatal(unpaid, err)
	}
	waiting, err := ReadSettlements(ctx, db, 2, SettlementFilter{OrderMonth: "2026-10", Payout: "paid", Q: regular})
	if err != nil || len(waiting.Items) != 1 || waiting.Items[0].PayoutStatus != "paid" {
		t.Fatalf("matched order with a pending payment batch: %+v, %v", waiting, err)
	}
	book.Payments[0].Status = "已付款"
	book.Payments[0].Completed = "2026-11-10"
	book.Payments[0].PaidAmount = 7170
	book.Payments[0].ExchangeRate = "0.34"
	if r := process(true); r.UpdatedPayments != 1 || !r.CanImport {
		t.Fatal(r)
	}
	progress, err := ReadSettlementProgress(ctx, db, 2, shop)
	if err != nil || len(progress) != 1 || progress[0].Month != "2026-10" || progress[0].PayoutCNY != 7449 {
		t.Fatalf("one payment across two statements and split packages: %+v, %v", progress, err)
	}
	for _, tc := range []struct {
		filter, status string
		count          int
	}{
		{"", "", 2},
		{"paid", "paid", 1},
		{"unpaid", "unsettled", 1},
	} {
		report, err := ReadSettlements(ctx, db, 2, SettlementFilter{OrderMonth: "2026-10", Payout: tc.filter})
		if err != nil || report.Count != tc.count || len(report.Items) != tc.count {
			t.Fatalf("monthly orders with payout %q: %+v, %v", tc.filter, report, err)
		}
		for _, order := range report.Items {
			if order.AssignedShop != shop || !order.Matched || order.OrderPaidDate != "2026-10-31" ||
				(tc.status != "" && order.PayoutStatus != tc.status) {
				t.Fatalf("unexpected monthly order: %+v", order)
			}
		}
	}
	byBatch, err := ReadSettlements(ctx, db, 2, SettlementFilter{OrderMonth: "2026-10", Q: "22", Page: 1})
	if err != nil || byBatch.Count != 1 || len(byBatch.Items) != 1 || byBatch.Items[0].Order != regular ||
		byBatch.Items[0].NetByCurrency["MXN"] != 21908 || len(byBatch.Items[0].Payments) != 1 {
		t.Fatalf("monthly order search by batch: %+v, %v", byBatch, err)
	}
	for _, tc := range []struct {
		user   int64
		payout string
		count  int
	}{
		{0, "", 2},
		{3, "", 0},
		{0, "negative", 0},
	} {
		list := `[{"accountId":"` + account + `","shopId":"A"}]`
		report, err := ReadSettlements(ctx, db, tc.user, SettlementFilter{OrderMonth: "2026-10", ShopList: list, Payout: tc.payout})
		if err != nil || report.Count != tc.count {
			t.Fatalf("scoped monthly filter %+v: %+v, %v", tc, report, err)
		}
	}
	book.Payments[0] = before
	if r := process(true); !r.CanImport || r.UpdatedPayments != 0 {
		t.Fatal(r)
	}
	for _, v := range []string{"orders", "payments", "statements"} {
		out, err := ReadSettlements(ctx, db, 2, SettlementFilter{View: v, Match: "matched"})
		if err != nil || len(out.Totals) != 1 || out.Totals[0] != (SettlementTotal{Currency: "MXN", OrderNet: 19908, Adjustment: 2000, Net: 21908, Paid: 21908, PaidAmountCNY: 7170}) {
			t.Fatal(v, out, err)
		}
		if v == "payments" && (out.Count != 1 || out.Items[0].PaidAmount != 7170) {
			t.Fatal(out)
		}
		if v == "orders" && (out.Count != 1 || out.Items[0].Net != 21908) {
			t.Fatal(out)
		}
		if v == "statements" && out.Count != 2 {
			t.Fatal(out)
		}
	}
	negative, err := ReadSettlements(ctx, db, 2, SettlementFilter{View: "statements", From: "2026-11-08"})
	wantNegative := SettlementTotal{Currency: "MXN", OrderNet: -7000, Adjustment: 2000, Net: -5000, Paid: -5000, NegativeOrderNet: -7000, PaidAmountCNY: 7170}
	if err != nil || len(negative.Totals) != 1 || negative.Totals[0] != wantNegative {
		t.Fatalf("negative order settlement with separate adjustments: %+v, %v", negative.Totals, err)
	}
	filter := SettlementFilter{View: "orders", NegativeOnly: true, Currency: "MXN", From: "2026-11-08"}
	filtered, err := ReadSettlements(ctx, db, 2, filter)
	if err != nil || filtered.Count != 1 || filtered.Items[0].Order != regular || filtered.Totals[0] != wantNegative {
		t.Fatalf("negative settlement detail: %+v, %v", filtered, err)
	}
	filter.From = ""
	filtered, err = ReadSettlements(ctx, db, 2, filter)
	if err != nil || filtered.Count != 0 {
		t.Fatalf("later deduction should offset the earlier settlement: %+v, %v", filtered, err)
	}
	comparisonFilter := SettlementFilter{View: "statements", CompareGMV: true}
	missing, err := ReadSettlements(ctx, db, 2, comparisonFilter)
	if err != nil || missing.GMVComparison == nil || *missing.GMVComparison != (SettlementGMVComparison{Skipped: 1}) {
		t.Fatalf("missing GMV should exclude both amounts: %+v, %v", missing.GMVComparison, err)
	}
	exec(`UPDATE packages SET payload=json_set(payload,'$.currency','MXN','$.orderPackageAmountDetail',
		json_object('payAmount',CASE package_id WHEN 'p' THEN 12 ELSE 19 END,'incomeDetail',
			json_object('platformDiscount',0,'shippingFeePlatformDiscount',0,'shippingFeeSellerDiscount',0)))
		WHERE account_id=? AND package_id IN ('p','split')`, account)
	comparison, err := ReadSettlements(ctx, db, 2, comparisonFilter)
	if err != nil || comparison.GMVComparison == nil || *comparison.GMVComparison != (SettlementGMVComparison{GMV: 3100, Net: 21908, Orders: 1}) {
		t.Fatalf("same order across two statements should contribute GMV once: %+v, %v", comparison.GMVComparison, err)
	}
	comparisonFilter.From = "2026-11-08"
	comparison, err = ReadSettlements(ctx, db, 2, comparisonFilter)
	if err != nil || comparison.GMVComparison == nil || *comparison.GMVComparison != (SettlementGMVComparison{GMV: 3100, Net: -5000, Orders: 1}) {
		t.Fatalf("date filter should use only selected settlement lines: %+v, %v", comparison.GMVComparison, err)
	}
	hidden, err := ReadSettlements(ctx, db, 3, SettlementFilter{})
	if err != nil || hidden.Count != 0 || len(hidden.Totals) != 0 {
		t.Fatal(hidden, err)
	}
	for _, tc := range []struct {
		user              int64
		statement, payout string
		orders            int
		net               int64
	}{
		{2, "11", "", 1, 26908},
		{2, "112", "", 1, -5000},
		{2, "", "22", 1, 21908},
		{2, "1", "", 0, 0}, // Both statements contain this digit.
		{2, "", "2", 0, 0},
		{3, "", "22", 0, 0}, // Another employee can access only shop B.
	} {
		f := SettlementFilter{Account: account, Shop: "A", View: "orders", StatementID: tc.statement, PaymentID: tc.payout}
		result, err := ReadSettlements(ctx, db, tc.user, f)
		if err != nil || result.Count != tc.orders || (tc.orders == 1 && result.Items[0].Net != tc.net) || (tc.orders == 0 && len(result.Totals) != 0) {
			t.Fatal(tc, result, err)
		}
	}
	out, err := ReadSettlementOrder(ctx, db, 2, shop, regular)
	if err != nil || len(out.Lines) != 5 || out.Totals[0].Paid != 21908 {
		t.Fatal(out, err)
	}
	foundGift := false
	for _, l := range out.Lines {
		if l.PaymentCompleted != "2026-11-10" || l.PaymentID != "22" || l.PaymentCompleted == l.Date {
			t.Fatal(l)
		}
		if l.SKU == "gift" {
			foundGift = l.IsGift != nil && *l.IsGift && l.Row == 3 && l.Net == -6904
		}
	}
	if !foundGift {
		t.Fatal(out.Lines)
	}
	hiddenOrder, err := ReadSettlementOrder(ctx, db, 3, shop, regular)
	if err != nil || len(hiddenOrder.Lines) != 0 {
		t.Fatal(hiddenOrder, err)
	}
	batch, err := SettlementOrderTotals(ctx, db, shop, []string{regular, regular})
	if err != nil || batch[regular][0].Net != 21908 {
		t.Fatal(batch, err)
	}
	f := SettlementFilter{View: "orders", DateBy: "paid", From: "2026-11-11"}
	none, err := ReadSettlements(ctx, db, 2, f)
	if err != nil || none.Count != 0 {
		t.Fatal(none, err)
	}

	// Reject the whole workbook if an existing settlement changed, even when
	// non-conflicting new rows came first.
	newStatement := book.Statements[1]
	newStatement.ID = "13"
	book.Statements = append([]settlement.Statement{newStatement}, book.Statements...)
	book.Statements[1].Lines[0].Product = "modified"
	if r := process(true); r.CanImport || len(r.Conflicts) == 0 {
		t.Fatal(r)
	}
	report, err := ReadSettlements(ctx, db, 2, SettlementFilter{View: "statements"})
	if err != nil || report.Count != 2 {
		t.Fatal(report, err)
	}
	addPackage("other", "B", regular)
	if _, err := ResolveSettlementShop(ctx, db, book); !errors.Is(err, ErrSettlementShopAmbiguous) {
		t.Fatalf("automatic import must reject a duplicate in another shop: %v", err)
	}
	if r := process(false); r.CanImport || r.WrongShop != 1 {
		t.Fatal(r)
	}
}

func TestSettlementPaymentOwnershipAndLateLink(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	acc, err := Create(db, "account")
	if err != nil {
		t.Fatal(err)
	}
	shop := AssignedShop{acc, "A"}
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("INSERT INTO shop_directory(account_id,shop_id) VALUES(?,'A'),(?,'B')", acc, acc)
	run(`INSERT INTO app_roles(id,name,permissions) VALUES(1,'finance','["settlement-import"]')`)
	run("INSERT INTO app_users(id,username,password,is_admin,role_id) VALUES(2,'staff','x',0,1)")
	run("INSERT INTO user_shops VALUES(2,?,'A')", acc)
	book := settlement.Workbook{Currency: "MXN", Statements: []settlement.Statement{
		{ID: "s", Date: "2026-11-01", Net: 19, Adjustment: 19, Lines: []settlement.Line{{Row: 2, TransactionID: "adjust", Kind: "赔付", Net: 19, Adjustment: 19}}},
	}, Payments: []settlement.Payment{{ID: "unrelated", Status: "已付款", SettlementAmount: 1000}, {ID: "p", Status: "已付款", SettlementAmount: 19}}}
	process := func(s AssignedShop, b *settlement.Workbook, user int64) SettlementImportResult {
		t.Helper()
		out, err := ProcessSettlementForUser(ctx, db, user, s, "a.xlsx", b, true)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := process(shop, &book, 2); !out.CanImport || out.NewPayments != 0 || out.IgnoredPayments != 2 {
		t.Fatal(out)
	}
	if out := process(AssignedShop{acc, "B"}, &book, 1); out.CanImport {
		t.Fatal("same statement accepted for another shop", out)
	}
	book.Statements[0].PaymentID = "p"
	payments := book.Payments
	book.Payments = nil
	if out := process(shop, &book, 2); !out.CanImport || out.UpdatedStatements != 1 || out.DuplicateStatements != 0 {
		t.Fatal(out)
	}
	book.Statements = nil
	book.Payments = payments
	if out := process(shop, &book, 2); !out.CanImport || out.IgnoredPayments != 1 || out.NewPayments != 1 {
		t.Fatal(out)
	}
	if out := process(AssignedShop{acc, "B"}, &book, 1); !out.CanImport || out.IgnoredPayments != 2 || out.NewPayments != 0 {
		t.Fatal(out)
	}
	book.Currency = "BRL"
	if out := process(shop, &book, 2); out.CanImport || len(out.Conflicts) != 1 {
		t.Fatal(out)
	}
	run("DELETE FROM user_shops WHERE user_id=2")
	if _, err := ProcessSettlementForUser(ctx, db, 2, shop, "x", &book, true); err == nil {
		t.Fatal("access after shop grant revoked")
	}
	run("INSERT INTO user_shops VALUES(2,?,'A')", acc)
	run("UPDATE app_roles SET permissions='[]'")
	if _, err := ProcessSettlementForUser(ctx, db, 2, shop, "x", &book, true); err == nil {
		t.Fatal("access after role revoked")
	}
}
