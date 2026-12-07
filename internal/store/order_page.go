package store

import "encoding/json"

func LoadOrderPage(db rowsQuerier, account string, page []OrderListEntry) ([]object, error) {
	orders, err := loadOrderDetails(db, account, page)
	if err != nil || len(orders) == 0 {
		return orders, err
	}
	states, err := domesticTrackingStates(db, account)
	if err != nil {
		return nil, err
	}
	if len(states) != 0 {
		for _, order := range orders {
			purchases, err := withDomesticTracking(order["firstMilePurchases"].(json.RawMessage), states)
			if err != nil {
				return nil, err
			}
			order["firstMilePurchases"] = purchases
		}
	}
	return orders, nil
}

func loadOrderDetails(db rowsQuerier, account string, entries []OrderListEntry) ([]object, error) {
	details := make([]object, 0, len(entries))
	if len(entries) == 0 {
		return details, nil
	}
	ids := make([]int64, len(entries))
	byID := make(map[int64]OrderListEntry, len(entries))
	for i, entry := range entries {
		ids[i] = entry.ID
		byID[entry.ID] = entry
	}
	encoded, _ := json.Marshal(ids)
	rows, err := db.Query(`
	 SELECT p.id,p.package_id,p.payload,p.captured_at,p.source_file,coalesce(l.purchases,'[]'),coalesce(l.captured_at,'')
	 FROM json_each(?) ids CROSS JOIN packages p ON p.id=ids.value AND p.account_id=?
	 LEFT JOIN package_purchase_logistics l ON l.account_id=p.account_id AND l.package_id=p.package_id
	 ORDER BY ids.key`, string(encoded), account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	productKeys := make(map[productKey]bool)
	for rows.Next() {
		var id int64
		var externalID, raw, at, file, purchases, logisticsAt string
		if err := rows.Scan(&id, &externalID, &raw, &at, &file, &purchases, &logisticsAt); err != nil {
			return nil, err
		}
		var p object
		if err := decode([]byte(raw), &p); err != nil {
			return nil, err
		}
		p["id"], p["opOrderPackageId"], p["capturedAt"], p["sourceFile"] = id, externalID, at, file
		p["firstMilePurchases"], p["firstMileCapturedAt"] = json.RawMessage(purchases), logisticsAt
		p["procurementEligible"] = byID[id].ProcurementEligible
		if byID[id].SalesCancelled {
			p["salesOrderCancelled"] = true
		}
		items := objects(p["items"])
		p["items"] = items
		for _, item := range items {
			productKeys[orderProductKey(p, item)] = true
		}
		details = append(details, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	products, err := orderPageProducts(db, account, productKeys)
	if err != nil {
		return nil, err
	}
	translations, err := orderPageTranslations(db, account, entries)
	if err != nil {
		return nil, err
	}
	for _, p := range details {
		for _, item := range p["items"].([]object) {
			product := products[orderProductKey(p, item)]
			item["sourceState"] = sourceState(product)
			if product != nil {
				item["productLocalId"], item["sourceList"] = product["id"], product["sourceList"]
			}
			if t := translations[text(p["opOrderPackageId"])+"/"+text(item["opOrderItemId"])]; t != nil {
				item["skuSubCnName"], item["cnTitle"] = t["skuSubCnName"], t["cnTitle"]
			}
		}
	}
	return details, nil
}

func orderProductKey(p, item object) productKey {
	platform, shop := text(item["platform"]), text(item["shopId"])
	if platform == "" {
		platform = text(p["platform"])
	}
	if shop == "" {
		shop = text(p["shopId"])
	}
	return productKey{platform, shop, text(item["platformItemId"])}
}

func orderPageProducts(db rowsQuerier, account string, keys map[productKey]bool) (map[productKey]object, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	values := make([][3]string, 0, len(keys))
	for key := range keys {
		values = append(values, [3]string{key.platform, key.shop, key.id})
	}
	encoded, _ := json.Marshal(values)
	rows, err := db.Query(`
	 SELECT p.id,p.platform,p.shop_id,p.platform_item_id,p.payload
	 FROM json_each(?) k CROSS JOIN shop_products p
	 ON p.account_id=? AND p.platform=k.value->>'$[0]' AND p.shop_id=k.value->>'$[1]' AND p.platform_item_id=k.value->>'$[2]'`,
		string(encoded), account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	products := make(map[productKey]object)
	for rows.Next() {
		var id, raw string
		var key productKey
		if err := rows.Scan(&id, &key.platform, &key.shop, &key.id, &raw); err != nil {
			return nil, err
		}
		var p object
		if err := decode([]byte(raw), &p); err != nil {
			return nil, err
		}
		p["id"] = id
		products[key] = p
	}
	return products, rows.Err()
}

func orderPageTranslations(db rowsQuerier, account string, entries []OrderListEntry) (map[string]object, error) {
	ids := make([]string, len(entries))
	for i, entry := range entries {
		ids[i] = entry.PackageID
	}
	encoded, _ := json.Marshal(ids)
	rows, err := db.Query(`
	 SELECT t.package_id,t.item_id,t.payload
	 FROM json_each(?) k CROSS JOIN translations t ON t.account_id=? AND t.package_id=k.value`, string(encoded), account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	translations := make(map[string]object)
	for rows.Next() {
		var packageID, itemID, raw string
		if err := rows.Scan(&packageID, &itemID, &raw); err != nil {
			return nil, err
		}
		var t object
		if err := decode([]byte(raw), &t); err != nil {
			return nil, err
		}
		translations[packageID+"/"+itemID] = t
	}
	return translations, rows.Err()
}
