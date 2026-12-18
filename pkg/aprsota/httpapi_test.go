package aprsota

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// The op detail response carries "countries" as a number (handbook, api-objects).
func TestGetOperatorOpDecodesCountryCount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"callsign":"K0TFU","station":"K0TFU-6","number":12,"state":"ended","qsos":3,"incomplete":0,"points":5,"url":"https://aprsota.org/K0TFU/ops/12","host":{"callsign":"K0TFU","first_heard_at":null,"last_heard_at":null,"url":"https://aprsota.org/K0TFU"},"entries":[{"host":"K0TFU","host_station":"K0TFU-6","op_number":12,"chaser":"KV4S","chaser_station":"KV4S-7","number":null,"state":"unanswered","chased_at":"2026-12-02T19:00:00Z","points":0,"stamps":[],"combos":[],"repeat":false,"url":null}],"countries":4}`))
	}))
	defer srv.Close()

	got, err := NewHTTPClient().GetOperatorOp(context.Background(), srv.URL, "aprsota_good", "uuid-1234", "K0TFU", 12)
	if err != nil {
		t.Fatalf("GetOperatorOp: %v", err)
	}
	if got.Countries != 4 || len(got.Entries) != 1 || got.Host.Callsign != "K0TFU" {
		t.Fatalf("unexpected op detail: %+v", got)
	}
}

func TestHTTPClientHeadersETagFloorAndErrors(t *testing.T) {
	var hits atomic.Int32
	var gotAuth, gotUser string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotAuth = r.Header.Get("Authorization")
		gotUser = r.Header.Get("OTA-User")

		switch r.URL.Path {
		case "/api/v1/now":
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.Header().Set("Cache-Control", "private, max-age=30")
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Cache-Control", "private, max-age=30")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"generated_at":"2026-12-02T20:00:00Z","on_air":[{"callsign":"K0TFU","station":"K0TFU-6","number":12,"state":"on_air","description":"lake","grid":"DN40bs","on_air_at":"2026-12-02T19:00:00Z","qsos":3,"incomplete":1,"points":5,"url":"https://aprsota.org/K0TFU/ops/12"}]}`))
		case "/api/v1/client":
			if gotAuth != "Bearer aprsota_good" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"bad token"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"name":"Graywolf","created_at":"2026-12-02T00:00:00Z"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC)
	client := NewHTTPClient()
	client.nowFn = func() time.Time { return now }

	// First /now fetch
	res, err := client.GetNow(context.Background(), srv.URL, "aprsota_good", "uuid-1234")
	if err != nil {
		t.Fatalf("GetNow 1: %v", err)
	}
	if gotAuth != "Bearer aprsota_good" || gotUser != "uuid-1234" {
		t.Fatalf("unexpected headers: auth=%q user=%q", gotAuth, gotUser)
	}
	if len(res.OnAir) != 1 || res.OnAir[0].Station != "K0TFU-6" {
		t.Fatalf("unexpected GetNow result: %+v", res)
	}

	// Within 60s floor: must NOT hit network.
	now = now.Add(40 * time.Second)
	if _, err := client.GetNow(context.Background(), srv.URL, "aprsota_good", "uuid-1234"); err != nil {
		t.Fatalf("GetNow cached: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit within 60s floor, got %d", hits.Load())
	}

	// Past 60s floor: sends If-None-Match and handles 304.
	now = now.Add(30 * time.Second)
	res2, err := client.GetNow(context.Background(), srv.URL, "aprsota_good", "uuid-1234")
	if err != nil {
		t.Fatalf("GetNow 304: %v", err)
	}
	if hits.Load() != 2 || len(res2.OnAir) != 1 {
		t.Fatalf("expected 304 reuse on 2nd hit: hits=%d len=%d", hits.Load(), len(res2.OnAir))
	}

	// Bad token -> APIError 401
	_, err = client.ValidateClient(context.Background(), srv.URL, "aprsota_bad", "")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 401 || apiErr.Code != "unauthorized" {
		t.Fatalf("expected 401 APIError, got %v", err)
	}
}
