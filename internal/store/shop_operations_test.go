package store

import (
	"path/filepath"
	"testing"
)

func TestShopOperationsByMonthAndGroup(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	account, err := Create(db, "finance")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO app_users(id,username,password,is_admin) VALUES(21,'viewer','fixture',0),(22,'shared','fixture',0)`)
	exec(`INSERT INTO user_shops(user_id,account_id,shop_id) VALUES(21,?,'A'),(22,?,'A'),(22,?,'B'),(22,?,'C')`, account, account, account, account)
	exec(`INSERT INTO cost_names(id,name) VALUES(1,'广告'),(2,'采购')`)
	exec(`INSERT INTO cost_entries(id,cost_name_id,amount_cents,cost_date,created_by,created_at) VALUES
	(1,1,2000,'2026-11','u','time'),(2,2,5000,'2026-11-15','u','time'),
	(3,2,6000,'2026-11','u','time'),(4,2,9000,NULL,'u','time'),(5,2,700,'2026-11','u','time'),(6,2,2500,'2026-11','u','time')`)
	exec(`INSERT INTO cost_entry_targets(cost_id,employee_id,employee_name,account_id,shop_id,shop_name) VALUES
	(1,21,'viewer',?,'A','A'),(2,21,'viewer','','',''),(3,22,'shared','','',''),(4,21,'viewer','','',''),(5,22,'shared','','','')`, account)
	exec(`INSERT INTO cost_entry_deletions(cost_id,deleted_by,deleted_at) VALUES(5,'u','time')`)
	a, b, c := AssignedShop{account, "A"}, AssignedShop{account, "B"}, AssignedShop{account, "C"}
	sales := OperatingSales{
		a: {"2026-11-01": {CNYCents: 15000, Orders: 1}, "2026-10-31": {CNYCents: 20000, Orders: 1}},
		b: {"2026-11-05": {CNYCents: 30000, Orders: 2}},
		c: {"2026-11-05": {CNYCents: 50000, Orders: 2, Incomplete: 1}},
	}
	payouts := []SettlementMonth{
		{AssignedShop: a, Month: "2026-11", PayoutCNY: -1500},
		{AssignedShop: b, Month: "2026-11", PayoutCNY: 18000},
		{AssignedShop: c, Month: "2026-11", PayoutCNY: 28000},
		{AssignedShop: c, Month: "2026-10", PayoutCNY: 4000},
	}
	report, err := ReadShopOperations(t.Context(), db, 0, sales, payouts, "", "", "")
	if err != nil || len(report) != 2 {
		t.Fatalf("report: %+v, %v", report, err)
	}
	m := report[0]
	if m.Month != "2026-11" || m.GMV != 95000 || m.Payout != 44500 || m.Orders != 5 || m.Cost != 13000 || m.Incomplete != 1 || len(m.Groups) != 3 {
		t.Fatalf("monthly totals: %+v", m)
	}
	filtered, err := ReadShopOperations(t.Context(), db, 0, sales, payouts, "2026-10", "2026-10", "")
	if err != nil || len(filtered) != 1 || filtered[0].Month != "2026-10" ||
		filtered[0].Payout != 4000 || filtered[0].GMV != 20000 || filtered[0].Cost != 0 {
		t.Fatalf("filtered operating months: %+v, %v", filtered, err)
	}

	groups := map[string]*OperatingGroup{}
	for _, row := range m.Groups {
		groups[row.Key] = row
	}
	if row := groups[account+"/A"]; row == nil || row.GMV != 15000 || row.Payout != -1500 || row.Cost != 2000 || row.Label != "shared、viewer" {
		t.Fatalf("shared shop totals: %+v", row)
	}
	detail, err := ReadShopOperations(t.Context(), db, 0, sales, payouts, "2026-11", "2026-11", "22")
	if err != nil || len(detail) != 1 || len(detail[0].Groups) != 1 {
		t.Fatalf("detail: %+v, %v", detail, err)
	}
	row := detail[0].Groups[0]
	if row.GMV != 80000 || row.Payout != 46000 || row.Cost != 6000 || len(row.Days) != 1 || row.Days[0].GMV != 80000 || len(row.Costs) != 1 || row.Costs[0].ID != 3 || len(row.ShopRefs) != 2 {
		t.Fatalf("group drill-down: %+v", row)
	}
	limited, err := ReadShopOperations(t.Context(), db, 21, OperatingSales{a: sales[a]}, payouts[:1], "", "", "")
	if err != nil || len(limited) != 2 || limited[0].Cost != 7000 || limited[0].Payout != -1500 || len(limited[0].Groups) != 2 {
		t.Fatalf("authorized report: %+v, %v", limited, err)
	}
	exec(`INSERT INTO shop_directory(account_id,shop_id,name) VALUES(?, 'A', '共同店'),(?, 'C', '第三店')`, account, account)
	entry := CostEntry{Name: "广告", AmountCents: 1234, CostDate: "2026-11", CostTarget: CostTarget{AssignedShop: a}}
	saved, err := SaveCost(t.Context(), db, entry, CostReceiptChanges{}, 21)
	if err != nil || saved.EmployeeID != 0 || saved.Shop != "共同店" {
		t.Fatalf("save shared shop cost: %+v, %v", saved, err)
	}
	shared, err := ReadShopOperations(t.Context(), db, 21, OperatingSales{a: sales[a]}, payouts[:1], "2026-11", "2026-11", account+"/A")
	if err != nil || len(shared) != 1 || len(shared[0].Groups) != 1 || shared[0].Groups[0].Cost != 3234 {
		t.Fatalf("shared shop costs: %+v, %v", shared, err)
	}
	entry.AssignedShop = c
	if _, err := SaveCost(t.Context(), db, entry, CostReceiptChanges{}, 21); err != ErrCostTargetNotAllowed {
		t.Fatalf("unauthorized shop cost: %v", err)
	}

}
