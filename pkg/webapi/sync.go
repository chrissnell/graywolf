package webapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/chrissnell/graywolf/pkg/configstore"
	gwsync "github.com/chrissnell/graywolf/pkg/sync"
)

type syncConfigDTO struct {
	Enabled       bool       `json:"enabled"`
	RelayURL      string     `json:"relay_url"`
	DeviceID      string     `json:"device_id"`
	DeviceName    string     `json:"device_name"`
	HasToken      bool       `json:"has_token"`
	HasPassphrase bool       `json:"has_passphrase"`
	LastPulledSeq int64      `json:"last_pulled_seq"`
	LastSyncAt    *time.Time `json:"last_sync_at,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
	Syncing       bool       `json:"syncing"`
}

type updateSyncConfigRequest struct {
	Enabled         bool   `json:"enabled"`
	RelayURL        string `json:"relay_url"`
	AuthToken       string `json:"auth_token"`
	Passphrase      string `json:"passphrase"`
	DeviceName      string `json:"device_name"`
	ClearToken      bool   `json:"clear_token"`
	ClearPassphrase bool   `json:"clear_passphrase"`
}

type testSyncRequest struct {
	RelayURL  string `json:"relay_url"`
	AuthToken string `json:"auth_token"`
}

func (s *Server) registerSync(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sync/config", s.getSyncConfig)
	mux.HandleFunc("PUT /api/sync/config", s.updateSyncConfig)
	mux.HandleFunc("POST /api/sync/test", s.testSyncConnection)
	mux.HandleFunc("POST /api/sync/now", s.runSyncNow)
	mux.HandleFunc("POST /api/sync/flush", s.flushSyncBeforeStop)
}

func (s *Server) toSyncDTO(c *configstore.SyncConfig) syncConfigDTO {
	return syncConfigDTO{
		Enabled:       c.Enabled,
		RelayURL:      c.RelayURL,
		DeviceID:      c.DeviceID,
		DeviceName:    c.DeviceName,
		HasToken:      c.AuthToken != "",
		HasPassphrase: c.Passphrase != "",
		LastPulledSeq: c.LastPulledSeq,
		LastSyncAt:    c.LastSyncAt,
		LastError:     c.LastError,
		Syncing:       s.syncEngine != nil && s.syncEngine.IsSyncing(),
	}
}

func (s *Server) getSyncConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.GetSyncConfig(r.Context())
	if err != nil {
		s.internalError(w, r, "get sync config", err)
		return
	}
	writeJSON(w, http.StatusOK, s.toSyncDTO(cfg))
}

func (s *Server) updateSyncConfig(w http.ResponseWriter, r *http.Request) {
	req, err := decodeJSON[updateSyncConfigRequest](r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}

	cur, err := s.store.GetSyncConfig(r.Context())
	if err != nil {
		s.internalError(w, r, "read sync config", err)
		return
	}

	next := *cur
	next.Enabled = req.Enabled
	next.RelayURL = strings.TrimSpace(req.RelayURL)
	if next.RelayURL != "" {
		norm, err := gwsync.NormalizeRelayURL(next.RelayURL)
		if err != nil {
			badRequest(w, err.Error())
			return
		}
		next.RelayURL = norm
	}

	if req.ClearToken {
		next.AuthToken = ""
	} else if strings.TrimSpace(req.AuthToken) != "" {
		next.AuthToken = strings.TrimSpace(req.AuthToken)
	}

	if req.ClearPassphrase {
		next.Passphrase = ""
	} else if req.Passphrase != "" {
		next.Passphrase = req.Passphrase
	}

	if strings.TrimSpace(req.DeviceName) != "" {
		name := strings.TrimSpace(req.DeviceName)
		if len(name) > 64 {
			name = name[:64]
		}
		next.DeviceName = name
	}

	if next.Enabled {
		if next.RelayURL == "" || next.AuthToken == "" || next.Passphrase == "" {
			badRequest(w, "relay_url, auth_token, and passphrase are required when sync is enabled")
			return
		}
	}

	if err := s.store.UpsertSyncConfig(r.Context(), &next); err != nil {
		s.internalError(w, r, "save sync config", err)
		return
	}
	if s.syncEngine != nil {
		s.syncEngine.TriggerReload()
	}

	saved, err := s.store.GetSyncConfig(r.Context())
	if err != nil {
		s.internalError(w, r, "reload sync config", err)
		return
	}
	writeJSON(w, http.StatusOK, s.toSyncDTO(saved))
}

func (s *Server) testSyncConnection(w http.ResponseWriter, r *http.Request) {
	if s.syncEngine == nil {
		badRequest(w, "sync engine is not initialized")
		return
	}
	var req testSyncRequest
	if r.Body != nil && r.ContentLength != 0 {
		decoded, err := decodeJSON[testSyncRequest](r)
		if err != nil {
			badRequest(w, err.Error())
			return
		}
		req = decoded
	}

	cfg, err := s.store.GetSyncConfig(r.Context())
	if err != nil {
		s.internalError(w, r, "read sync config", err)
		return
	}
	relayURL := strings.TrimSpace(req.RelayURL)
	if relayURL == "" {
		relayURL = cfg.RelayURL
	}
	token := strings.TrimSpace(req.AuthToken)
	if token == "" {
		token = cfg.AuthToken
	}
	health, err := s.syncEngine.TestConnection(r.Context(), relayURL, token)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, health)
}

func (s *Server) runSyncNow(w http.ResponseWriter, r *http.Request) {
	if s.syncEngine == nil {
		badRequest(w, "sync engine is not initialized")
		return
	}
	sum, err := s.syncEngine.SyncNow(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	cfg, err := s.store.GetSyncConfig(r.Context())
	if err != nil {
		s.internalError(w, r, "reload sync config after sync", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"summary": sum,
		"config":  s.toSyncDTO(cfg),
	})
}

func (s *Server) flushSyncBeforeStop(w http.ResponseWriter, r *http.Request) {
	if s.syncEngine == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"skipped": true,
		})
		return
	}
	sum, ran, err := s.syncEngine.FlushBeforeStop(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"skipped": !ran,
		"summary": sum,
	})
}
