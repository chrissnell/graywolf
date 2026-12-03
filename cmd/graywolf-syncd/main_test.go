package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func newTestRelay(t *testing.T, maxVaultBytes, maxBlobBytes int64) (*syncServer, *blobStore) {
	t.Helper()
	store, err := openStore(filepath.Join(t.TempDir(), "syncd.db"), maxVaultBytes, maxBlobBytes)
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	t.Cleanup(func() { _ = store.close() })

	tokens, err := loadTokens("", "kv4s:token-alpha\nw1abc:token-beta\n")
	if err != nil {
		t.Fatalf("loadTokens: %v", err)
	}
	return newServer(store, tokens, nil), store
}

func TestRelayAuthAndVaultIsolation(t *testing.T) {
	srv, _ := newTestRelay(t, 10*1024*1024, 1024*1024)
	h := srv.handler()

	// Unauthenticated -> 401
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth got %d, want 401", rec.Code)
	}

	// Wrong token -> 401
	reqBad := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	reqBad.Header.Set("Authorization", "Bearer wrong-token")
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token got %d, want 401", recBad.Code)
	}

	// Device A pushes to kv4s vault
	postA := httptest.NewRequest(http.MethodPost, "/v1/blobs", bytes.NewReader([]byte("secret-alpha")))
	postA.Header.Set("Authorization", "Bearer token-alpha")
	postA.Header.Set("X-Device-ID", "pc-win")
	postA.Header.Set("X-Blob-Kind", kindMessages)
	recPost := httptest.NewRecorder()
	h.ServeHTTP(recPost, postA)
	if recPost.Code != http.StatusCreated {
		t.Fatalf("post alpha got %d: %s", recPost.Code, recPost.Body.String())
	}

	// Vault B cannot see vault A blobs
	getB := httptest.NewRequest(http.MethodGet, "/v1/blobs?after=0", nil)
	getB.Header.Set("Authorization", "Bearer token-beta")
	recGetB := httptest.NewRecorder()
	h.ServeHTTP(recGetB, getB)
	if recGetB.Code != http.StatusOK {
		t.Fatalf("get beta got %d", recGetB.Code)
	}
	var respB struct {
		LatestSeq int64 `json:"latest_seq"`
		Blobs     []any `json:"blobs"`
	}
	if err := json.Unmarshal(recGetB.Body.Bytes(), &respB); err != nil {
		t.Fatal(err)
	}
	if len(respB.Blobs) != 0 || respB.LatestSeq != 0 {
		t.Fatalf("vault isolation broken: %+v", respB)
	}

	// Device B in kv4s vault pulls excluding pc-win -> does not get pc-win? Wait: excluding self!
	getSelf := httptest.NewRequest(http.MethodGet, "/v1/blobs?after=0&exclude_device=pc-win", nil)
	getSelf.Header.Set("Authorization", "Bearer token-alpha")
	recSelf := httptest.NewRecorder()
	h.ServeHTTP(recSelf, getSelf)
	var respSelf struct {
		LatestSeq int64 `json:"latest_seq"`
		Blobs     []any `json:"blobs"`
	}
	if err := json.Unmarshal(recSelf.Body.Bytes(), &respSelf); err != nil {
		t.Fatal(err)
	}
	if len(respSelf.Blobs) != 0 || respSelf.LatestSeq == 0 {
		t.Fatalf("expected 0 blobs for same device and latest_seq > 0, got %+v", respSelf)
	}

	getOther := httptest.NewRequest(http.MethodGet, "/v1/blobs?after=0&exclude_device=phone-android", nil)
	getOther.Header.Set("Authorization", "Bearer token-alpha")
	recOther := httptest.NewRecorder()
	h.ServeHTTP(recOther, getOther)
	var respOther struct {
		Blobs []struct {
			Seq        int64  `json:"seq"`
			DeviceID   string `json:"device_id"`
			Kind       string `json:"kind"`
			PayloadB64 string `json:"payload_b64"`
		} `json:"blobs"`
	}
	if err := json.Unmarshal(recOther.Body.Bytes(), &respOther); err != nil {
		t.Fatal(err)
	}
	if len(respOther.Blobs) != 1 || respOther.Blobs[0].Kind != kindMessages {
		t.Fatalf("expected 1 message blob for peer device, got %+v", respOther.Blobs)
	}
}

func TestRelayPruneRxAndSettingsCapAndMaxBlobSize(t *testing.T) {
	srv, store := newTestRelay(t, 1024*1024, 16)
	h := srv.handler()

	// Oversize blob -> 413
	big := httptest.NewRequest(http.MethodPost, "/v1/blobs", bytes.NewReader(make([]byte, 32)))
	big.Header.Set("Authorization", "Bearer token-alpha")
	big.Header.Set("X-Device-ID", "dev1")
	big.Header.Set("X-Blob-Kind", kindMessages)
	recBig := httptest.NewRecorder()
	h.ServeHTTP(recBig, big)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize blob got %d, want 413", recBig.Code)
	}

	oldTime := time.Now().UTC().Add(-26 * time.Hour)
	if _, _, err := store.putBlob("kv4s", "dev1", kindRxHistory, []byte("old-rx"), oldTime); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.putBlob("kv4s", "dev1", kindMessages, []byte("keep-msg"), oldTime); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 7; i++ {
		if _, _, err := store.putBlob("kv4s", "dev1", kindSettings, []byte("cfg"), time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}

	blobs, _, err := store.listBlobs("kv4s", 0, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	var rxCount, msgCount, setCount int
	for _, b := range blobs {
		switch b.Kind {
		case kindRxHistory:
			rxCount++
		case kindMessages:
			msgCount++
		case kindSettings:
			setCount++
		}
	}
	if rxCount != 0 {
		t.Fatalf("expected expired rx_history pruned, got %d", rxCount)
	}
	if msgCount != 1 {
		t.Fatalf("expected message preserved, got %d", msgCount)
	}
	if setCount != settingsKeepN {
		t.Fatalf("expected %d settings snapshots retained, got %d", settingsKeepN, setCount)
	}
}
