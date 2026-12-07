package store

import (
	"context"
	"database/sql"
	"sort"
	"strconv"
	"strings"
)

type OperatingSales map[AssignedShop]map[string]*DailySales

type OperatingTotals struct {
	GMV        int64 `json:"gmv"`
	Payout     int64 `json:"payout"`
	Cost       int64 `json:"cost"`
	Orders     int   `json:"orders"`
	Incomplete int   `json:"incomplete"`
}

func (t *OperatingTotals) addSales(s *DailySales) {
	t.GMV += s.CNYCents
	t.Orders += s.Orders
	t.Incomplete += s.Incomplete
}

type OperatingDay struct {
	Date string `json:"date"`
	OperatingTotals
}

type OperatingGroup struct {
	Key      string         `json:"key"`
	Label    string         `json:"label"`
	Shops    []string       `json:"shops,omitempty"`
	ShopRefs []AssignedShop `json:"shopRefs,omitempty"`
	OperatingTotals
	Days  []OperatingDay `json:"days,omitempty"`
	Costs []CostEntry    `json:"costs,omitempty"`
	days  map[string]*OperatingDay
}

type OperatingMonth struct {
	Month string `json:"month"`
	OperatingTotals
	Groups []*OperatingGroup `json:"groups"`
	groups map[string]*OperatingGroup
}

func ReadShopOperations(ctx context.Context, db *sql.DB, userID int64, sales OperatingSales, payouts []SettlementMonth, from, to, group string) ([]*OperatingMonth, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	catalog, err := ShopCatalogForUser(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	shops := make(map[AssignedShop]ShopOption, len(catalog))
	for _, shop := range catalog {
		shops[shop.AssignedShop] = shop
	}
	receipts := "''"
	if group != "" {
		receipts = costReceiptsJSON
	}
	rows, err := tx.QueryContext(ctx, `
	 SELECT e.id,n.name,e.cost_date,e.amount_cents,t.employee_id,coalesce(u.username,t.employee_name),t.account_id,t.shop_id,t.shop_name,`+receipts+`,coalesce(e.receipt_type,'')
	 FROM active_cost_entries e JOIN cost_names n ON n.id=e.cost_name_id
	 JOIN cost_entry_targets t ON t.cost_id=e.id LEFT JOIN app_users u ON u.id=t.employee_id
	 WHERE e.cost_date<>'' AND (?1='' OR e.cost_date>=?1) AND (?2='' OR e.cost_date<=?2||'-31')
	  AND (t.shop_id<>'' OR t.employee_id<>0) 
	  AND `+costViewerScope+`
	 ORDER BY e.cost_date DESC,e.id DESC`, from, to, sql.Named("cost_viewer", userID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var costs []CostEntry
	for rows.Next() {
		var cost CostEntry
		var files string
		if err := rows.Scan(&cost.ID, &cost.Name, &cost.CostDate, &cost.AmountCents, &cost.EmployeeID, &cost.Employee, &cost.AccountID, &cost.ShopID, &cost.Shop, &files, &cost.ReceiptType); err != nil {
			return nil, err
		}
		if group != "" {
			if err := cost.setReceipts(files); err != nil {
				return nil, err
			}
		}
		costs = append(costs, cost)
		if cost.ShopID != "" && shops[cost.AssignedShop].ShopID == "" {
			shops[cost.AssignedShop] = ShopOption{AssignedShop: cost.AssignedShop, Name: cost.Shop}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for shop := range sales {
		if shops[shop].ShopID == "" {
			shops[shop] = ShopOption{AssignedShop: shop}
		}
	}
	for _, payout := range payouts {
		if payout.PayoutCNY != 0 && shops[payout.AssignedShop].ShopID == "" {
			shops[payout.AssignedShop] = ShopOption{AssignedShop: payout.AssignedShop}
		}
	}
	employees, err := costEmployees(ctx, tx, shops)
	if err != nil {
		return nil, err
	}
	owners := make(map[AssignedShop][]CostEmployee)
	for _, employee := range employees {
		for _, shop := range employee.Shops {
			owners[shop.AssignedShop] = append(owners[shop.AssignedShop], employee)
		}
	}
	months := map[string]*OperatingMonth{}
	rowFor := func(date string, shop AssignedShop, employee int64, name string) (*OperatingMonth, *OperatingGroup) {
		key := strconv.FormatInt(employee, 10)
		if shop.ShopID != "" {
			assigned := owners[shop]
			if len(assigned) == 1 {
				key, name = strconv.FormatInt(assigned[0].ID, 10), assigned[0].Name
			} else {
				key = shop.AccountID + "/" + shop.ShopID
				names := make([]string, 0, len(assigned))
				for _, owner := range assigned {
					names = append(names, owner.Name)
				}
				name = strings.Join(names, "、")
				if name == "" {
					name = "未分配员工"
				}
			}
		}
		m := months[date[:7]]
		if m == nil {
			m = &OperatingMonth{Month: date[:7], groups: map[string]*OperatingGroup{}}
			months[m.Month] = m
		}
		row := m.groups[key]
		if row == nil {
			row = &OperatingGroup{Key: key, Label: name}
			m.groups[key] = row
		}
		if shop.ShopID != "" {
			for _, existing := range row.ShopRefs {
				if existing == shop {
					return m, row
				}
			}
			row.ShopRefs = append(row.ShopRefs, shop)
			row.Shops = append(row.Shops, shopDisplayName(shops[shop]))
		}
		return m, row
	}
	for shop, days := range sales {
		for date, total := range days {
			if from != "" && (date[:7] < from || date[:7] > to) {
				continue
			}
			m, row := rowFor(date, shop, 0, "")
			m.addSales(total)
			row.addSales(total)
			if group == row.Key {
				if row.days == nil {
					row.days = map[string]*OperatingDay{}
				}
				if row.days[date] == nil {
					row.days[date] = &OperatingDay{Date: date}
				}
				row.days[date].addSales(total)
			}
		}
	}
	for _, payout := range payouts {
		if payout.PayoutCNY == 0 || (from != "" && (payout.Month < from || payout.Month > to)) {
			continue
		}
		m, row := rowFor(payout.Month, payout.AssignedShop, 0, "")
		m.Payout += payout.PayoutCNY
		row.Payout += payout.PayoutCNY
	}
	for _, cost := range costs {
		m, row := rowFor(cost.CostDate, cost.AssignedShop, cost.EmployeeID, cost.Employee)
		m.Cost += cost.AmountCents
		row.Cost += cost.AmountCents
		if group == row.Key {
			row.Costs = append(row.Costs, cost)
		}
	}
	out := make([]*OperatingMonth, 0, len(months))
	for _, m := range months {
		for _, row := range m.groups {
			if group != "" && row.Key != group {
				continue
			}
			for _, day := range row.days {
				row.Days = append(row.Days, *day)
			}
			sort.Slice(row.Days, func(i, j int) bool { return row.Days[i].Date > row.Days[j].Date })
			sort.Strings(row.Shops)
			m.Groups = append(m.Groups, row)
		}
		sort.Slice(m.Groups, func(i, j int) bool {
			a, b := m.Groups[i], m.Groups[j]
			if a.Label != b.Label {
				return a.Label < b.Label
			}
			return a.Key < b.Key
		})
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Month > out[j].Month })
	return out, nil
}
