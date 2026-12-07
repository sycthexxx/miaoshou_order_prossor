package store

import (
	"context"
	"errors"
)

type CostTarget struct {
	EmployeeID int64 `json:"employeeId"`
	AssignedShop
}

type CostEmployee struct {
	ID       int64        `json:"id"`
	Name     string       `json:"name"`
	AllShops bool         `json:"allShops"`
	Shops    []ShopOption `json:"shops"`
}

var ErrCostTargetNotAllowed = errors.New("此成本名称或当前授权范围不允许所选关联")

func ReadCostTargets(ctx context.Context, db shopQuerier, viewer int64) ([]CostEmployee, error) {
	catalog, err := ShopCatalogForUser(ctx, db, viewer)
	if err != nil {
		return nil, err
	}
	shops := make(map[AssignedShop]ShopOption, len(catalog))
	for _, shop := range catalog {
		shops[shop.AssignedShop] = shop
	}
	return costEmployees(ctx, db, shops)
}

func costEmployees(ctx context.Context, db shopQuerier, shops map[AssignedShop]ShopOption) ([]CostEmployee, error) {
	rows, err := db.QueryContext(ctx, `SELECT u.id,u.username,g.account_id,g.shop_id
	 FROM user_shops g JOIN app_users u ON u.id=g.user_id AND u.is_admin=0
	 JOIN accounts a ON a.id=g.account_id AND a.deleted=0
	 ORDER BY u.username,u.id,g.account_id,g.shop_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CostEmployee{}
	var current CostEmployee
	for rows.Next() {
		var employee CostEmployee
		var key AssignedShop
		if err := rows.Scan(&employee.ID, &employee.Name, &key.AccountID, &key.ShopID); err != nil {
			return nil, err
		}
		if employee.ID != current.ID {
			if len(current.Shops) > 0 {
				out = append(out, current)
			}
			current = employee
			current.AllShops = true
		}
		if shop, ok := shops[key]; ok {
			current.Shops = append(current.Shops, shop)
		} else {
			current.AllShops = false
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(current.Shops) > 0 {
		out = append(out, current)
	}
	return out, nil
}

func resolveCostTarget(ctx context.Context, db shopQuerier, target CostTarget, viewer int64) (string, string, error) {
	if target.EmployeeID == 0 && target.ShopID != "" {
		shops, err := ShopCatalogForUser(ctx, db, viewer)
		if err != nil {
			return "", "", err
		}
		for _, shop := range shops {
			if shop.AssignedShop == target.AssignedShop {
				return "", shopDisplayName(shop), nil
			}
		}
		return "", "", ErrCostTargetNotAllowed
	}
	employees, err := ReadCostTargets(ctx, db, viewer)
	if err != nil {
		return "", "", err
	}
	for _, employee := range employees {
		if employee.ID != target.EmployeeID {
			continue
		}
		if target.ShopID == "" && employee.AllShops {
			return employee.Name, "", nil
		}
		for _, shop := range employee.Shops {
			if shop.AssignedShop != target.AssignedShop {
				continue
			}
			return employee.Name, shopDisplayName(shop), nil
		}
	}
	return "", "", ErrCostTargetNotAllowed
}
