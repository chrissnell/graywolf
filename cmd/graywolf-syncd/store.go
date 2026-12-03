package main

import (
	"database/sql"
	"errors"
	"sync"
	"time"

	_ "github.com/glebarez/go-sqlite"
)

const (
	kindMessages  = "messages"
	kindBulletins = "bulletins"
	kindRxHistory = "rx_history"
	kindSettings  = "settings"

	rxHistoryMaxAge = 25 * time.Hour
	settingsKeepN   = 5
)

var errQuotaExceeded = errors.New("vault storage quota exceeded")

func isAllowedKind(k string) bool {
	switch k {
	case kindMessages, kindBulletins, kindRxHistory, kindSettings:
		return true
	default:
		return false
	}
}

type blobRecord struct {
	Seq       int64
	VaultID   string
	DeviceID  string
	Kind      string
	CreatedAt int64
	SizeBytes int64
	Payload   []byte
}

type vaultStats struct {
	LatestSeq int64
	BlobCount int64
	UsedBytes int64
}

type blobStore struct {
	mu            sync.Mutex
	db            *sql.DB
	maxVaultBytes int64
	maxBlobBytes  int64
}

func openStore(path string, maxVaultBytes, maxBlobBytes int64) (*blobStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA synchronous=NORMAL",
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS blobs (
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			vault_id TEXT NOT NULL,
			device_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			size_bytes INTEGER NOT NULL,
			payload BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_blobs_vault_seq ON blobs(vault_id, seq)`,
		`CREATE INDEX IF NOT EXISTS idx_blobs_vault_kind_time ON blobs(vault_id, kind, created_at)`,
	} {
		if _, err := db.Exec(ddl); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return &blobStore{
		db:            db,
		maxVaultBytes: maxVaultBytes,
		maxBlobBytes:  maxBlobBytes,
	}, nil
}

func (s *blobStore) close() error {
	return s.db.Close()
}

func (s *blobStore) putBlob(vaultID, deviceID, kind string, payload []byte, now time.Time) (int64, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if int64(len(payload)) > s.maxBlobBytes {
		return 0, 0, errQuotaExceeded
	}
	if _, err := s.pruneVaultLocked(vaultID, now); err != nil {
		return 0, 0, err
	}

	needBytes := int64(len(payload))
	used, err := s.vaultUsedBytesLocked(vaultID)
	if err != nil {
		return 0, 0, err
	}
	if s.maxVaultBytes > 0 && used+needBytes > s.maxVaultBytes {
		if err := s.evictOldestRxLocked(vaultID, used+needBytes-s.maxVaultBytes); err != nil {
			return 0, 0, err
		}
		used, err = s.vaultUsedBytesLocked(vaultID)
		if err != nil {
			return 0, 0, err
		}
		if used+needBytes > s.maxVaultBytes {
			return 0, 0, errQuotaExceeded
		}
	}

	ts := now.UTC().Unix()
	res, err := s.db.Exec(
		`INSERT INTO blobs(vault_id, device_id, kind, created_at, size_bytes, payload) VALUES (?, ?, ?, ?, ?, ?)`,
		vaultID, deviceID, kind, ts, needBytes, payload,
	)
	if err != nil {
		return 0, 0, err
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return 0, 0, err
	}
	if kind == kindSettings {
		_, _ = s.pruneSettingsLocked(vaultID)
	}
	return seq, ts, nil
}

func (s *blobStore) listBlobs(vaultID string, afterSeq int64, excludeDevice string, limit int) ([]blobRecord, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var latest int64
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM blobs WHERE vault_id = ?`, vaultID).Scan(&latest); err != nil {
		return nil, 0, err
	}

	var rows *sql.Rows
	var err error
	if excludeDevice != "" {
		rows, err = s.db.Query(
			`SELECT seq, vault_id, device_id, kind, created_at, size_bytes, payload
			 FROM blobs
			 WHERE vault_id = ? AND seq > ? AND device_id != ?
			 ORDER BY seq ASC
			 LIMIT ?`,
			vaultID, afterSeq, excludeDevice, limit,
		)
	} else {
		rows, err = s.db.Query(
			`SELECT seq, vault_id, device_id, kind, created_at, size_bytes, payload
			 FROM blobs
			 WHERE vault_id = ? AND seq > ?
			 ORDER BY seq ASC
			 LIMIT ?`,
			vaultID, afterSeq, limit,
		)
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []blobRecord
	for rows.Next() {
		var r blobRecord
		if err := rows.Scan(&r.Seq, &r.VaultID, &r.DeviceID, &r.Kind, &r.CreatedAt, &r.SizeBytes, &r.Payload); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, latest, rows.Err()
}

func (s *blobStore) vaultStats(vaultID string) (vaultStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var st vaultStats
	err := s.db.QueryRow(
		`SELECT COALESCE(MAX(seq), 0), COUNT(*), COALESCE(SUM(size_bytes), 0) FROM blobs WHERE vault_id = ?`,
		vaultID,
	).Scan(&st.LatestSeq, &st.BlobCount, &st.UsedBytes)
	return st, err
}

func (s *blobStore) pruneGlobal(now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := now.Add(-rxHistoryMaxAge).Unix()
	res, err := s.db.Exec(`DELETE FROM blobs WHERE kind = ? AND created_at < ?`, kindRxHistory, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *blobStore) pruneVaultLocked(vaultID string, now time.Time) (int64, error) {
	cutoff := now.Add(-rxHistoryMaxAge).Unix()
	res, err := s.db.Exec(`DELETE FROM blobs WHERE vault_id = ? AND kind = ? AND created_at < ?`, vaultID, kindRxHistory, cutoff)
	if err != nil {
		return 0, err
	}
	n1, _ := res.RowsAffected()
	n2, err := s.pruneSettingsLocked(vaultID)
	if err != nil {
		return n1, err
	}
	return n1 + n2, nil
}

func (s *blobStore) pruneSettingsLocked(vaultID string) (int64, error) {
	res, err := s.db.Exec(
		`DELETE FROM blobs
		 WHERE vault_id = ? AND kind = ? AND seq NOT IN (
		   SELECT seq FROM blobs WHERE vault_id = ? AND kind = ? ORDER BY seq DESC LIMIT ?
		 )`,
		vaultID, kindSettings, vaultID, kindSettings, settingsKeepN,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *blobStore) vaultUsedBytesLocked(vaultID string) (int64, error) {
	var used int64
	err := s.db.QueryRow(`SELECT COALESCE(SUM(size_bytes), 0) FROM blobs WHERE vault_id = ?`, vaultID).Scan(&used)
	return used, err
}

func (s *blobStore) evictOldestRxLocked(vaultID string, bytesToFree int64) error {
	rows, err := s.db.Query(
		`SELECT seq, size_bytes FROM blobs WHERE vault_id = ? AND kind = ? ORDER BY seq ASC`,
		vaultID, kindRxHistory,
	)
	if err != nil {
		return err
	}
	defer rows.Close()

	var toDelete []int64
	var freed int64
	for rows.Next() && freed < bytesToFree {
		var seq, sz int64
		if err := rows.Scan(&seq, &sz); err != nil {
			return err
		}
		toDelete = append(toDelete, seq)
		freed += sz
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, seq := range toDelete {
		if _, err := s.db.Exec(`DELETE FROM blobs WHERE seq = ?`, seq); err != nil {
			return err
		}
	}
	return nil
}
