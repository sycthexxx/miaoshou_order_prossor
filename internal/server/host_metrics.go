package server

import (
	"context"
	"net/http"
	"order_processor/internal/hoststats"
	"sync"
	"time"
)

func registerHostMetrics(ctx context.Context, mux *http.ServeMux, auth *authentication) {
	var mu sync.Mutex
	var latest *hoststats.Snapshot
	subscribers := make(map[chan struct{}]struct{})
	if ctx != nil {
		go func() {
			var sampler hoststats.Sampler
			ticker := time.NewTicker(3 * time.Second)
			defer ticker.Stop()
			for {
				snapshot := sampler.Sample()
				mu.Lock()
				latest = snapshot
				for wake := range subscribers {
					select {
					case wake <- struct{}{}:
					default:
					}
				}
				mu.Unlock()
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	mux.HandleFunc("GET /api/workspace/host-metrics/ws", func(w http.ResponseWriter, r *http.Request) {
		wake := make(chan struct{}, 1)
		mu.Lock()
		subscribers[wake] = struct{}{}
		wake <- struct{}{}
		mu.Unlock()
		defer func() {
			mu.Lock()
			delete(subscribers, wake)
			mu.Unlock()
		}()
		serveStream(w, r, func() bool {
			user, ok := auth.user(r)
			return ok && user.has("host-metrics")
		}, wake, func(_ struct{}, write func(any) error) error {
			mu.Lock()
			snapshot := latest
			mu.Unlock()
			return write(snapshot)
		})
	})
}
