package server

import "net/http"

func (c *procurementCache) stream(auth *authentication) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := procurementRequestKey(r)
		if !checkWorkspaceShop(w, r, auth.db, key.account) {
			return
		}
		updates, unsubscribe, err := c.subscribe(key)
		if err != nil {
			send(w, 500, map[string]string{"error": "采购汇总读取失败"})
			return
		}
		defer unsubscribe()
		serveAccountStream(w, r, auth, updates, func(summary map[string]any, write func(any) error) error {
			return write(map[string]any{"type": "procurement_snapshot", "account": key.account, "shop": key.shop, "gifts": key.gifts, "summary": summary})
		})
	}
}
