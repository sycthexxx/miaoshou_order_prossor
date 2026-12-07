package store

import (
	"order_processor/internal/domain/procurement"
)

func Procurement(db rowsQuerier, account string, gifts bool) (object, error) {
	return ProcurementForUser(db, account, 0, gifts)
}

func ProcurementForUser(db rowsQuerier, account string, userID int64, gifts bool) (object, error) {
	return ProcurementForShop(db, account, userID, "", gifts)
}

func ProcurementForShop(db rowsQuerier, account string, userID int64, shop string, gifts bool) (object, error) {
	var shops []string
	if shop != "" {
		shops = []string{shop}
	}
	list, e := FindOrders(db, account, userID, shops, "", SalesOrderFilter{}, "waitProcess", "waitPurchase")
	if e != nil {
		return nil, e
	}
	pending, e := loadOrderDetails(db, account, list.Entries)
	if e != nil {
		return nil, e
	}
	report := procurement.Summarize(pending, gifts)
	if e := attachSuppliers(db, account, report); e != nil {
		return nil, e
	}
	if e := attachSourceStatuses(db, account, report); e != nil {
		return nil, e
	}
	unassigned := 0
	for _, group := range objects(report["groups"]) {
		supplier, _ := group["supplier"].(object)
		status, _ := group["sourceStatus"].(SourceStatus)
		if text(group["reason"]) == "" && text(supplier["id"]) == "" && status.State != "invalid" {
			unassigned++
		}
	}
	report["unassignedSources"] = unassigned
	return report, nil
}
