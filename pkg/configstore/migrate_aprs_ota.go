package configstore

import "gorm.io/gorm"

// migrateAprsOtaTables creates the APRS OTA (aprsota.org) feature tables
// (aprs_ota_config, aprs_ota_state, aprs_ota_qsos, aprs_ota_awards,
// aprs_ota_feed) using raw SQL. The matching Go models live in
// pkg/aprsota and are intentionally NOT added to AutoMigrate so this
// migration remains the single source of truth for their schema.
func migrateAprsOtaTables(tx *gorm.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS aprs_ota_config (
			id           INTEGER PRIMARY KEY CHECK (id = 1),
			api_token    TEXT    NOT NULL DEFAULT '',
			ota_user_id  TEXT    NOT NULL DEFAULT '',
			api_base_url TEXT    NOT NULL DEFAULT 'https://aprsota.org',
			default_via  TEXT    NOT NULL DEFAULT 'is_fallback',
			auto_beacon  INTEGER NOT NULL DEFAULT 1,
			beacon_id    INTEGER NOT NULL DEFAULT 0,
			updated_at   DATETIME NOT NULL DEFAULT (STRFTIME('%Y-%m-%d %H:%M:%f', 'NOW'))
		)`,
		`CREATE TABLE IF NOT EXISTS aprs_ota_state (
			id               INTEGER PRIMARY KEY CHECK (id = 1),
			hosting          INTEGER NOT NULL DEFAULT 0,
			host_started_at  DATETIME,
			host_until       DATETIME,
			host_description TEXT    NOT NULL DEFAULT '',
			chasing          TEXT    NOT NULL DEFAULT '',
			chasing_since    DATETIME,
			awaiting_beacon  TEXT    NOT NULL DEFAULT '',
			chasers_json     TEXT    NOT NULL DEFAULT '[]',
			worked_json      TEXT    NOT NULL DEFAULT '{}',
			op_end_json      TEXT    NOT NULL DEFAULT '{}',
			op_since_json    TEXT    NOT NULL DEFAULT '{}',
			last_seen_at     DATETIME,
			updated_at       DATETIME NOT NULL DEFAULT (STRFTIME('%Y-%m-%d %H:%M:%f', 'NOW'))
		)`,
		`CREATE TABLE IF NOT EXISTS aprs_ota_qsos (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			role        TEXT    NOT NULL,
			station     TEXT    NOT NULL,
			base_call   TEXT    NOT NULL,
			grid        TEXT    NOT NULL DEFAULT '',
			my_grid     TEXT    NOT NULL DEFAULT '',
			distance_km REAL,
			text        TEXT    NOT NULL DEFAULT '',
			worked_at   DATETIME NOT NULL,
			created_at  DATETIME NOT NULL DEFAULT (STRFTIME('%Y-%m-%d %H:%M:%f', 'NOW'))
		)`,
		`CREATE INDEX IF NOT EXISTS idx_aprs_ota_qsos_worked_at
			ON aprs_ota_qsos(worked_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_aprs_ota_qsos_role_call
			ON aprs_ota_qsos(role, base_call)`,
		`CREATE TABLE IF NOT EXISTS aprs_ota_awards (
			id        INTEGER PRIMARY KEY AUTOINCREMENT,
			name      TEXT     NOT NULL,
			earned_at DATETIME NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS aprs_ota_feed (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			kind       TEXT     NOT NULL,
			from_call  TEXT     NOT NULL DEFAULT '',
			text       TEXT     NOT NULL DEFAULT '',
			via        TEXT     NOT NULL DEFAULT '',
			msg_id     TEXT     NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_aprs_ota_feed_created_at
			ON aprs_ota_feed(created_at DESC, id DESC)`,
	}
	for _, stmt := range stmts {
		if err := tx.Exec(stmt).Error; err != nil {
			return err
		}
	}
	return nil
}
