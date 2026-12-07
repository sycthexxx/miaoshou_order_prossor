package store

import (
	"path/filepath"
	"testing"
)

func TestSettlementAnalysisGroupsProductsAcrossVariants(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := Create(db, "test")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, fixture := range []struct {
		order, sku, product string
		gross, fees         int64
	}{
		{"101", "red", "1737537955150267735", 10000, -2500},
		{"102", "blue", "1737537955150267735", 10000, -500},
		{"103", "green", "1737537955150267744", 10000, -1000},
		{"104", "black", "1737537955150267735", 10000, -10000},
		{"105", "white", "1737537955150267735", 10000, -12000},
	} {
		exec(`INSERT INTO packages(account_id,package_id,payload,captured_at,source_file)
		 VALUES(?,?,json_object('shopId','A','platform','tiktok','orderInfo',json_object('platformOrderSn',?)),'2026','x')`, account, fixture.order, fixture.order)
		exec(`INSERT INTO order_items(account_id,package_id,external_item_id,platform_sku_id,title,spec,quantity,is_gift,payload)
		 SELECT ?,id,?,?,'相同标题',?,1,0,json_object('platformItemId',?,'picUrlThumb','https://example.com/'||?||'.jpg') FROM packages WHERE account_id=? AND package_id=?`,
			account, fixture.order, fixture.sku, fixture.sku, fixture.product, fixture.sku, account, fixture.order)
		exec(`INSERT INTO settlement_statements(account_id,shop_id,statement_id,currency,settled_on,payment_id,net,gross,fees,adjustment,fingerprint,source_file)
		 VALUES(?,'A',?,'MXN','2026-11-01','',?,?,?,0,?,'fixture.xlsx')`, account, fixture.order, fixture.gross+fixture.fees, fixture.gross, fixture.fees, fixture.order)
		exec(`INSERT INTO settlement_lines(statement,source_row,kind,transaction_id,order_number,sku,product,variant,quantity,net,gross,fees,adjustment,buyer_paid,fields)
		 SELECT id,1,'订单',statement_id,statement_id,?,'相同标题','',1,net,gross,fees,0,gross,'{"联盟佣金":"-5.00","包裹计费重量":"8.25","买家支付运费":"8.27","商家运费":"-1.03"}'
		 FROM settlement_statements WHERE account_id=? AND statement_id=?`, fixture.sku, account, fixture.order)
	}
	// A negative settlement line on a net-positive order still reduces its total.
	exec(`INSERT INTO settlement_lines(statement,source_row,kind,transaction_id,order_number,sku,product,variant,quantity,net,gross,fees,adjustment,buyer_paid,fields)
	 SELECT id,2,'订单','101','101','red','相同标题','',1,-500,0,-500,0,0,'{"包裹计费重量":"0","买家支付运费":"0","商家运费":"0"}'
	 FROM settlement_statements WHERE account_id=? AND statement_id='101'`, account)
	exec(`INSERT INTO order_items(account_id,package_id,external_item_id,platform_sku_id,title,spec,quantity,is_gift,payload)
	 SELECT ?,id,'gift','gift','袜子','',1,1,'{}' FROM packages WHERE account_id=? AND package_id='101'`, account, account)
	exec(`INSERT INTO settlement_lines(statement,source_row,kind,transaction_id,order_number,sku,product,variant,quantity,net,gross,fees,adjustment,buyer_paid,fields)
	 SELECT id,3,'订单','101','101','gift','袜子','',1,0,0,0,0,0,'{"包裹计费重量":"57.75","买家支付运费":"71.73","商家运费":"-8.97"}'
	 FROM settlement_statements WHERE account_id=? AND statement_id='101'`, account)
	const product = "1737537955150267735"
	report, err := ReadSettlementAnalysis(t.Context(), db, 0, AssignedShop{}, product, "", 1)
	if err != nil || len(report.Groups) != 1 || report.Varied != 1 {
		t.Fatalf("group report: %+v, %v", report, err)
	}
	group := report.Groups[0]
	if group.Count != 2 || group.Min != 7000 || group.Max != 9500 || group.Products[0].PicURLThumb != "https://example.com/blue.jpg" {
		t.Fatalf("group totals: %+v", group)
	}
	detail, err := ReadSettlementAnalysis(t.Context(), db, 0, AssignedShop{}, product, group.Key, 1)
	if err != nil || detail.Count != 2 || detail.Low == nil || detail.High == nil || detail.Low.Order != "101" ||
		detail.High.Order != "102" || detail.Low.Net != 7000 || detail.Low.Breakdown["联盟佣金"] != -500 {
		t.Fatalf("details: %+v, %v", detail, err)
	}
	low := detail.Low
	if low.TotalFreight == nil || *low.TotalFreight != 9000 {
		t.Fatalf("expected 90 MXN total freight across SKU lines: %+v", low)
	}
	if low.ProductWeight == nil || *low.ProductWeight != 8.25 || low.GiftWeight == nil || *low.GiftWeight != 57.75 ||
		low.TotalWeight == nil || *low.TotalWeight != 66 || low.Breakdown["买家支付运费"] != 8000 || low.Breakdown["商家运费"] != -1000 {
		t.Fatalf("order freight and weight: %+v", low)
	}
	denied, err := ReadSettlementAnalysis(t.Context(), db, 999, AssignedShop{}, product, group.Key, 1)
	if err != nil || denied.Count != 0 || denied.Selected != nil {
		t.Fatalf("unauthorized group: %+v, %v", denied, err)
	}
}
