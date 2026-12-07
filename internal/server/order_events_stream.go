package server

import (
	"database/sql"
	"net/http"
	"strconv"
	"sync"
	"time"

	"order_processor/internal/store"
)

type orderEventNotifications struct {
	mu                                sync.Mutex
	subscribers                       map[chan struct{}]string
	orderData                         map[string]string
	salesData                         map[string]string
	lastRevision                      int64
	settlements                       *settlementJobs
	shopData, shopCosts               uint64
	settlementLedger, settlementStats uint64
}

func (n *orderEventNotifications) revisions(account string) (string, string, uint64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.orderData[account], n.salesData[account], n.shopData
}

func (n *orderEventNotifications) shopRevision() uint64 {
	_, _, revision := n.revisions("")
	return revision
}

func (n *orderEventNotifications) publishShopData() {
	n.publishChanges("", store.ShopMetadataChanged)
}

// Publish only after the writer's transaction commits. The same connection carries
// order-list, GMV and shop metadata versions, each with its own consumers.
func (n *orderEventNotifications) publishChanges(account string, changes store.OrderChanges) {
	if n == nil || changes&(store.OrderViewsChanged|store.SalesChanged|store.ShopMetadataChanged) == 0 {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if changes&(store.OrderViewsChanged|store.SalesChanged) != 0 {
		n.lastRevision = max(n.lastRevision+1, time.Now().UnixNano())
		revision := strconv.FormatInt(n.lastRevision, 10)
		if changes&store.OrderViewsChanged != 0 {
			if n.orderData == nil {
				n.orderData = make(map[string]string)
			}
			n.orderData[account] = revision
		}
		if changes&store.SalesChanged != 0 {
			if n.salesData == nil {
				n.salesData = make(map[string]string)
			}
			n.settlementStats++
			n.salesData[account] = revision
			n.salesData[""] = revision // Workspace GMV notifications cover every account.
		}
	}
	if changes&store.ShopMetadataChanged != 0 {
		n.shopData++
		n.settlementStats++
		n.wake("")
	} else {
		n.wake(account)
	}
}

func (n *orderEventNotifications) wake(account string) {
	for wake, subscribed := range n.subscribers {
		if account == "" || subscribed == "" || account == subscribed {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}
}

// Subscribers receive an initial wake and can coalesce subsequent updates.
func (n *orderEventNotifications) subscribe(account string) (<-chan struct{}, func()) {
	wake := make(chan struct{}, 1)
	n.mu.Lock()
	if n.subscribers == nil {
		n.subscribers = make(map[chan struct{}]string)
	}
	n.subscribers[wake] = account
	wake <- struct{}{}
	n.mu.Unlock()
	return wake, func() {
		n.mu.Lock()
		delete(n.subscribers, wake)
		n.mu.Unlock()
	}
}

func (n *orderEventNotifications) publishShopCosts() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.shopCosts++
	n.wake("")
}

func (n *orderEventNotifications) stream(db *sql.DB, auth *authentication) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		after, err := orderEventCursor(r)
		if err != nil {
			send(w, 400, map[string]string{"error": err.Error()})
			return
		}
		account := r.PathValue("id")
		revisionsOnly := r.URL.Query().Get("revisionsOnly") == "1"
		wake, unsubscribe := n.subscribe(account)
		defer unsubscribe()
		first := true
		var previousOrder, previousSales, previousSettlement string
		var previousShops uint64
		var previousStats string
		serveAccountStream(w, r, auth, wake, func(_ struct{}, write func(any) error) error {
			order, sales, shops := n.revisions(account)
			var settlementRevision, stats string
			var ledger uint64
			canReadSettlements := currentUser(r).has("settlements")
			if canReadSettlements {
				n.mu.Lock()
				stats = strconv.FormatUint(n.settlementStats, 10)
				ledger = n.settlementLedger
				n.mu.Unlock()
			}
			if user := currentUser(r); user.has("settlement-import") {
				settlementRevision = n.settlements.revision(user.ID)
			}
			changed := first || order != previousOrder || sales != previousSales || shops != previousShops || settlementRevision != previousSettlement || stats != previousStats
			for {
				events := []store.OrderEvent{}
				var cursor int64
				if !revisionsOnly {
					var err error
					events, cursor, err = store.OrderEventsForUser(db, account, shopScopeUser(r), after)
					if err != nil {
						return err
					}
				}
				if !changed && len(events) == 0 && (revisionsOnly || after != nil && *after == cursor) {
					return nil
				}
				frame := map[string]any{"cursor": cursor, "events": events, "orderDataRevision": order, "salesRevision": sales, "shopRevision": shops, "settlementRevision": settlementRevision, "settlementStatsRevision": stats}
				if canReadSettlements {
					frame["settlementLedgerRevision"] = ledger
				}
				if err := write(frame); err != nil {
					return err
				}
				first, changed = false, false
				previousOrder, previousSales, previousShops, previousSettlement, previousStats = order, sales, shops, settlementRevision, stats
				after = &cursor
				if len(events) == 0 {
					return nil
				}
			}
		})
	}
}
