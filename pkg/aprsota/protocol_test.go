package aprsota

import (
	"math"
	"testing"
	"time"
)

func TestCommandOf(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"CQ", "CQ"},
		{"cq!", "CQ"},
		{"qrv POTA US-0072", "HOST"},
		{"QRT 73", "DONE"},
		{"qrt?", "TIME"},
		{"qrx 1800z summit", "PLAN"},
		{"qst moving north", "BLAST"},
		{"cancel 1", "UNPLAN"},
		{"@K0TFU-6 hello from EM63", "CHASE"},
		{"@W1XYZ-9 QSL thanks 73", "QSL"},
		{"  ", ""},
	}
	for _, tc := range cases {
		if got := CommandOf(tc.in); got != tc.want {
			t.Errorf("CommandOf(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseCQ(t *testing.T) {
	now := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC)
	page, ok := ParseCQ("CQ! 1/2 5 ok1abc-7 JO70fc 12 OK2XYZ-9 _ 45", now)
	if !ok {
		t.Fatal("ParseCQ returned false")
	}
	if page.Number != 1 || page.Pages != 2 || page.Total != 5 || len(page.Items) != 2 {
		t.Fatalf("unexpected page: %+v", page)
	}
	if page.Items[0].Station != "OK1ABC-7" || page.Items[0].Grid != "JO70fc" || *page.Items[0].MinutesLeft != 12 {
		t.Fatalf("unexpected item 0: %+v", page.Items[0])
	}
	if page.Items[1].Station != "OK2XYZ-9" || page.Items[1].Grid != "" || *page.Items[1].MinutesLeft != 45 {
		t.Fatalf("unexpected item 1: %+v", page.Items[1])
	}
}

func TestParseInfo(t *testing.T) {
	now := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC)

	res, ok := ParseInfo("INFO! K0TFU-6 DESC lunch at the lake", now)
	if !ok || res.Kind != InfoKindDesc || res.Description != "lunch at the lake" {
		t.Fatalf("unexpected DESC parse: %+v ok=%v", res, ok)
	}

	res, ok = ParseInfo("INFO! W1XYZ NIL", now)
	if !ok || res.Kind != InfoKindNil || res.Station != "W1XYZ" {
		t.Fatalf("unexpected NIL parse: %+v ok=%v", res, ok)
	}

	res, ok = ParseInfo("INFO! K0TFU-6 DN40bs 22 5 3 11 40.0542 -111.5250 extra_future_field", now)
	if !ok || res.Kind != InfoKindOp || res.Op == nil {
		t.Fatalf("unexpected op parse: %+v ok=%v", res, ok)
	}
	if *res.Op.MinutesLeft != 22 || *res.Op.QSOs != 5 || *res.Op.Incomplete != 3 || *res.Op.Points != 11 {
		t.Fatalf("unexpected op counts: %+v", res.Op)
	}
	if math.Abs(*res.Op.Lat-40.0542) > 1e-4 || math.Abs(*res.Op.Lon-(-111.5250)) > 1e-4 {
		t.Fatalf("unexpected op coords: %v, %v", *res.Op.Lat, *res.Op.Lon)
	}
}

func TestParseDEAndAwardAndPong(t *testing.T) {
	de, ok := ParseDE("DE OK2XYZ-9 JN89ab hello from home")
	if !ok || de.IsQSL || de.Call != "OK2XYZ-9" || de.Grid != "JN89ab" || de.Text != "hello from home" {
		t.Fatalf("unexpected chaser DE: %+v ok=%v", de, ok)
	}

	qsl, ok := ParseDE("DE OK1ABC-7 QSL thanks 73")
	if !ok || !qsl.IsQSL || qsl.Call != "OK1ABC-7" || qsl.Text != "thanks 73" {
		t.Fatalf("unexpected QSL DE: %+v ok=%v", qsl, ok)
	}

	award, ok := ParseAward("You earned First APRS-IS QSO! https://aprsota.org/...")
	if !ok || award != "First APRS-IS QSO" {
		t.Fatalf("unexpected award: %q ok=%v", award, ok)
	}

	via, echo, ok := ParsePong("PONG heard on RF hello world")
	if !ok || via != "RF" || echo != "hello world" {
		t.Fatalf("unexpected pong: via=%q echo=%q ok=%v", via, echo, ok)
	}
}

func TestGridConversions(t *testing.T) {
	grid := LatLonToGrid(33.5207, -86.8025)
	if len(grid) != 6 || grid[:4] != "EM63" {
		t.Fatalf("unexpected grid: %q", grid)
	}
	lat, lon, ok := GridToLatLon(grid)
	if !ok || math.Abs(lat-33.5207) > 0.1 || math.Abs(lon-(-86.8025)) > 0.1 {
		t.Fatalf("round-trip grid %q -> (%v, %v)", grid, lat, lon)
	}
}
