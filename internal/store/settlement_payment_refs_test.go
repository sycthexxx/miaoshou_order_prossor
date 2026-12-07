package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"order_processor/internal/settlement"
)

func TestSettlementOrderPaymentRefs(t *testing.T) {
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
	if _, err = db.Exec("INSERT INTO shop_directory(account_id,shop_id) VALUES(?,'A')", account); err != nil {
		t.Fatal(err)
	}
	line := settlement.Line{Row: 2, OrderID: "111", TransactionID: "111", Kind: "订单", Net: 100}
	secondSKU := line
	secondSKU.Row, secondSKU.SKUID = 3, "another-sku"
	book := settlement.Workbook{
		Currency: "MXN",
		Statements: []settlement.Statement{
			{ID: "51", PaymentID: "81", Date: "2026-11-02", Net: 200, Lines: []settlement.Line{line, secondSKU}},
			{ID: "52", PaymentID: "81", Date: "2026-11-03", Net: 100, Lines: []settlement.Line{line}},
			{ID: "53", PaymentID: "82", Date: "2026-11-04", Net: 100, Lines: []settlement.Line{line}},
			{ID: "54", Date: "2026-11-05", Net: 100, Lines: []settlement.Line{line}},
		},
		Payments: []settlement.Payment{{ID: "81", Status: "已付款", SettlementAmount: 300}},
	}
	result, err := ProcessSettlementForUser(ctx, db, 1, shop, "test.xlsx", &book, true)
	if err != nil || !result.CanImport {
		t.Fatal(result, err)
	}
	for _, tc := range []struct {
		filter SettlementFilter
		want   []SettlementPaymentRef
		net    int64
	}{
		{SettlementFilter{}, []SettlementPaymentRef{{"81", true}, {"82", false}}, 500},
		{SettlementFilter{From: "2026-11-04"}, []SettlementPaymentRef{{"82", false}}, 200},
		{SettlementFilter{StatementID: "54"}, []SettlementPaymentRef{}, 100},
	} {
		rep, err := ReadSettlements(ctx, db, 0, tc.filter)
		if err != nil || rep.Count != 1 || rep.Items[0].Payments == nil || !slices.Equal(rep.Items[0].Payments, tc.want) || rep.Items[0].Net != tc.net {
			t.Fatalf("filter %+v: report %+v, err %v", tc.filter, rep, err)
		}
	}
}
