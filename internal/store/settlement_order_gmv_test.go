package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSettlementOrderGMVUsesMatchedPackages(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := Create(db, "orders")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	add := func(id, shop, order, status string, amount, rate any) {
		t.Helper()
		exec(`INSERT INTO packages(account_id,package_id,captured_at,source_file,payload)
		VALUES(?,?,'today','x',json_object('shopId',?,'platform','TikTok','platformOrderSn',?,
		'orderInfo',json_object('platformOrderSn',?,'gmtPay','2026-11-01 06:00:00','exchangeRate',?),
		'currency','MXN','platformPackageStatus',?,
		'orderPackageAmountDetail',json_object('payAmount',?,'incomeDetail',json_object(
		 'platformDiscount',-3,'shippingFeePlatformDiscount',-2,'shippingFeeSellerDiscount',1)) ))`,
			account, id, shop, order, order, rate, status, amount)
	}
	add("a", "shop", "order", "delivered", 12, 3)
	add("b", "shop", "order", "delivered", 19, 3)
	add("c", "shop", "order", "returned", 100, 3)
	add("d", "other", "order", "delivered", 999, 3)
	add("e", "shop", "noRate", "delivered", 10, nil)
	add("f", "shop", "bad", "delivered", nil, 3)
	add("g", "shop", "bad", "delivered", 20, 3)
	add("h", "shop", "cancel", "delivered", 99, 3)
	add("i", "shop", "unknownDate", "delivered", 20, 3)
	exec(`UPDATE packages SET payload=json_set(payload,'$.orderInfo.gmtPay','2026-10-30T18:00:00Z')
		WHERE account_id=? AND package_id='b'`, account)
	exec(`UPDATE packages SET payload=json_remove(payload,'$.orderInfo.gmtPay')
		WHERE account_id=? AND package_id='i'`, account)
	exec(`INSERT INTO order_events(account_id,message_id,order_number,kind,captured_at) VALUES(?,'notice','cancel','cancelled','today')`, account)

	var page []SettlementRow
	for _, order := range []string{"order", "noRate", "bad", "cancel", "pending", "", "unknownDate"} {
		page = append(page, SettlementRow{AssignedShop: AssignedShop{account, "shop"}, Order: order, Matched: order != "" && order != "pending"})
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := addSettlementOrderGMV(context.Background(), tx, page); err != nil {
		t.Fatal(err)
	}
	normal, missingRate, cancelled := page[0].GMV, page[1].GMV, page[3].GMV
	if normal == nil || normal.ByCurrency["MXN"] != 3900 || normal.CNYCents == nil || *normal.CNYCents != 1300 {
		t.Fatalf("split order with duplicate identifier and one returned package: %+v", normal)
	}
	if missingRate == nil || missingRate.ByCurrency["MXN"] != 1400 || missingRate.CNYCents != nil {
		t.Fatalf("missing FX: %+v", missingRate)
	}
	if cancelled == nil || len(cancelled.ByCurrency) != 1 || cancelled.ByCurrency["MXN"] != 0 || cancelled.CNYCents == nil || *cancelled.CNYCents != 0 {
		t.Fatalf("cancelled by order notification: %+v", cancelled)
	}
	for _, i := range []int{2, 4, 5, 6} {
		if page[i].GMV != nil {
			t.Errorf("unexpected GMV for missing amount, match or order: %+v", page[i])
		}
	}
	for i, want := range []string{"2026-10-31", "2026-11-01", "2026-11-01", "2026-11-01", "", "", ""} {
		if got := page[i].OrderPaidDate; got != want {
			t.Errorf("%s payment date = %q, want %q", page[i].Order, got, want)
		}
	}
}
