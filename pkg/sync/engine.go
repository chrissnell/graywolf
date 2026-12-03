package sync

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	stdsync "sync"
	"sync/atomic"
	"time"

	"github.com/chrissnell/graywolf/pkg/configstore"
	"github.com/chrissnell/graywolf/pkg/stationcache"
)

const (
	defaultStartupDelay   = 5 * time.Second
	defaultTickInterval   = 2 * time.Minute
	defaultHTTPTimeout    = 30 * time.Second
	shutdownFlushWait     = 7 * time.Second
	recentFlushSkipWindow = 10 * time.Second
	maxInitialMessages    = 2000
	maxSyncStations       = 500
	maxSyncPosPerStn      = 30
)

type Engine struct {
	store        *configstore.Store
	stationCache *stationcache.PersistentCache
	logger       *slog.Logger
	client       *http.Client

	mu               stdsync.Mutex
	cachedPassphrase string
	cachedKey        []byte
	lastFlushAt      time.Time
	syncing          atomic.Bool
	reloadCh         chan struct{}
}

func NewEngine(store *configstore.Store, cache *stationcache.PersistentCache, logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{
		store:        store,
		stationCache: cache,
		logger:       logger,
		client:       &http.Client{Timeout: defaultHTTPTimeout},
		reloadCh:     make(chan struct{}, 1),
	}
}

func (e *Engine) IsSyncing() bool {
	return e.syncing.Load()
}

func (e *Engine) TriggerReload() {
	select {
	case e.reloadCh <- struct{}{}:
	default:
	}
}

func NormalizeRelayURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", errors.New("sync relay URL must include scheme and host")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	isLocalhost := host == "127.0.0.1" || host == "localhost" || host == "::1"
	if scheme != "https" && !(scheme == "http" && isLocalhost) {
		return "", errors.New("sync relay URL must use https://")
	}
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

func (e *Engine) TestConnection(ctx context.Context, relayURL, authToken string) (*HealthResponse, error) {
	base, err := NormalizeRelayURL(relayURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(authToken) == "" {
		return nil, errors.New("auth token is required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/health", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(authToken))
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, errors.New("relay rejected auth token (401 Unauthorized)")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("relay health check returned HTTP %d", resp.StatusCode)
	}
	var hr HealthResponse
	if err := json.NewDecoder(resp.Body).Decode(&hr); err != nil {
		return nil, err
	}
	return &hr, nil
}

func (e *Engine) Run(ctx context.Context) error {
	startup := time.NewTimer(defaultStartupDelay)
	defer startup.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-startup.C:
	}

	e.runIfEnabled(ctx)

	ticker := time.NewTicker(defaultTickInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			e.runIfEnabled(ctx)
		case <-e.reloadCh:
			e.runIfEnabled(ctx)
		}
	}
}

func (e *Engine) runIfEnabled(ctx context.Context) {
	cfg, err := e.store.GetSyncConfig(ctx)
	if err != nil || !cfg.Enabled {
		return
	}
	if _, err := e.SyncNow(ctx); err != nil {
		e.logger.Warn("background sync failed", "err", err)
	}
}

func (e *Engine) deriveKeyLocked(passphrase string) []byte {
	if passphrase == e.cachedPassphrase && len(e.cachedKey) == 32 {
		return e.cachedKey
	}
	key := DeriveKey(passphrase)
	e.cachedPassphrase = passphrase
	e.cachedKey = key
	return key
}

// FlushBeforeStop performs a bounded sync flush when the caller initiates an
// explicit stop sequence (for example, Android's pre-stop hook) before tearing
// down subsystems. Returns ran=false cleanly when sync is disabled.
func (e *Engine) FlushBeforeStop(ctx context.Context) (SyncSummary, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := e.store.GetSyncConfig(ctx)
	if err != nil {
		return SyncSummary{}, false, err
	}
	if !cfg.Enabled {
		return SyncSummary{}, false, nil
	}
	flushCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		flushCtx, cancel = context.WithTimeout(ctx, shutdownFlushWait)
		defer cancel()
	}
	e.logger.Info("sync: flushing changes before stop")
	sum, err := e.SyncNow(flushCtx)
	if err != nil {
		return sum, true, err
	}
	e.mu.Lock()
	e.lastFlushAt = time.Now()
	e.mu.Unlock()
	e.logger.Info("sync: pre-stop flush completed",
		"pushed_messages", sum.PushedMessages,
		"pushed_stations", sum.PushedStations,
		"pushed_settings", sum.PushedSettings,
		"merged_messages", sum.MergedMessages,
		"merged_stations", sum.MergedStations,
	)
	return sum, true, nil
}

// FlushOnShutdown runs a final bounded sync after active writers have stopped
// and before storage closes. Skips cleanly if sync is disabled or a pre-stop
// flush already completed within recentFlushSkipWindow.
func (e *Engine) FlushOnShutdown(ctx context.Context) (SyncSummary, bool, error) {
	e.mu.Lock()
	recentlyFlushed := !e.lastFlushAt.IsZero() && time.Since(e.lastFlushAt) < recentFlushSkipWindow
	e.mu.Unlock()
	if recentlyFlushed {
		e.logger.Info("sync: shutdown flush already completed")
		return SyncSummary{}, false, nil
	}

	var (
		flushCtx context.Context
		cancel   context.CancelFunc
	)
	if ctx != nil && ctx.Err() == nil {
		flushCtx, cancel = context.WithTimeout(ctx, shutdownFlushWait)
	} else {
		flushCtx, cancel = context.WithTimeout(context.Background(), 4*time.Second)
	}
	defer cancel()

	cfg, err := e.store.GetSyncConfig(flushCtx)
	if err != nil || !cfg.Enabled {
		return SyncSummary{}, false, nil
	}

	e.logger.Info("sync: flushing changes before shutdown")
	sum, err := e.SyncNow(flushCtx)
	if err != nil {
		return sum, true, err
	}
	e.mu.Lock()
	e.lastFlushAt = time.Now()
	e.mu.Unlock()
	e.logger.Info("sync: shutdown flush completed",
		"pushed_messages", sum.PushedMessages,
		"pushed_stations", sum.PushedStations,
		"pushed_settings", sum.PushedSettings,
		"merged_messages", sum.MergedMessages,
		"merged_stations", sum.MergedStations,
	)
	return sum, true, nil
}

// SyncNow pulls unseen encrypted blobs from the relay, merges them locally,
// and pushes any new local deltas.
func (e *Engine) SyncNow(ctx context.Context) (SyncSummary, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.syncing.Store(true)
	defer e.syncing.Store(false)

	var summary SyncSummary

	cfg, err := e.store.GetSyncConfig(ctx)
	if err != nil {
		return summary, err
	}
	baseURL, err := NormalizeRelayURL(cfg.RelayURL)
	if err != nil {
		_ = e.store.UpdateSyncState(ctx, cfg.LastPulledSeq, cfg.LastPushAt, cfg.LastSyncAt, cfg.SettingsUpdatedAt, cfg.LastSettingsHash, err.Error())
		return summary, err
	}
	if strings.TrimSpace(cfg.AuthToken) == "" {
		err := errors.New("sync auth token is empty")
		_ = e.store.UpdateSyncState(ctx, cfg.LastPulledSeq, cfg.LastPushAt, cfg.LastSyncAt, cfg.SettingsUpdatedAt, cfg.LastSettingsHash, err.Error())
		return summary, err
	}
	if cfg.Passphrase == "" {
		err := errors.New("sync passphrase is empty")
		_ = e.store.UpdateSyncState(ctx, cfg.LastPulledSeq, cfg.LastPushAt, cfg.LastSyncAt, cfg.SettingsUpdatedAt, cfg.LastSettingsHash, err.Error())
		return summary, err
	}

	key := e.deriveKeyLocked(cfg.Passphrase)
	cursor := cfg.LastPulledSeq
	settingsUpdatedAt := cfg.SettingsUpdatedAt
	settingsHash := cfg.LastSettingsHash

	// 1) Pull phase
	var latestSettings *SettingsPayload
	for {
		pullResp, err := e.pullPage(ctx, baseURL, cfg.AuthToken, cfg.DeviceID, cursor)
		if err != nil {
			_ = e.store.UpdateSyncState(ctx, cursor, cfg.LastPushAt, cfg.LastSyncAt, settingsUpdatedAt, settingsHash, err.Error())
			return summary, err
		}
		if len(pullResp.Blobs) == 0 {
			if pullResp.LatestSeq > cursor {
				cursor = pullResp.LatestSeq
			}
			break
		}
		for _, b := range pullResp.Blobs {
			rawCipher, err := base64.StdEncoding.DecodeString(b.PayloadB64)
			if err != nil {
				_ = e.store.UpdateSyncState(ctx, cursor, cfg.LastPushAt, cfg.LastSyncAt, settingsUpdatedAt, settingsHash, err.Error())
				return summary, err
			}
			plain, err := Decrypt(key, rawCipher)
			if err != nil {
				_ = e.store.UpdateSyncState(ctx, cursor, cfg.LastPushAt, cfg.LastSyncAt, settingsUpdatedAt, settingsHash, err.Error())
				return summary, err
			}

			switch b.Kind {
			case kindMessages:
				var mp MessagesPayload
				if err := json.Unmarshal(plain, &mp); err != nil {
					return summary, err
				}
				n, err := mergeMessages(ctx, e.store, mp.Messages)
				if err != nil {
					_ = e.store.UpdateSyncState(ctx, cursor, cfg.LastPushAt, cfg.LastSyncAt, settingsUpdatedAt, settingsHash, err.Error())
					return summary, err
				}
				summary.MergedMessages += n
			case kindRxHistory:
				var rxp RxHistoryPayload
				if err := json.Unmarshal(plain, &rxp); err != nil {
					return summary, err
				}
				summary.MergedStations += mergeRxHistory(e.stationCache, rxp.Stations)
			case kindSettings:
				var sp SettingsPayload
				if err := json.Unmarshal(plain, &sp); err != nil {
					return summary, err
				}
				if latestSettings == nil || sp.UpdatedAt.After(latestSettings.UpdatedAt) {
					latestSettings = &sp
				}
			}

			summary.PulledBlobs++
			if b.Seq > cursor {
				cursor = b.Seq
			}
		}
		if len(pullResp.Blobs) < 100 {
			if pullResp.LatestSeq > cursor {
				cursor = pullResp.LatestSeq
			}
			break
		}
	}

	if latestSettings != nil {
		applied, newHash, err := mergeSettings(ctx, e.store, latestSettings, settingsUpdatedAt)
		if err != nil {
			_ = e.store.UpdateSyncState(ctx, cursor, cfg.LastPushAt, cfg.LastSyncAt, settingsUpdatedAt, settingsHash, err.Error())
			return summary, err
		}
		if applied {
			summary.SettingsApplied = true
			ts := latestSettings.UpdatedAt
			settingsUpdatedAt = &ts
			settingsHash = newHash
		}
	}

	// 2) Push phase (capture pushTime before querying so concurrent writes fall into next pass)
	pushTime := time.Now().UTC()

	msgs, err := e.loadLocalMessagesDelta(ctx, cfg.LastPushAt)
	if err != nil {
		_ = e.store.UpdateSyncState(ctx, cursor, cfg.LastPushAt, cfg.LastSyncAt, settingsUpdatedAt, settingsHash, err.Error())
		return summary, err
	}
	if len(msgs) > 0 {
		if seq, err := e.pushJSON(ctx, baseURL, cfg.AuthToken, cfg.DeviceID, kindMessages, key, MessagesPayload{Schema: 1, Messages: msgs}); err != nil {
			_ = e.store.UpdateSyncState(ctx, cursor, cfg.LastPushAt, cfg.LastSyncAt, settingsUpdatedAt, settingsHash, err.Error())
			return summary, err
		} else if seq > cursor {
			cursor = seq
		}
		summary.PushedMessages = len(msgs)
	}

	rxStations := e.loadLocalRxDelta(cfg.LastPushAt)
	if len(rxStations) > 0 {
		if seq, err := e.pushJSON(ctx, baseURL, cfg.AuthToken, cfg.DeviceID, kindRxHistory, key, RxHistoryPayload{Schema: 1, Stations: rxStations}); err != nil {
			_ = e.store.UpdateSyncState(ctx, cursor, cfg.LastPushAt, cfg.LastSyncAt, settingsUpdatedAt, settingsHash, err.Error())
			return summary, err
		} else if seq > cursor {
			cursor = seq
		}
		summary.PushedStations = len(rxStations)
	}

	curSettings, curHash, err := collectPortableSettings(ctx, e.store)
	if err != nil {
		_ = e.store.UpdateSyncState(ctx, cursor, cfg.LastPushAt, cfg.LastSyncAt, settingsUpdatedAt, settingsHash, err.Error())
		return summary, err
	}
	if curHash != settingsHash {
		curSettings.UpdatedAt = pushTime
		if seq, err := e.pushJSON(ctx, baseURL, cfg.AuthToken, cfg.DeviceID, kindSettings, key, curSettings); err != nil {
			_ = e.store.UpdateSyncState(ctx, cursor, cfg.LastPushAt, cfg.LastSyncAt, settingsUpdatedAt, settingsHash, err.Error())
			return summary, err
		} else if seq > cursor {
			cursor = seq
		}
		summary.PushedSettings = true
		settingsUpdatedAt = &pushTime
		settingsHash = curHash
	}

	summary.LatestSeq = cursor
	summary.SyncedAt = &pushTime
	if err := e.store.UpdateSyncState(ctx, cursor, &pushTime, &pushTime, settingsUpdatedAt, settingsHash, ""); err != nil {
		return summary, err
	}
	return summary, nil
}

func (e *Engine) loadLocalMessagesDelta(ctx context.Context, since *time.Time) ([]configstore.Message, error) {
	db := e.store.DB().WithContext(ctx)
	var out []configstore.Message
	q := db.Order("created_at ASC, id ASC").Limit(maxInitialMessages)
	if since != nil {
		q = q.Where("updated_at > ?", since.Add(-2*time.Second))
	} else {
		q = q.Where("created_at >= ?", time.Now().UTC().Add(-30*24*time.Hour))
	}
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (e *Engine) loadLocalRxDelta(since *time.Time) []SyncedStation {
	if e.stationCache == nil {
		return nil
	}
	window := 24 * time.Hour
	if since != nil {
		delta := time.Since(*since) + 10*time.Second
		if delta < window && delta > 0 {
			window = delta
		}
	}
	raw := e.stationCache.ExportRecent(window, maxSyncStations, maxSyncPosPerStn)
	if len(raw) == 0 {
		return nil
	}
	cutoff := time.Now().UTC().Add(-window)
	out := make([]SyncedStation, 0, len(raw))
	for _, st := range raw {
		var posOut []SyncedPosition
		for _, p := range st.Positions {
			if p.Timestamp.Before(cutoff) {
				continue
			}
			posOut = append(posOut, SyncedPosition{
				Lat:       p.Lat,
				Lon:       p.Lon,
				Alt:       p.Alt,
				HasAlt:    p.HasAlt,
				Speed:     p.Speed,
				Course:    p.Course,
				HasCourse: p.HasCourse,
				Via:       p.Via,
				Path:      append([]string(nil), p.Path...),
				Hops:      p.Hops,
				Direction: p.Direction,
				Gated:     p.Gated,
				Channel:   p.Channel,
				Comment:   p.Comment,
				Timestamp: p.Timestamp,
			})
		}
		if len(posOut) == 0 {
			continue
		}
		out = append(out, SyncedStation{
			Key:       st.Key,
			Callsign:  st.Callsign,
			IsObject:  st.IsObject,
			Source:    st.Source,
			Symbol:    st.Symbol,
			Weather:   st.Weather,
			Positions: posOut,
		})
	}
	return out
}

type pullBlobsResponse struct {
	LatestSeq int64 `json:"latest_seq"`
	Blobs     []struct {
		Seq        int64  `json:"seq"`
		DeviceID   string `json:"device_id"`
		Kind       string `json:"kind"`
		CreatedAt  int64  `json:"created_at"`
		PayloadB64 string `json:"payload_b64"`
	} `json:"blobs"`
}

func (e *Engine) pullPage(ctx context.Context, baseURL, token, deviceID string, afterSeq int64) (*pullBlobsResponse, error) {
	u := baseURL + "/v1/blobs?after=" + strconv.FormatInt(afterSeq, 10) +
		"&exclude_device=" + url.QueryEscape(deviceID) + "&limit=100"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, errors.New("relay rejected auth token (401 Unauthorized)")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("sync pull HTTP %d", resp.StatusCode)
	}
	var out pullBlobsResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (e *Engine) pushJSON(ctx context.Context, baseURL, token, deviceID, kind string, key []byte, v any) (int64, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return 0, err
	}
	cipherBytes, err := Encrypt(key, plain)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/blobs", bytes.NewReader(cipherBytes))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	req.Header.Set("X-Device-ID", deviceID)
	req.Header.Set("X-Blob-Kind", kind)
	req.Header.Set("Content-Type", "application/octet-stream")

	resp, err := e.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return 0, fmt.Errorf("sync push (%s) HTTP %d: %s", kind, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var ack struct {
		Seq int64 `json:"seq"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&ack)
	return ack.Seq, nil
}
