package aprsota

import (
	"strings"
	"testing"
	"time"
)

func TestExportADIF(t *testing.T) {
	dist := 142.5
	qsos := []QSOEntry{
		{
			Role:       "chase",
			Station:    "K0TFU-6",
			Grid:       "DN40bs",
			MyGrid:     "EM63ab",
			DistanceKm: &dist,
			Text:       "Thanks for POTA!",
			WorkedAt:   time.Date(2026, 12, 2, 20, 15, 30, 0, time.UTC),
		},
	}
	out := ExportADIF(qsos, "KV4S-7", "graywolf", "1.0.0", "2m")
	for _, want := range []string{
		"<ADIF_VER:5>3.1.4",
		"<CALL:5>K0TFU",
		"<QSO_DATE:8>20261202",
		"<TIME_ON:6>201530",
		"<BAND:2>2m",
		"<MODE:3>PKT",
		"<STATION_CALLSIGN:4>KV4S",
		"<SIG:7>APRSOTA",
		"<SIG_INFO:7>K0TFU-6",
		"<DISTANCE:5>142.5",
		"<EOR>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("ADIF missing %q in:\n%s", want, out)
		}
	}
}
