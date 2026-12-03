package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var validDeviceID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type tokenEntry struct {
	vaultID   string
	tokenHash [32]byte
}

func main() {
	listenAddr := flag.String("listen", "127.0.0.1:8787", "HTTP listen address")
	dbPath := flag.String("db", "/var/lib/graywolf-syncd/syncd.db", "SQLite database path")
	tokensPath := flag.String("tokens", "", "path to <vault_id>:<token> file (optional if GRAYWOLF_SYNC_TOKENS set)")
	maxVaultMB := flag.Int("max-vault-mb", 25, "maximum stored bytes per vault in MiB")
	maxBlobMB := flag.Int("max-blob-mb", 4, "maximum single blob payload in MiB")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	tokens, err := loadTokens(*tokensPath, os.Getenv("GRAYWOLF_SYNC_TOKENS"))
	if err != nil {
		logger.Error("load tokens", "err", err)
		os.Exit(2)
	}
	if len(tokens) == 0 {
		logger.Error("no sync tokens configured; provide -tokens or GRAYWOLF_SYNC_TOKENS")
		os.Exit(2)
	}

	if err := os.MkdirAll(filepath.Dir(*dbPath), 0o750); err != nil {
		logger.Error("mkdir db dir", "err", err)
		os.Exit(1)
	}

	store, err := openStore(*dbPath, int64(*maxVaultMB)*1024*1024, int64(*maxBlobMB)*1024*1024)
	if err != nil {
		logger.Error("open db", "err", err)
		os.Exit(1)
	}
	defer store.close()

	srv := newServer(store, tokens, logger)

	done := make(chan struct{})
	go func() {
		t := time.NewTicker(1 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if deleted, err := store.pruneGlobal(time.Now().UTC()); err != nil {
					logger.Warn("periodic prune failed", "err", err)
				} else if deleted > 0 {
					logger.Info("periodic prune removed expired blobs", "count", deleted)
				}
			}
		}
	}()

	httpSrv := &http.Server{
		Addr:              *listenAddr,
		Handler:           srv.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		close(done)
		_ = httpSrv.Close()
	}()

	logger.Info("graywolf-syncd listening", "addr", *listenAddr, "vaults", len(tokens))
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("listen failed", "err", err)
		os.Exit(1)
	}
}

func loadTokens(path, envVal string) ([]tokenEntry, error) {
	var raw string
	if strings.TrimSpace(path) != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		raw += string(b) + "\n"
	}
	if strings.TrimSpace(envVal) != "" {
		raw += envVal + "\n"
	}

	var out []tokenEntry
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		vault, tok, ok := strings.Cut(line, ":")
		vault = strings.TrimSpace(vault)
		tok = strings.TrimSpace(tok)
		if !ok || vault == "" || tok == "" {
			return nil, fmt.Errorf("invalid token line %q (expected vault_id:token)", line)
		}
		out = append(out, tokenEntry{
			vaultID:   vault,
			tokenHash: sha256.Sum256([]byte(tok)),
		})
	}
	return out, nil
}

type syncServer struct {
	store  *blobStore
	tokens []tokenEntry
	logger *slog.Logger
}

func newServer(store *blobStore, tokens []tokenEntry, logger *slog.Logger) *syncServer {
	return &syncServer{store: store, tokens: tokens, logger: logger}
}

func (s *syncServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.withAuth(s.handleHealth))
	mux.HandleFunc("POST /v1/blobs", s.withAuth(s.handlePostBlob))
	mux.HandleFunc("GET /v1/blobs", s.withAuth(s.handleGetBlobs))
	return mux
}

func (s *syncServer) withAuth(next func(w http.ResponseWriter, r *http.Request, vaultID string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hdr := strings.TrimSpace(r.Header.Get("Authorization"))
		const prefix = "Bearer "
		if len(hdr) <= len(prefix) || !strings.EqualFold(hdr[:len(prefix)], prefix) {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		tok := strings.TrimSpace(hdr[len(prefix):])
		gotHash := sha256.Sum256([]byte(tok))
		for _, entry := range s.tokens {
			if subtle.ConstantTimeCompare(gotHash[:], entry.tokenHash[:]) == 1 {
				next(w, r, entry.vaultID)
				return
			}
		}
		writeErr(w, http.StatusUnauthorized, "unauthorized")
	}
}

func (s *syncServer) handleHealth(w http.ResponseWriter, _ *http.Request, vaultID string) {
	st, err := s.store.vaultStats(vaultID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"vault":      vaultID,
		"latest_seq": st.LatestSeq,
		"blob_count": st.BlobCount,
		"used_bytes": st.UsedBytes,
	})
}

func (s *syncServer) handlePostBlob(w http.ResponseWriter, r *http.Request, vaultID string) {
	deviceID := strings.TrimSpace(r.Header.Get("X-Device-ID"))
	if !validDeviceID.MatchString(deviceID) {
		writeErr(w, http.StatusBadRequest, "invalid or missing X-Device-ID")
		return
	}
	kind := strings.TrimSpace(r.Header.Get("X-Blob-Kind"))
	if !isAllowedKind(kind) {
		writeErr(w, http.StatusBadRequest, "invalid X-Blob-Kind")
		return
	}

	limitReader := io.LimitReader(r.Body, s.store.maxBlobBytes+1)
	payload, err := io.ReadAll(limitReader)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "read body failed")
		return
	}
	if int64(len(payload)) == 0 {
		writeErr(w, http.StatusBadRequest, "empty payload")
		return
	}
	if int64(len(payload)) > s.store.maxBlobBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "blob exceeds maximum size")
		return
	}

	seq, createdAt, err := s.store.putBlob(vaultID, deviceID, kind, payload, time.Now().UTC())
	if errors.Is(err, errQuotaExceeded) {
		writeErr(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"seq":        seq,
		"created_at": createdAt,
	})
}

func (s *syncServer) handleGetBlobs(w http.ResponseWriter, r *http.Request, vaultID string) {
	q := r.URL.Query()
	var afterSeq int64
	if raw := strings.TrimSpace(q.Get("after")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			writeErr(w, http.StatusBadRequest, "invalid after cursor")
			return
		}
		afterSeq = v
	}
	limit := 100
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 100 {
			writeErr(w, http.StatusBadRequest, "invalid limit (1..100)")
			return
		}
		limit = v
	}
	excludeDevice := strings.TrimSpace(q.Get("exclude_device"))

	blobs, latestSeq, err := s.store.listBlobs(vaultID, afterSeq, excludeDevice, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	type dtoBlob struct {
		Seq        int64  `json:"seq"`
		DeviceID   string `json:"device_id"`
		Kind       string `json:"kind"`
		CreatedAt  int64  `json:"created_at"`
		PayloadB64 string `json:"payload_b64"`
	}
	out := make([]dtoBlob, 0, len(blobs))
	for _, b := range blobs {
		out = append(out, dtoBlob{
			Seq:        b.Seq,
			DeviceID:   b.DeviceID,
			Kind:       b.Kind,
			CreatedAt:  b.CreatedAt,
			PayloadB64: base64.StdEncoding.EncodeToString(b.Payload),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"latest_seq": latestSeq,
		"blobs":      out,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
