package webapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/chrissnell/graywolf/pkg/webapi/dto"
)

// TestUpdateAgwSignalsReload verifies that a successful PUT /api/agw
// sends on the reload channel that wiring.go drains to restart the
// live AGW server.
func TestUpdateAgwSignalsReload(t *testing.T) {
	srv, _ := newTestServer(t)

	reload := make(chan struct{}, 1)
	srv.SetAgwReload(reload)

	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	body, _ := json.Marshal(dto.AgwRequest{
		ListenAddr: "127.0.0.1:0",
		Callsigns:  "N0CALL",
		Enabled:    true,
	})
	req := httptest.NewRequest(http.MethodPut, "/api/agw", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	select {
	case <-reload:
		// ok
	default:
		t.Fatal("expected reload signal after PUT /api/agw")
	}
}

// TestUpdateAgwReloadCoalesces verifies the non-blocking send pattern:
// a second update with a signal already buffered must not block.
func TestUpdateAgwReloadCoalesces(t *testing.T) {
	srv, _ := newTestServer(t)

	// Buffered, pre-filled so the next signal would have to block
	// if signalAgwReload were not non-blocking.
	reload := make(chan struct{}, 1)
	reload <- struct{}{}
	srv.SetAgwReload(reload)

	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	body, _ := json.Marshal(dto.AgwRequest{
		ListenAddr: "127.0.0.1:0",
		Callsigns:  "N0CALL",
		Enabled:    false,
	})
	req := httptest.NewRequest(http.MethodPut, "/api/agw", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

// putAgw sends a raw body so tests can distinguish an omitted field from
// an empty one.
func putAgw(t *testing.T, mux *http.ServeMux, body string) (*httptest.ResponseRecorder, dto.AgwResponse) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/agw", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var resp dto.AgwResponse
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
	}
	return rec, resp
}

func TestUpdateAgwChannels(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	channels, err := srv.store.ListChannels(t.Context())
	if err != nil || len(channels) == 0 {
		t.Fatalf("need a seeded channel: %v", err)
	}
	second := channels[0]
	second.ID = 0
	second.Name = "packet"
	if err := srv.store.CreateChannel(t.Context(), &second); err != nil {
		t.Fatal(err)
	}
	if second.ID != 2 {
		t.Fatalf("second channel id = %d, want 2", second.ID)
	}

	rec, resp := putAgw(t, mux, `{"callsigns":"N0CALL,N0CALL-1","channels":[2,0],"enabled":true}`)
	if rec.Code != http.StatusOK || !slices.Equal(resp.Channels, []uint32{2, 0}) {
		t.Fatalf("save: code %d channels %v body %s", rec.Code, resp.Channels, rec.Body)
	}

	// A client that does not know the field must not reset the mapping.
	rec, resp = putAgw(t, mux, `{"callsigns":"N0CALL,N0CALL-1","enabled":true}`)
	if rec.Code != http.StatusOK || !slices.Equal(resp.Channels, []uint32{2, 0}) {
		t.Fatalf("omitted: code %d channels %v", rec.Code, resp.Channels)
	}

	for name, body := range map[string]string{
		"missing channel":          `{"callsigns":"N0CALL","channels":[99]}`,
		"more channels than ports": `{"callsigns":"N0CALL","channels":[1,2]}`,
	} {
		if rec, _ := putAgw(t, mux, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: code %d, want 400", name, rec.Code)
		}
	}

	// Deleting a mapped channel restarts the server so the port stops
	// using it immediately.
	reload := make(chan struct{}, 1)
	srv.SetAgwReload(reload)
	del := httptest.NewRecorder()
	mux.ServeHTTP(del, httptest.NewRequest(http.MethodDelete, "/api/channels/2?cascade=true", nil))
	if del.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", del.Code, del.Body)
	}
	select {
	case <-reload:
	default:
		t.Error("expected AGW reload after deleting a mapped channel")
	}
}
