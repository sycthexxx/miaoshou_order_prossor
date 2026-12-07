package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"order_processor/internal/store"
)

type verifiedOrderImport struct {
	started string
	state   string
}

// The worker owns collection; only SQLite can confirm a particular job's pages
// and complete purchase scopes have committed. Older workers omit this check.
func (g *browserGateway) orderImportState(ctx context.Context, account, key, started string) string {
	if _, err := time.Parse(time.RFC3339Nano, started); err != nil {
		return "unknown"
	}
	if previous, ok := g.importedJobs.Load(account); ok {
		job := previous.(verifiedOrderImport)
		if job.started == started {
			return job.state
		}
	}
	raw, err := os.ReadFile(filepath.Join(g.dataDir, "runtime", key, "sync.json"))
	if errors.Is(err, os.ErrNotExist) {
		return "pending"
	}
	var job struct {
		StartedAt string                 `json:"startedAt"`
		State     string                 `json:"state"`
		Proof     store.OrderImportProof `json:"orderImport"`
	}
	if err != nil || json.Unmarshal(raw, &job) != nil {
		return "unknown"
	}
	if job.StartedAt != started || job.State != "completed" {
		return "pending"
	}
	if len(job.Proof.Files) == 0 || job.Proof.Scopes == nil {
		return "unknown"
	}
	for scope, at := range job.Proof.Scopes {
		if _, err := time.Parse(time.RFC3339Nano, at); err != nil || (scope != "waitPurchase" && scope != "hasPurchase") {
			return "unknown"
		}
	}
	committed, err := store.OrderImportCommitted(ctx, g.db, account, job.Proof)
	if err != nil {
		return "unknown"
	}
	if !committed {
		return "pending"
	}
	state := "imported"
	if len(job.Proof.Scopes) != 2 {
		state = "partial"
	}
	g.importedJobs.Store(account, verifiedOrderImport{started, state})
	return state
}
