package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
)

const ProcurementPermission = "procurement"

func SaveRole(ctx context.Context, db *sql.DB, id int64, name string, permissions []string) (int64, error) {
	raw, err := json.Marshal(permissions)
	if err != nil {
		return 0, err
	}
	if id == 0 {
		err = db.QueryRowContext(ctx, "INSERT INTO app_roles(name,permissions) VALUES(?,?) RETURNING id", name, string(raw)).Scan(&id)
		return id, err
	}

	// Keep role revocation ordered with lease acquisition and lease-protected writes.
	purchases := purchasesFor(db)
	purchases.Lock()
	defer purchases.Unlock()
	var revoked map[int64]bool
	if len(purchases.leases) != 0 && !slices.Contains(permissions, ProcurementPermission) {
		rows, err := db.QueryContext(ctx, "SELECT id FROM app_users WHERE role_id=? AND is_admin=0", id)
		if err != nil {
			return 0, err
		}
		revoked = make(map[int64]bool)
		for rows.Next() {
			var user int64
			if err = rows.Scan(&user); err != nil {
				rows.Close()
				return 0, err
			}
			revoked[user] = true
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return 0, err
		}
	}
	err = db.QueryRowContext(ctx, "UPDATE app_roles SET name=?,permissions=? WHERE id=? RETURNING id", name, string(raw), id).Scan(&id)
	if err != nil {
		return 0, err
	}
	for key, lease := range purchases.leases {
		if revoked[lease.UserID] {
			delete(purchases.leases, key)
		}
	}
	return id, nil
}
