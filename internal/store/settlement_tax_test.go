package store

import (
	"math"
	"path/filepath"
	"testing"
)

func TestSettlementTaxBandsAndScope(t *testing.T) {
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
	for _, shop := range []string{"A", "B"} {
		exec(`INSERT INTO settlement_payments VALUES(?,?,'1','MXN','','2026-11-01','已付款','',0,0,'fixture')`, account, shop)
		exec(`INSERT INTO settlement_statements VALUES(NULL,?,?,'1','MXN','2026-11-01','1',0,0,0,0,'fixture','fixture')`, account, shop)
		exec(`INSERT INTO settlement_lines
		 SELECT id,1,'订单','101','101','','','',1,100,100,0,0,10000,'{"包裹计费重量":"100","进口 IVA":"-20","商家运费":"-10","买家支付运费":"20","平台运费减免":"5"}'
		 FROM settlement_statements WHERE shop_id=?`, shop)
	}
	exec(`INSERT INTO settlement_lines
	 SELECT id,2,'订单','102','102','','','',1,100,100,0,0,10000,'{"包裹计费重量":"500","进口 IVA":"-50","商家运费":"-100","买家支付运费":"0"}'
	 FROM settlement_statements WHERE shop_id='A'`)
	exec(`INSERT INTO settlement_lines
	 SELECT id,3,'订单','103','103','','','',1,100,100,0,0,10000,'{"包裹计费重量":"500","进口 IVA":"-50","商家运费":"-100","买家支付运费":"0","客户退款":"-2"}'
	 FROM settlement_statements WHERE shop_id='A'`)
	bands, err := ReadSettlementTax(t.Context(), db, 0, AssignedShop{ShopID: "A"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(bands) != 5 || bands[0].Orders != 1 || bands[1].Orders != 1 ||
		math.Abs(bands[0].Freight.Average-.35) > 1e-9 ||
		math.Abs(bands[1].Freight.Average-.2) > 1e-9 {
		t.Fatalf("unexpected bands: %+v", bands)
	}
	tax, err := ReadSettlementTax(t.Context(), db, 0, AssignedShop{ShopID: "A"}, false)
	if err != nil || len(tax) != 6 || tax[0].Orders != 2 || tax[0].AverageAmount != 35 || tax[0].ShippingOrders != 2 || tax[0].TotalWeight != 600 ||
		tax[0].Shipping != (settlementShipping{Total: 13500, Buyer: 2000, Platform: 500, Merchant: 11000}) ||
		math.Abs(tax[0].IVA.Average-.35) > 1e-9 {
		t.Fatalf("buyer payment bands: %+v, %v", tax, err)
	}
	page, err := ReadSettlements(t.Context(), db, 0, SettlementFilter{Shop: "A", View: "orders"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range page.Items {
		if row.Order == "101" && row.TotalWeight != nil && *row.TotalWeight == 100 &&
			row.Shipping["MXN"] == (settlementShipping{Total: 3500, Buyer: 2000, Platform: 500, Merchant: 1000}) {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing order shipping split: %+v", page.Items)
	}
	forbidden, err := ReadSettlementTax(t.Context(), db, 123, AssignedShop{ShopID: "A"}, true)
	if err != nil || forbidden[0].Orders != 0 || forbidden[1].Orders != 0 {
		t.Fatalf("unassigned scope: %+v, %v", forbidden, err)
	}
}
