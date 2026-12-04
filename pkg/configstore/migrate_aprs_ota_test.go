package configstore

import "testing"

func TestMigrateAprsOtaTables(t *testing.T) {
	s := newTestStore(t)
	tables := []string{
		"aprs_ota_config",
		"aprs_ota_state",
		"aprs_ota_qsos",
		"aprs_ota_awards",
		"aprs_ota_feed",
	}
	for _, tbl := range tables {
		var n int
		row := s.DB().Raw("SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", tbl).Row()
		if err := row.Scan(&n); err != nil {
			t.Fatalf("scan %s: %v", tbl, err)
		}
		if n != 1 {
			t.Fatalf("table %s missing", tbl)
		}
	}

	var userVer int
	if err := s.DB().Raw("PRAGMA user_version").Scan(&userVer).Error; err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if userVer < 31 {
		t.Fatalf("user_version = %d, want >= 31", userVer)
	}

	// Idempotent re-run must succeed cleanly.
	if err := migrateAprsOtaTables(s.DB()); err != nil {
		t.Fatalf("re-run migrateAprsOtaTables: %v", err)
	}
}
