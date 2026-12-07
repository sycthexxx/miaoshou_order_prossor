package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestEmployeeReadScopeFiltersPackagesAndProductsBeforeCounting(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	first, err := Create(db, "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := Create(db, "second")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := db.Exec(statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	const employee = 2
	exec("INSERT INTO app_users(id,username,password,is_admin) VALUES(?, 'staff', 'test', 0)", employee)
	exec("INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(?,?,?),(?,?,?)", employee, first, "A", employee, second, "B")
	const day = "2026-11-30"
	add := func(account, id, shop, itemShop string, extra object) {
		t.Helper()
		item := object{"opOrderItemId": id, "shopId": itemShop, "platform": "tiktok", "platformItemId": id}
		pay := object{
			"shopId": shop, "platform": "tiktok", "platformOrderSn": id, "appPackageStatus": "wait_seller_send",
			"appPackageOperateStatus": "wait_process", "appPurchaseStatus": "2", "currency": "CNY",
			"orderInfo": object{"gmtPay": day + " 00:01:00", "gmtOrderStart": day + " 00:00:00"},
			"orderPackageAmountDetail": object{"payAmount": 10,
				"incomeDetail": object{"platformDiscount": 0, "shippingFeePlatformDiscount": 0, "shippingFeeSellerDiscount": 0}},
			"items": []object{item},
		}
		for k, v := range extra {
			pay[k] = v
		}
		payload, err := json.Marshal(pay)
		if err != nil {
			t.Fatal(err)
		}
		line, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		exec("INSERT INTO packages(account_id,package_id,payload,captured_at,source_file) VALUES(?,?,?,?,'test')", account, id, string(payload), day)
		exec(`INSERT INTO order_items(account_id,package_id,external_item_id,platform_sku_id,title,spec,quantity,is_gift,payload)
			SELECT account_id,id,?,?,'title','spec',2,0,? FROM packages WHERE account_id=? AND package_id=?`, id, id, string(line), account, id)
	}
	add(first, "visible-first", "A", "A", nil)
	add(first, "hidden-other-shop", "B", "B", nil)
	add(first, "hidden-mixed", "A", "B", nil)
	add(first, "hidden-collated", "A", "A", object{"subPackageList": []object{{"shopId": "B"}}})
	add(first, "hidden-unidentified", "", "A", nil)
	add(second, "visible-second", "B", "B", nil)
	add(second, "hidden-same-shop-id-as-first", "A", "A", nil)
	for _, pair := range [][2]string{{first, "A"}, {first, "B"}, {second, "A"}, {second, "B"}} {
		exec(`INSERT INTO shop_products(account_id,platform,shop_id,platform_item_id,payload,captured_at,source_file)
			VALUES(?,'tiktok',?,'product',json_object('shopId',?,'status','onsale'),?,'test')`, pair[0], pair[1], pair[1], day)
	}

	for _, account := range []string{first, second} {
		result, err := OrdersForUser(db, account, employee, "", 1, 1, "all")
		if err != nil || result["total"] != 1 || result["counts"].(map[string]int)["all"] != 1 {
			t.Fatal(result, err)
		}
		items := result["items"].([]object)
		if len(items) != 1 || (account == first && items[0]["opOrderPackageId"] != "visible-first") ||
			(account == second && items[0]["opOrderPackageId"] != "visible-second") {
			t.Fatal(items)
		}
		saleOrders, err := OrdersWithSalesFilterForUser(db, account, employee, "", 1, 20, SalesOrderFilter{PaidDate: day, Status: "valid"}, "all")
		if err != nil || saleOrders["salesOrderCount"] != 1 {
			t.Fatal(saleOrders, err)
		}
		products, err := ProductsForUser(db, account, employee, "", 1, "onsale")
		if err != nil || products["total"] != 1 || products["counts"].(map[string]int)["onsale"] != 1 {
			t.Fatal(products, err)
		}
		stats, err := ShipmentStatsForUser(db, account, employee, day, day)
		if err != nil || len(stats) != 1 || stats[0].Quantity != 2 {
			t.Fatal(stats, err)
		}
		daily, err := DailyGMVForUser(db, account, employee)
		if err != nil || daily[day] == nil || daily[day].CNYCents != 1000 || daily[day].TotalOrders != 1 {
			t.Fatal(daily, err)
		}
		ranged, err := RangeGMVForUser(db, account, employee, day, day)
		if err != nil || ranged.TotalOrders != daily[day].TotalOrders || ranged.CNYCents != daily[day].CNYCents {
			t.Fatal(ranged, err)
		}
		shipped, err := ShippedSummaryForUser(db, account, employee)
		if err != nil || len(shipped) != 1 || len(shipped[0].Groups) != 1 || len(shipped[0].Groups[0].Orders) != 1 {
			t.Fatal(shipped, err)
		}
	}
	for _, id := range []string{"visible-first", "hidden-other-shop", "hidden-mixed", "hidden-collated", "hidden-unidentified"} {
		if allowed, err := CanAccessPackage(context.Background(), db, first, employee, id); err != nil || allowed != (id == "visible-first") {
			t.Fatal(id, allowed, err)
		}
	}
	if total, err := RangeGMV(db, first, day, day); err != nil || total.TotalOrders != 5 {
		t.Fatal(total, err)
	}
}
