package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const collectPresenceRoute = "GET /api/workspace/collect-box/offers/{offerId}/ws"
const collectClickRoute = "POST /api/workspace/collect-box/offers/{offerId}/clicks"
const collectPresenceProtocol = "collect-box-v1"

var collectPresenceOffer = regexp.MustCompile(`^[0-9]{1,32}$`)
var collectPresenceToken = regexp.MustCompile(`^[A-Z2-7]{26,128}$`)
var collectClickID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// Browser WebSockets cannot set Authorization. Only this route accepts the
// existing plugin token in the offered protocols, and never echoes the token.
func collectPresenceAuthorization(r *http.Request) bool {
	parts := strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) != collectPresenceProtocol {
		return false
	}
	token := strings.TrimSpace(parts[1])
	if !collectPresenceToken.MatchString(token) {
		return false
	}
	r.Header.Set("Authorization", "Bearer "+token)
	return true
}

type collectViewer struct {
	userID  int64
	changed chan struct{}
}

type collectOfferSummary struct {
	Count   int                  `json:"count"`
	Viewers int                  `json:"viewers"`
	Latest  []collectOfferRecord `json:"latest"`
	Clicks  []collectOfferClick  `json:"clicks"`
}

type collectOfferClick struct {
	Employee string    `json:"employee"`
	At       time.Time `json:"at"`
	Mine     bool      `json:"mine"`
}

type collectOfferRecord struct {
	Account        string `json:"account"`
	Owner          string `json:"owner"`
	CreatedAt      string `json:"createdAt"`
	PublishedShops string `json:"publishedShops"`
}

func collectOfferHistory(ctx context.Context, db *sql.DB, offer string) (collectOfferSummary, error) {
	summary := collectOfferSummary{Latest: []collectOfferRecord{}}
	rows, err := db.QueryContext(ctx, `SELECT a.name,c.owner,c.created_at,c.published_shops,COUNT(*) OVER ()
	 FROM collect_box_items c JOIN accounts a ON a.id=c.account_id
	 WHERE c.source='1688' AND c.source_id=? ORDER BY c.created_at DESC,c.item_id DESC,c.account_id DESC LIMIT 5`, offer)
	if err != nil {
		return summary, err
	}
	defer rows.Close()
	for rows.Next() {
		var record collectOfferRecord
		if err := rows.Scan(&record.Account, &record.Owner, &record.CreatedAt, &record.PublishedShops, &summary.Count); err != nil {
			return summary, err
		}
		summary.Latest = append(summary.Latest, record)
	}
	return summary, rows.Err()
}

func registerCollectPresence(mux *http.ServeMux, auth *authentication) {
	if _, err := auth.db.Exec(`
 CREATE TABLE IF NOT EXISTS collect_offer_clicks (
  id TEXT PRIMARY KEY, offer_id TEXT NOT NULL, user_id INTEGER NOT NULL, clicked_at INTEGER NOT NULL
 );
 CREATE INDEX IF NOT EXISTS collect_offer_clicks_offer ON collect_offer_clicks(offer_id, clicked_at DESC);
 `); err != nil {
		log.Printf("初始化采集点击记录失败: %v", err)
		return
	}
	var mu sync.Mutex
	offers := make(map[string]map[*collectViewer]bool)
	notify := func(offer string) {
		for viewer := range offers[offer] {
			select {
			case viewer.changed <- struct{}{}:
			default:
			}
		}
	}
	mux.HandleFunc(collectClickRoute, func(w http.ResponseWriter, r *http.Request) {
		offer := r.PathValue("offerId")
		var input struct{ ID string }
		if !collectPresenceOffer.MatchString(offer) ||
			json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&input) != nil ||
			!collectClickID.MatchString(input.ID) {
			send(w, http.StatusBadRequest, map[string]string{"error": "采集点击记录无效"})
			return
		}
		user := currentUser(r)
		_, err := auth.db.ExecContext(r.Context(), `INSERT INTO collect_offer_clicks(id,offer_id,user_id,clicked_at)
		 VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING`, input.ID, offer, user.ID, time.Now().UnixMilli())
		if err != nil {
			send(w, 500, map[string]string{"error": "无法保存采集点击"})
			return
		}
		mu.Lock()
		notify(offer)
		mu.Unlock()
		send(w, http.StatusOK, map[string]bool{"saved": true})
	})
	mux.HandleFunc(collectPresenceRoute, func(w http.ResponseWriter, r *http.Request) {
		offer := r.PathValue("offerId")
		if !collectPresenceOffer.MatchString(offer) {
			send(w, http.StatusBadRequest, map[string]string{"error": "无效的货源商品 ID"})
			return
		}
		user := currentUser(r)
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			OriginPatterns: []string{"localhost:5173", "127.0.0.1:5173"},
			Subprotocols:   []string{collectPresenceProtocol},
		})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := conn.CloseRead(r.Context())
		viewer := &collectViewer{userID: user.ID, changed: make(chan struct{}, 1)}
		mu.Lock()
		if offers[offer] == nil {
			offers[offer] = make(map[*collectViewer]bool)
		}
		offers[offer][viewer] = true
		notify(offer)
		mu.Unlock()
		defer func() {
			mu.Lock()
			delete(offers[offer], viewer)
			if len(offers[offer]) == 0 {
				delete(offers, offer)
			} else {
				notify(offer)
			}
			mu.Unlock()
		}()
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-viewer.changed:
			case <-ticker.C:
			}
			user, ok := auth.user(r.WithContext(ctx))
			if !ok {
				return
			}
			summary, err := collectOfferHistory(ctx, auth.db, offer)
			if err != nil {
				return
			}
			summary.Clicks, err = collectOfferClicks(ctx, auth.db, offer, user.ID)
			if err != nil {
				return
			}
			active := make(map[int64]bool)
			mu.Lock()
			for peer := range offers[offer] {
				if peer.userID != viewer.userID {
					active[peer.userID] = true
				}
			}
			mu.Unlock()
			summary.Viewers = len(active)
			writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err = wsjson.Write(writeCtx, conn, summary)
			if err == nil {
				err = conn.Ping(writeCtx)
			}
			cancel()
			if err != nil {
				return
			}
		}
	})
}

// The click identifies the workbench employee, which may differ from the
// Miaoshou account selected in the third-party extension.
func collectOfferClicks(ctx context.Context, db *sql.DB, offer string, viewer int64) ([]collectOfferClick, error) {
	clicks := []collectOfferClick{}
	rows, err := db.QueryContext(ctx, `SELECT u.username, c.clicked_at, c.user_id=?
	 FROM collect_offer_clicks c JOIN app_users u ON u.id=c.user_id
	 WHERE c.offer_id=? ORDER BY c.clicked_at DESC, c.id DESC LIMIT 5`, viewer, offer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var click collectOfferClick
		var at int64
		if err := rows.Scan(&click.Employee, &at, &click.Mine); err != nil {
			return nil, err
		}
		click.At = time.UnixMilli(at).UTC()
		clicks = append(clicks, click)
	}
	return clicks, rows.Err()
}
