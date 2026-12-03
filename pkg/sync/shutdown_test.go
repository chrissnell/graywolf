package sync

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/chrissnell/graywolf/pkg/configstore"
)

func openTestStore(t *testing.T, name string) *configstore.Store {
	t.Helper()
	s, err := configstore.Open(filepath.Join(t.TempDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestFlushOnShutdown_DisabledIsNoop(t *testing.T) {
	store := openTestStore(t, "disabled.db")
	eng := NewEngine(store, nil, nil)

	start := time.Now()
	_, ran, err := eng.FlushOnShutdown(context.Background())
	if err != nil || ran {
		t.Fatalf("disabled flush: ran=%v err=%v, want ran=false err=nil", ran, err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("disabled flush took %s, want near-instant", time.Since(start))
	}
}

func TestFlushOnShutdown_PushesPendingAndSkipsDuplicate(t *testing.T) {
	ctx := context.Background()
	relay := startMemoryRelay(t, "tok")
	defer relay.Close()

	store := openTestStore(t, "enabled.db")
	cfg, _ := store.GetSyncConfig(ctx)
	cfg.Enabled = true
	cfg.RelayURL = relay.URL
	cfg.AuthToken = "tok"
	cfg.Passphrase = "pw"
	if err := store.UpsertSyncConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.DB().Create(&configstore.Message{
		Direction: "in", OurCall: "KV4S", PeerCall: "W4AP", FromCall: "W4AP", ToCall: "KV4S",
		Text: "last words before shutdown", MsgID: "001", CreatedAt: now, UpdatedAt: now,
		AckState: "none", ThreadKind: "dm", ThreadKey: "W4AP", Kind: "text",
	}).Error; err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(store, nil, nil)

	// Already-cancelled ctx (as during app shutdown) must still flush using
	// the fallback timeout.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	sum, ran, err := eng.FlushOnShutdown(cancelled)
	if err != nil || !ran {
		t.Fatalf("FlushOnShutdown: ran=%v err=%v", ran, err)
	}
	if sum.PushedMessages != 1 {
		t.Fatalf("PushedMessages = %d, want 1", sum.PushedMessages)
	}

	// A second call right after must skip (pre-stop flush already done).
	_, ran, err = eng.FlushOnShutdown(ctx)
	if err != nil || ran {
		t.Fatalf("duplicate flush: ran=%v err=%v, want skipped", ran, err)
	}
}

func TestFlushBeforeStop_ThenShutdownSkips(t *testing.T) {
	ctx := context.Background()
	relay := startMemoryRelay(t, "tok")
	defer relay.Close()

	store := openTestStore(t, "prestop.db")
	cfg, _ := store.GetSyncConfig(ctx)
	cfg.Enabled = true
	cfg.RelayURL = relay.URL
	cfg.AuthToken = "tok"
	cfg.Passphrase = "pw"
	if err := store.UpsertSyncConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(store, nil, nil)

	if _, ran, err := eng.FlushBeforeStop(ctx); err != nil || !ran {
		t.Fatalf("FlushBeforeStop: ran=%v err=%v", ran, err)
	}
	if _, ran, err := eng.FlushOnShutdown(ctx); err != nil || ran {
		t.Fatalf("FlushOnShutdown after pre-stop: ran=%v err=%v, want skipped", ran, err)
	}
}

func TestDeriveKeyCache(t *testing.T) {
	eng := &Engine{}
	k1 := eng.deriveKeyLocked("alpha")
	k2 := eng.deriveKeyLocked("alpha")
	if !bytes.Equal(k1, k2) || &k1[0] != &k2[0] {
		t.Fatalf("expected cached key slice on repeat call")
	}
	k3 := eng.deriveKeyLocked("beta")
	if bytes.Equal(k1, k3) {
		t.Fatalf("passphrase change must derive a new key")
	}
	if !bytes.Equal(k3, DeriveKey("beta")) {
		t.Fatalf("cached key mismatch with DeriveKey")
	}
}
