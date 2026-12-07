package store

import (
	"encoding/json"
	"strings"
	"time"
)

type OrderListEntry struct {
	ID                  int64
	PackageID           string
	CapturedAt          string
	ProcurementEligible bool
	SalesCancelled      bool
}

type OrderList struct {
	Entries         []OrderListEntry
	Counts          map[string]int
	SalesOrderCount int
}

const indexedMembershipFields = `p.package_id,p.package_status,p.operate_status,p.purchase_status,p.isolated,p.refunded`

type indexedMembership struct {
	packageID, state, operation, purchase string
	isolated, refunded                    bool
}

func (m *indexedMembership) columns() []any {
	return []any{&m.packageID, &m.state, &m.operation, &m.purchase, &m.isolated, &m.refunded}
}

func (m indexedMembership) membership(scopes orderScopes) ([]string, string) {
	fields := object{"opOrderPackageId": m.packageID, "appPackageStatus": m.state, "appPackageOperateStatus": m.operation, "appPurchaseStatus": m.purchase}
	if m.isolated {
		fields["isIsolation"] = "1"
	}
	if m.refunded {
		fields["items"] = []object{{"isRefund": "1"}}
	}
	return scopes.Membership(fields)
}

func orderListScope(account string, userID int64, shops []string) (string, []any) {
	where := "p.account_id=?"
	args := []any{account}
	if userID != 0 {
		where += " AND p.single_shop=1 AND EXISTS (SELECT 1 FROM user_shops us WHERE us.user_id=? AND us.account_id=p.account_id AND us.shop_id=p.shop_id)"
		args = append(args, userID)
	}
	if len(shops) != 0 {
		filter, _ := json.Marshal(shops)
		where += " AND p.shop_id IN (SELECT value FROM json_each(?))"
		args = append(args, string(filter))
	}
	return where, args
}

// Filter, count and sort lightweight entries before the caller chooses a page.
func FindOrders(db rowsQuerier, account string, userID int64, shops []string, query string, sales SalesOrderFilter, status, purchase string) (OrderList, error) {
	list := OrderList{Counts: map[string]int{"waitPurchase": 0, "hasPurchase": 0, "all": 0, "waitProcess": 0, "waitShip": 0, "submitPlatform": 0, "waitReceiverConfirm": 0, "isolation": 0, "closed": 0}}
	filterSales := sales.PaidDate != "" || sales.Status != ""
	where, args := orderListScope(account, userID, shops)
	var salesKeys map[int64][4]string
	var salesStates map[[4]string]int
	var err error
	if filterSales {
		salesKeys, salesStates, err = indexedSalesOrders(db, where, args, sales.PaidDate)
		if err != nil {
			return list, err
		}
	}
	scopes, err := loadOrderScopes(db, account)
	if err != nil {
		return list, err
	}
	query = strings.ToLower(query)
	jsonQuery := strings.Contains(query, `"`)
	var itemMatches map[int64]bool
	if query != "" && !jsonQuery {
		itemMatches, err = orderItemMatches(db, where, args, query)
		if err != nil {
			return list, err
		}
	}
	rows, err := db.Query("SELECT "+indexedMembershipFields+`,p.id,p.captured_at,p.package_number,p.order_number,p.order_info_number,
		p.order_id,p.order_info_id,p.shop_id,p.shop_name,p.platform_shop_name,p.platform
		FROM order_list_index p WHERE `+where+" ORDER BY p.captured_at DESC,p.package_id DESC", args...)
	if err != nil {
		return list, err
	}
	defer rows.Close()
	for rows.Next() {
		var m indexedMembership
		var entry OrderListEntry
		var metadata [9]string
		columns := append(m.columns(), &entry.ID, &entry.CapturedAt)
		for i := range metadata {
			columns = append(columns, &metadata[i])
		}
		if err := rows.Scan(columns...); err != nil {
			return list, err
		}
		tabs, purchaseScope := m.membership(scopes)
		matches := filterSales && status == "all"
		for _, tab := range tabs {
			list.Counts[tab]++
			if tab == "waitProcess" && purchaseScope != "" {
				list.Counts[purchaseScope]++
			}
			matches = matches || tab == status
		}
		if !matches || (status == "waitProcess" && purchase != "" && purchase != purchaseScope) {
			continue
		}
		key, inSales := salesKeys[entry.ID]
		state := salesStates[key]
		if filterSales && (!inSales || (sales.Status == "valid" && state != salesValid) ||
			(sales.Status == "cancelled" && state != salesCancelled)) {
			continue
		}
		if query != "" && !jsonQuery && !itemMatches[entry.ID] &&
			!matchesOrderSearch(query, m.packageID, metadata[:]) {
			continue
		}
		entry.PackageID = m.packageID
		entry.ProcurementEligible = purchaseScope == "waitPurchase"
		entry.SalesCancelled = inSales && state == salesCancelled
		list.Entries = append(list.Entries, entry)
	}
	if err := rows.Err(); err != nil {
		return list, err
	}
	if err := rows.Close(); err != nil {
		return list, err
	}
	if jsonQuery {
		// Existing internal callers also use JSON fragments to search fields.
		details, err := loadOrderDetails(db, account, list.Entries)
		if err != nil {
			return list, err
		}
		matching := list.Entries[:0]
		for i, p := range details {
			data, _ := json.Marshal(p)
			if strings.Contains(strings.ToLower(string(data)), query) {
				matching = append(matching, list.Entries[i])
			}
		}
		list.Entries = matching
	}
	if filterSales {
		keys := make(map[[4]string]bool)
		for _, entry := range list.Entries {
			keys[salesKeys[entry.ID]] = true
		}
		list.SalesOrderCount = len(keys)
	}
	return list, nil
}

func matchesOrderSearch(query, packageID string, metadata []string) bool {
	if strings.Contains(strings.ToLower(packageID), query) {
		return true
	}
	for _, field := range metadata {
		if strings.Contains(strings.ToLower(field), query) {
			return true
		}
	}
	return false
}

func indexedSalesOrders(db rowsQuerier, where string, args []any, paidDate string) (map[int64][4]string, map[[4]string]int, error) {
	keys, states := map[int64][4]string{}, map[[4]string]int{}
	if paidDate != "" {
		day, err := time.Parse(time.DateOnly, paidDate)
		if err != nil {
			return keys, states, nil
		}
		// The stored prefix is in the source timezone. Recheck the exact
		// Beijing date with the same parser as GMV after the indexed lookup.
		where += " AND p.paid_prefix BETWEEN ? AND ?"
		args = append(args, day.AddDate(0, 0, -2).Format(time.DateOnly), day.AddDate(0, 0, 2).Format(time.DateOnly))
	}
	rows, err := db.Query(`
	 SELECT p.id,p.paid_at,p.platform,p.sales_shop,
	 coalesce('order:'||nullif(p.order_number,''),'order:'||nullif(p.order_info_number,''),
	          'erp:'||nullif(p.order_id,''),'erp:'||nullif(p.order_info_id,''),''),
	 CASE WHEN EXISTS (SELECT 1 FROM order_events e WHERE e.account_id=p.account_id AND e.kind='cancelled'
	                   AND e.order_number=coalesce(nullif(p.order_number,''),p.order_info_number)) THEN ? ELSE p.sales_state END
	 FROM order_list_index p WHERE p.paid_at<>'' AND p.sales_state<>? AND `+where,
		append([]any{salesCancelled, salesUnpaid}, args...)...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var paid, platform, shop, order string
		var state int
		if err := rows.Scan(&id, &paid, &platform, &shop, &order, &state); err != nil {
			return nil, nil, err
		}
		day := salesPaymentDate(paid)
		if day == "" || (paidDate != "" && day != paidDate) || order == "" {
			continue
		}
		key := [4]string{day, platform, shop, order}
		keys[id] = key
		if state > states[key] {
			states[key] = state
		}
	}
	return keys, states, rows.Err()
}

// Search persisted order item titles, specs and IDs, including the newest
// saved translations. Some older package rows have no extracted item rows.
func orderItemMatches(db rowsQuerier, where string, args []any, query string) (map[int64]bool, error) {
	rows, err := db.Query(`
	 WITH scoped AS (
	  SELECT p.id,p.account_id,p.package_id,p.has_items FROM order_list_index p WHERE `+where+`
	 ), details AS (
	  SELECT p.id,p.account_id,p.package_id,i.external_item_id AS item_id,i.title,i.spec,i.platform_sku_id AS sku,i.payload
	  FROM scoped p JOIN order_items i ON i.account_id=p.account_id AND i.package_id=p.id
	  UNION ALL
	  SELECT p.id,p.account_id,p.package_id,coalesce(j.value->>'$.opOrderItemId',''),
	   coalesce(j.value->>'$.title',''),coalesce(j.value->>'$.skuSubName',''),coalesce(j.value->>'$.platformSkuId',''),j.value
	  FROM scoped p JOIN packages raw ON raw.id=p.id JOIN json_each(raw.payload,'$.items') j
	  WHERE p.has_items=1 AND j.type='object' AND NOT EXISTS (
	   SELECT 1 FROM order_items i WHERE i.account_id=p.account_id AND i.package_id=p.id)
	 )
	 SELECT d.id,d.title,d.spec,d.sku,d.item_id,coalesce(d.payload->>'$.platformItemId',''),
	  coalesce(CASE WHEN t.id IS NULL THEN d.payload->>'$.cnTitle' ELSE t.payload->>'$.cnTitle' END,''),
	  coalesce(CASE WHEN t.id IS NULL THEN d.payload->>'$.skuSubCnName' ELSE t.payload->>'$.skuSubCnName' END,'')
	 FROM details d LEFT JOIN translations t ON t.account_id=d.account_id AND t.package_id=d.package_id AND t.item_id=d.item_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		var fields [7]string
		if err := rows.Scan(&id, &fields[0], &fields[1], &fields[2], &fields[3], &fields[4], &fields[5], &fields[6]); err != nil {
			return nil, err
		}
		for _, field := range fields {
			if strings.Contains(strings.ToLower(field), query) {
				out[id] = true
				break
			}
		}
	}
	return out, rows.Err()
}
