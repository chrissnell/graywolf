package sync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/chrissnell/graywolf/pkg/configstore"
	"github.com/chrissnell/graywolf/pkg/stationcache"
)

func TestCryptoRoundTripAndWrongKey(t *testing.T) {
	key := DeriveKey("my-secret-passphrase")
	plain := []byte(`{"hello":"aprs"}`)
	enc, err := Encrypt(key, plain)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	dec, err := Decrypt(key, enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if !bytes.Equal(dec, plain) {
		t.Fatalf("got %q, want %q", dec, plain)
	}

	wrong := DeriveKey("different-passphrase")
	if _, err := Decrypt(wrong, enc); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("expected ErrDecryptFailed with wrong key, got %v", err)
	}

	enc[len(enc)-1] ^= 0xff
	if _, err := Decrypt(key, enc); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("expected ErrDecryptFailed on tampered payload, got %v", err)
	}
}

type fakeRelayBlob struct {
	Seq        int64  `json:"seq"`
	DeviceID   string `json:"device_id"`
	Kind       string `json:"kind"`
	CreatedAt  int64  `json:"created_at"`
	PayloadB64 string `json:"payload_b64"`
}

func startMemoryRelay(t *testing.T, expectedToken string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	var blobs []fakeRelayBlob
	wantHash := sha256.Sum256([]byte(expectedToken))

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("Authorization")
		if len(got) <= 7 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		gotHash := sha256.Sum256([]byte(got[7:]))
		if subtle.ConstantTimeCompare(gotHash[:], wantHash[:]) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/health":
			mu.Lock()
			cnt := len(blobs)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(HealthResponse{OK: true, Vault: "kv4s", LatestSeq: int64(cnt), BlobCount: int64(cnt)})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/blobs":
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			seq := int64(len(blobs) + 1)
			ts := time.Now().UTC().Unix()
			blobs = append(blobs, fakeRelayBlob{
				Seq:        seq,
				DeviceID:   r.Header.Get("X-Device-ID"),
				Kind:       r.Header.Get("X-Blob-Kind"),
				CreatedAt:  ts,
				PayloadB64: base64.StdEncoding.EncodeToString(raw),
			})
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"seq": seq, "created_at": ts})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/blobs":
			excl := r.URL.Query().Get("exclude_device")
			after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
			mu.Lock()
			var out []fakeRelayBlob
			latest := int64(len(blobs))
			for _, b := range blobs {
				if b.Seq > after && b.DeviceID != excl {
					out = append(out, b)
				}
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"latest_seq": latest, "blobs": out})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestTwoDeviceEndToEndSync(t *testing.T) {
	ctx := context.Background()
	relay := startMemoryRelay(t, "test-sync-token")
	defer relay.Close()

	storeA, err := configstore.Open(filepath.Join(t.TempDir(), "devA.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storeA.Close()
	storeB, err := configstore.Open(filepath.Join(t.TempDir(), "devB.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storeB.Close()

	// Configure distinct per-device SSIDs; sync must NOT overwrite them.
	if err := storeA.UpsertStationConfig(ctx, configstore.StationConfig{Callsign: "KV4S"}); err != nil {
		t.Fatal(err)
	}
	if err := storeB.UpsertStationConfig(ctx, configstore.StationConfig{Callsign: "KV4S-7"}); err != nil {
		t.Fatal(err)
	}

	cacheA := stationcache.NewPersistentCache(nil)
	defer cacheA.Close()
	cacheB := stationcache.NewPersistentCache(nil)
	defer cacheB.Close()

	cfgA, _ := storeA.GetSyncConfig(ctx)
	cfgA.Enabled = true
	cfgA.RelayURL = relay.URL
	cfgA.AuthToken = "test-sync-token"
	cfgA.Passphrase = "shared-passphrase"
	cfgA.DeviceName = "WindowsHome"
	if err := storeA.UpsertSyncConfig(ctx, cfgA); err != nil {
		t.Fatal(err)
	}

	cfgB, _ := storeB.GetSyncConfig(ctx)
	cfgB.Enabled = true
	cfgB.RelayURL = relay.URL
	cfgB.AuthToken = "test-sync-token"
	cfgB.Passphrase = "shared-passphrase"
	cfgB.DeviceName = "AndroidMobile"
	if err := storeB.UpsertSyncConfig(ctx, cfgB); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	retryAt := now.Add(time.Minute)
	msgA := configstore.Message{
		Direction:   "out",
		OurCall:     "KV4S",
		PeerCall:    "W4AP",
		FromCall:    "KV4S",
		ToCall:      "W4AP",
		Text:        "Heading out mobile",
		MsgID:       "042",
		CreatedAt:   now,
		UpdatedAt:   now,
		AckState:    "none",
		Unread:      false,
		NextRetryAt: &retryAt,
		Attempts:    2,
		ThreadKind:  "dm",
		ThreadKey:   "W4AP",
		Kind:        "text",
	}
	if err := storeA.DB().Create(&msgA).Error; err != nil {
		t.Fatal(err)
	}

	// Same inbound message on both A and B -> should deduplicate cleanly
	sharedIn := configstore.Message{
		Direction:  "in",
		OurCall:    "KV4S",
		PeerCall:   "N4WXI",
		FromCall:   "N4WXI",
		ToCall:     "KV4S",
		Text:       "Copy 59",
		MsgID:      "007",
		CreatedAt:  now,
		UpdatedAt:  now,
		AckState:   "none",
		Unread:     false, // already read on A
		ThreadKind: "dm",
		ThreadKey:  "N4WXI",
		Kind:       "text",
	}
	if err := storeA.DB().Create(&sharedIn).Error; err != nil {
		t.Fatal(err)
	}
	sharedInB := sharedIn
	sharedInB.ID = 0
	sharedInB.Unread = true // unread on B until synced
	sharedInB.CreatedAt = now.Add(5 * time.Second)
	sharedInB.UpdatedAt = now.Add(-10 * time.Second)
	if err := storeB.DB().Create(&sharedInB).Error; err != nil {
		t.Fatal(err)
	}

	if err := storeA.CreateBlockedCallsign(ctx, &configstore.BlockedCallsign{Callsign: "N0SPAM", Note: "spam", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := storeA.UpsertUnitsConfig(ctx, configstore.UnitsConfig{System: "metric"}); err != nil {
		t.Fatal(err)
	}
	if err := storeA.UpsertThemeConfig(ctx, configstore.ThemeConfig{ThemeID: "amber"}); err != nil {
		t.Fatal(err)
	}

	cacheA.Update([]stationcache.CacheEntry{{
		Key:       "stn:W4AP-2",
		Callsign:  "W4AP-2",
		HasPos:    true,
		Lat:       33.33,
		Lon:       -86.61,
		Via:       "rf",
		Direction: "RX",
		Comment:   "Digipeater",
		Timestamp: now.Add(-5 * time.Minute),
	}})

	engA := NewEngine(storeA, cacheA, nil)
	engB := NewEngine(storeB, cacheB, nil)

	// Step 1: Device A pushes while Device B is "offline"
	sumA, err := engA.SyncNow(ctx)
	if err != nil {
		t.Fatalf("engA.SyncNow: %v", err)
	}
	if sumA.PushedMessages != 2 || sumA.PushedStations != 1 || !sumA.PushedSettings {
		t.Fatalf("unexpected push summary from A: %+v", sumA)
	}

	// Step 2: Later, Device B boots and syncs while A is offline
	sumB, err := engB.SyncNow(ctx)
	if err != nil {
		t.Fatalf("engB.SyncNow: %v", err)
	}
	if sumB.MergedMessages != 2 || sumB.MergedStations != 1 || !sumB.SettingsApplied {
		t.Fatalf("unexpected pull summary on B: %+v", sumB)
	}

	// Verify B's messages: 2 total (sharedIn deduped & marked read, msgA inserted with NextRetryAt == nil)
	var bMsgs []configstore.Message
	if err := storeB.DB().Order("created_at ASC").Find(&bMsgs).Error; err != nil {
		t.Fatal(err)
	}
	if len(bMsgs) != 2 {
		t.Fatalf("B message count = %d, want 2", len(bMsgs))
	}
	for _, m := range bMsgs {
		if m.Text == "Heading out mobile" {
			if m.NextRetryAt != nil || m.Attempts != 0 {
				t.Fatalf("synced outbound message must clear retry schedule: %+v", m)
			}
			if m.OurCall != "KV4S" {
				t.Fatalf("OurCall = %q, want KV4S", m.OurCall)
			}
		}
		if m.Text == "Copy 59" && m.Unread {
			t.Fatalf("deduped message should have unread=false after sync")
		}
	}

	// Verify B's live station cache received W4AP-2
	gotStns := cacheB.ExportRecent(24*time.Hour, 10, 10)
	if len(gotStns) != 1 || gotStns[0].Callsign != "W4AP-2" {
		t.Fatalf("expected W4AP-2 in cacheB, got %+v", gotStns)
	}

	// Verify portable settings synced on B, while StationConfig SSID remained KV4S-7
	blkB, _ := storeB.ListBlockedCallsigns(ctx)
	if len(blkB) != 1 || blkB[0].Callsign != "N0SPAM" || !blkB[0].Enabled {
		t.Fatalf("blocked callsigns not synced on B: %+v", blkB)
	}
	unitsB, _ := storeB.GetUnitsConfig(ctx)
	themeB, _ := storeB.GetThemeConfig(ctx)
	if unitsB.System != "metric" || themeB.ThemeID != "amber" {
		t.Fatalf("units/theme mismatch on B: units=%+v theme=%+v", unitsB, themeB)
	}
	stCfgB, _ := storeB.GetStationConfig(ctx)
	if stCfgB.Callsign != "KV4S-7" {
		t.Fatalf("B StationConfig Callsign overwritten to %q, want KV4S-7", stCfgB.Callsign)
	}
}
