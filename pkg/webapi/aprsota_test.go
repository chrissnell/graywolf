package webapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chrissnell/graywolf/pkg/aprsota"
	"github.com/chrissnell/graywolf/pkg/configstore"
	"github.com/chrissnell/graywolf/pkg/messages"
)

type stubOTAMsgSender struct{}

func (stubOTAMsgSender) SendMessage(_ context.Context, req messages.SendMessageRequest) (*configstore.Message, error) {
	return &configstore.Message{ToCall: req.To, Text: req.Text, MsgID: "m1"}, nil
}

func TestAprsOtaEndpoints(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	// 503 before SetAprsOtaService.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/aprsota/state", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /api/aprsota/state before wiring = %d, want 503", rec.Code)
	}

	svc, err := aprsota.NewService(aprsota.ServiceConfig{
		DB:      srv.store.DB(),
		OurCall: func() string { return "KV4S-7" },
		Beacons: srv.store,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	svc.SetMessageSender(stubOTAMsgSender{})
	srv.SetAprsOtaService(svc)

	// GET /api/aprsota/state
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/aprsota/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/aprsota/state = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// PUT /api/aprsota/config with token; GET must never leak raw token.
	body := `{"api_token":"aprsota_secret_token_12345","default_via":"rf_only"}`
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/aprsota/config", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/aprsota/config = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "aprsota_secret_token_12345") {
		t.Fatal("PUT /api/aprsota/config leaked raw api_token in response")
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/aprsota/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/aprsota/config = %d, want 200", rec.Code)
	}
	var cfgView aprsota.ConfigView
	if err := json.Unmarshal(rec.Body.Bytes(), &cfgView); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	if !cfgView.HasToken || cfgView.DefaultVia != "rf_only" {
		t.Fatalf("unexpected config view: %+v", cfgView)
	}

	// POST /api/aprsota/command -> 202, then 429 on immediate repeat of CQ!.
	rec = httptest.NewRecorder()
	cmdReq := httptest.NewRequest(http.MethodPost, "/api/aprsota/command", bytes.NewBufferString(`{"text":"CQ!"}`))
	cmdReq.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(rec, cmdReq)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /api/aprsota/command = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	cmdReq2 := httptest.NewRequest(http.MethodPost, "/api/aprsota/command", bytes.NewBufferString(`{"text":"CQ!"}`))
	cmdReq2.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(rec, cmdReq2)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("2nd POST /api/aprsota/command CQ! = %d, want 429", rec.Code)
	}

	// GET /api/aprsota/qsos/adif
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/aprsota/qsos/adif", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<ADIF_VER:5>3.1.4") {
		t.Fatalf("GET /api/aprsota/qsos/adif failed: %d %s", rec.Code, rec.Body.String())
	}
}
