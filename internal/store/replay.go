package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"order_processor/internal/domain/orders"
	"os"
	"path/filepath"
	"strings"
)

// OrderChanges identifies the views affected by a successful commit.
type OrderChanges uint8

const (
	OrderViewsChanged OrderChanges = 1 << iota
	ProcurementChanged
	SalesChanged
	ShopMetadataChanged
)

const archiveParserVersion = 6

// ReplayArchives handles persistence and idempotency. The supplied adapter owns
// the external response format; the store never knows provider URLs or signatures.
func ReplayArchives(db *sql.DB, dir string, decoder orders.ArchiveDecoder) (int, error) {
	return ReplayArchivesWithOrderUpdates(db, dir, decoder, nil)
}

func ReplayArchivesWithOrderUpdates(db *sql.DB, dir string, decoder orders.ArchiveDecoder, updated func(string, OrderChanges)) (int, error) {
	return replayArchives(db, dir, decoder, updated, nil, nil)
}

type archiveFileStamp struct {
	info   os.FileInfo
	failed bool
}

func (s archiveFileStamp) matches(info os.FileInfo) bool {
	return info != nil && os.SameFile(s.info, info) && s.info.Size() == info.Size() && s.info.ModTime().Equal(info.ModTime())
}

// ArchivePoller remembers only unchanged decoder rejections between sequential
// polls. It keeps no response bodies or database failures.
type ArchivePoller struct {
	files map[string]archiveFileStamp
}

func (p *ArchivePoller) Replay(db *sql.DB, dir string, decoder orders.ArchiveDecoder, updated func(string, OrderChanges)) (int, error) {
	previous := p.files
	p.files = make(map[string]archiveFileStamp)
	return replayArchives(db, dir, decoder, updated, previous, p.files)
}

func replayArchives(db *sql.DB, dir string, decoder orders.ArchiveDecoder, updated func(string, OrderChanges), previous, keep map[string]archiveFileStamp) (int, error) {
	accounts, err := Accounts(db)
	if err != nil {
		return 0, err
	}
	var failures []error
	count := 0
	for _, account := range accounts {
		n, changes, err := replayAccount(db, dir, account, decoder, previous, keep)
		count += n
		if changes != 0 && updated != nil {
			updated(account.ID, changes)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("账户 %s：%w", account.ID, err))
		}
	}
	return count, errors.Join(failures...)
}

func importedVersions(db *sql.DB, account string) (map[string]int, error) {
	rows, err := db.Query("SELECT file,parser_version FROM imported_archives WHERE account_id=?", account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := make(map[string]int)
	for rows.Next() {
		var name string
		var version int
		if err := rows.Scan(&name, &version); err != nil {
			return nil, err
		}
		versions[name] = version
	}
	return versions, rows.Err()
}

func replayAccount(db *sql.DB, dir string, account Account, decoder orders.ArchiveDecoder, previous, keep map[string]archiveFileStamp) (int, OrderChanges, error) {
	versions, err := importedVersions(db, account.ID)
	if err != nil {
		return 0, 0, err
	}
	count := 0
	var changes OrderChanges
	var failures []error
	failed := 0
	for _, folder := range []string{"raw", "snapshots"} {
		directory := filepath.Join(dir, folder, account.StorageKey)
		entries, err := os.ReadDir(directory)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			failed++
			if keep == nil {
				failures = append(failures, err)
			}
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".json") || (folder == "raw" && versions[name] >= archiveParserVersion) {
				continue
			}
			path := filepath.Join(directory, name)
			var info os.FileInfo
			if keep != nil {
				// Stat before reading so an atomic replacement during decoding is
				// picked up next time, even with the same length and mtime.
				info, _ = os.Stat(path)
				if old, ok := previous[path]; ok && old.matches(info) {
					keep[path] = old
					if old.failed {
						failed++
					}
					continue
				}
			}
			raw, err := os.ReadFile(path)
			var committed OrderChanges
			if err == nil {
				var n int
				var remember bool
				n, committed, remember, err = replayFile(db, dir, account, decoder, versions, folder, name, raw)
				count += n
				if remember && info != nil {
					keep[path] = archiveFileStamp{info: info, failed: err != nil}
				}
			}
			if err != nil {
				failed++
				if keep == nil {
					failures = append(failures, fmt.Errorf("%s/%s: %w", folder, name, err))
				}
				continue
			}
			changes |= committed
		}
	}
	if keep != nil && failed > 0 {
		return count, changes, fmt.Errorf("%d 项归档未能读取或入库", failed)
	}
	return count, changes, errors.Join(failures...)
}

func replayFile(db *sql.DB, dir string, account Account, decoder orders.ArchiveDecoder, versions map[string]int, folder, name string, raw []byte) (count int, changes OrderChanges, remember bool, err error) {
	if folder == "snapshots" {
		var header struct {
			Scope      string `json:"scope"`
			CapturedAt string `json:"capturedAt"`
		}
		if err := json.Unmarshal(raw, &header); err != nil {
			return 0, 0, true, err
		}
		// Even an unchanged manifest can become valid when a referenced page
		// is repaired or an earlier database write succeeds.
		changes, err = replayScope(db, dir, account, decoder, versions, raw, header.Scope, header.CapturedAt)
		return 0, changes, false, err
	}
	archive, err := decoder.DecodeArchive(raw, account.StorageKey, name)
	if err != nil || archive == nil {
		return 0, 0, true, err
	}
	// Versions 4–6 add outbound fields. Other previously imported records need no rewrite.
	if versions[name] >= 3 && archive.Kind != orders.Outbound {
		if _, err = db.Exec("UPDATE imported_archives SET parser_version=? WHERE account_id=? AND file=?", archiveParserVersion, account.ID, name); err != nil {
			return 0, 0, false, err
		}
		versions[name] = archiveParserVersion
		return 0, 0, false, nil
	}
	changes, err = importArchive(db, account.ID, name, *archive)
	if err != nil {
		return 0, 0, false, err
	}
	versions[name] = archiveParserVersion
	return 1, changes, false, nil
}

func importArchive(db *sql.DB, account, file string, archive orders.Archive) (OrderChanges, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var changes OrderChanges
	at := archive.CapturedAt
	for _, record := range archive.Records {
		p, id := record.Fields, record.ID
		recordChanges := OrderViewsChanged | ProcurementChanged
		switch archive.Kind {
		case orders.Packages:
			recordChanges, err = saveOrderRecord(context.Background(), tx, account, at, file, archive.Source, record)
		case orders.Products:
			recordChanges, err = saveProduct(tx, account, at, file, p)
		case orders.Outbound:
			err = saveOutbound(tx, account, at, file, p)
		case orders.Translations:
			err = saveOrderTranslations(tx, account, id, at, objects(p["items"]))
		default:
			return 0, fmt.Errorf("unsupported record kind: %s", archive.Kind)
		}
		if err != nil {
			return 0, err
		}
		changes |= recordChanges
	}
	for _, scope := range archive.Scopes {
		changed, err := saveOrderScope(tx, account, scope.Name, scope.CapturedAt, scope.Files, scope.PackageIDs)
		if err != nil {
			return 0, err
		}
		if changed {
			changes |= OrderViewsChanged | ProcurementChanged
		}
	}
	_, err = tx.Exec("INSERT INTO imported_archives(account_id,file,parser_version) VALUES(?,?,?) ON CONFLICT(account_id,file) DO UPDATE SET parser_version=excluded.parser_version", account, file, archiveParserVersion)
	if err != nil {
		return 0, err
	}
	return changes, tx.Commit()
}

func saveOrderTranslations(tx *sql.Tx, account, packageID, at string, items []object) error {
	for _, item := range items {
		id := text(item["opOrderItemId"])
		if id == "" {
			return fmt.Errorf("missing item id")
		}
		raw, err := json.Marshal(item)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO translations(account_id,package_id,item_id,payload,captured_at) VALUES(?,?,?,?,?) ON CONFLICT(account_id,package_id,item_id) DO UPDATE SET payload=excluded.payload,captured_at=excluded.captured_at WHERE excluded.captured_at>=translations.captured_at`, account, packageID, id, string(raw), at)
		if err != nil {
			return err
		}
	}
	return nil
}
func replayScope(db *sql.DB, dir string, account Account, decoder orders.ArchiveDecoder, versions map[string]int, raw []byte, name, capturedAt string) (OrderChanges, error) {
	// Scope manifests are our own archive metadata. Skip already applied versions
	// before asking the adapter to read the underlying response bodies.
	var current string
	err := db.QueryRow("SELECT captured_at FROM order_scope_snapshots WHERE account_id=? AND scope=?", account.ID, name).Scan(&current)
	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}
	if current >= capturedAt {
		return 0, nil
	}
	scope, err := decoder.DecodeScope(raw, account.StorageKey, func(name string) ([]byte, error) {
		// One failed response can reference a package already present from an older run.
		if versions[name] < archiveParserVersion {
			return nil, fmt.Errorf("所需归档 %s 尚未成功入库", name)
		}
		return os.ReadFile(filepath.Join(dir, "raw", account.StorageKey, name))
	})
	if err != nil || scope == nil {
		return 0, err
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	ids, err := json.Marshal(scope.PackageIDs)
	if err != nil {
		return 0, err
	}
	var missing bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM json_each(?) member
        WHERE NOT EXISTS (SELECT 1 FROM packages WHERE account_id=? AND package_id=member.value))`, string(ids), account.ID).Scan(&missing)
	if err != nil {
		return 0, err
	}
	if missing {
		return 0, fmt.Errorf("范围 %s 缺少已入库的包裹", scope.Name)
	}
	changed, err := saveOrderScope(tx, account.ID, scope.Name, scope.CapturedAt, scope.Files, scope.PackageIDs)
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil || !changed {
		return 0, err
	}
	return OrderViewsChanged | ProcurementChanged, nil
}

type OrderImportProof struct {
	Files  []string          `json:"files"`
	Scopes map[string]string `json:"scopes"`
}

// OrderImportCommitted checks the job's specific archive pages and scope versions
// in one snapshot. A later complete scope supersedes an earlier one.
func OrderImportCommitted(ctx context.Context, db *sql.DB, account string, proof OrderImportProof) (bool, error) {
	raw, err := json.Marshal(proof)
	if err != nil {
		return false, err
	}
	var committed bool
	err = db.QueryRowContext(ctx, `SELECT
	 NOT EXISTS (SELECT 1 FROM json_each(?1,'$.files') f WHERE NOT EXISTS
	  (SELECT 1 FROM imported_archives a WHERE a.account_id=?2 AND a.file=f.value AND a.parser_version>=?3))
	 AND NOT EXISTS (SELECT 1 FROM json_each(?1,'$.scopes') s WHERE NOT EXISTS
	  (SELECT 1 FROM order_scope_snapshots o WHERE o.account_id=?2 AND o.scope=s.key AND julianday(o.captured_at)>=julianday(s.value)))`,
		string(raw), account, archiveParserVersion).Scan(&committed)
	return committed, err
}
