package configstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	"gorm.io/gorm"
)

func randomSyncDeviceID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("dev-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return hex.EncodeToString(b[:4]) + "-" + hex.EncodeToString(b[4:6]) + "-" +
		hex.EncodeToString(b[6:8]) + "-" + hex.EncodeToString(b[8:10]) + "-" + hex.EncodeToString(b[10:])
}

func defaultSyncDeviceName() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "graywolf-device"
	}
	if len(host) > 64 {
		host = host[:64]
	}
	return host
}

// GetSyncConfig returns the singleton sync configuration, seeding a stable
// local DeviceID and DeviceName on first access.
func (s *Store) GetSyncConfig(ctx context.Context) (*SyncConfig, error) {
	var c SyncConfig
	err := s.db.WithContext(ctx).First(&c, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c = SyncConfig{
			ID:         1,
			DeviceID:   randomSyncDeviceID(),
			DeviceName: defaultSyncDeviceName(),
		}
		if err := s.db.WithContext(ctx).Create(&c).Error; err != nil {
			return nil, err
		}
		return &c, nil
	}
	if err != nil {
		return nil, err
	}
	if c.DeviceID == "" {
		c.DeviceID = randomSyncDeviceID()
		_ = s.db.WithContext(ctx).Model(&SyncConfig{}).Where("id = 1").Update("device_id", c.DeviceID).Error
	}
	if c.DeviceName == "" {
		c.DeviceName = defaultSyncDeviceName()
		_ = s.db.WithContext(ctx).Model(&SyncConfig{}).Where("id = 1").Update("device_name", c.DeviceName).Error
	}
	return &c, nil
}

// UpsertSyncConfig saves editable SyncConfig fields on row id=1.
func (s *Store) UpsertSyncConfig(ctx context.Context, cfg *SyncConfig) error {
	if _, err := s.GetSyncConfig(ctx); err != nil {
		return err
	}
	updates := map[string]any{
		"enabled":     cfg.Enabled,
		"relay_url":   cfg.RelayURL,
		"auth_token":  cfg.AuthToken,
		"passphrase":  cfg.Passphrase,
		"device_name": cfg.DeviceName,
	}
	return s.db.WithContext(ctx).Model(&SyncConfig{}).Where("id = 1").UpdateColumns(updates).Error
}

// UpdateSyncState persists incremental sync progress and error status after a
// sync pass without touching credentials.
func (s *Store) UpdateSyncState(
	ctx context.Context,
	lastPulledSeq int64,
	lastPushAt, lastSyncAt, settingsUpdatedAt *time.Time,
	lastSettingsHash, lastErr string,
) error {
	if _, err := s.GetSyncConfig(ctx); err != nil {
		return err
	}
	if len(lastErr) > 256 {
		lastErr = lastErr[:256]
	}
	updates := map[string]any{
		"last_pulled_seq":    lastPulledSeq,
		"last_push_at":       lastPushAt,
		"last_sync_at":       lastSyncAt,
		"settings_updated_at": settingsUpdatedAt,
		"last_settings_hash": lastSettingsHash,
		"last_error":         lastErr,
	}
	return s.db.WithContext(ctx).Model(&SyncConfig{}).Where("id = 1").UpdateColumns(updates).Error
}
