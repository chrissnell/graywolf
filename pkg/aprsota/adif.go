package aprsota

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// QSOEntry represents one logged APRS OTA contact (chased or hosted).
type QSOEntry struct {
	ID         int64     `json:"id"`
	Role       string    `json:"role"` // "chase" | "host"
	Station    string    `json:"station"`
	BaseCall   string    `json:"base_call"`
	Grid       string    `json:"grid"`
	MyGrid     string    `json:"my_grid"`
	DistanceKm *float64  `json:"distance_km,omitempty"`
	Text       string    `json:"text"`
	WorkedAt   time.Time `json:"worked_at"`
}

func sanitizeADIFASCII(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= ' ' && r <= '~' {
			b.WriteRune(r)
		} else if !unicode.IsControl(r) {
			// Skip non-ASCII characters cleanly.
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func adifField(name, value string) string {
	clean := sanitizeADIFASCII(value)
	if clean == "" {
		return ""
	}
	return fmt.Sprintf("<%s:%d>%s ", name, len(clean), clean)
}

// ExportADIF formats qsos as an ADIF 3.1.4 logbook string.
func ExportADIF(qsos []QSOEntry, myCall, program, version, band string) string {
	me := BaseCall(myCall)
	if me == "" {
		me = "N0CALL"
	}
	if program == "" {
		program = "graywolf"
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("APRS OTA log of %s, exported by %s\n", me, sanitizeADIFASCII(program)))
	b.WriteString(adifField("ADIF_VER", "3.1.4"))
	b.WriteString(adifField("PROGRAMID", program))
	b.WriteString(adifField("PROGRAMVERSION", version))
	b.WriteString(adifField("CREATED_TIMESTAMP", time.Now().UTC().Format("20060102 150405")))
	b.WriteString("<EOH>\n\n")

	sorted := make([]QSOEntry, len(qsos))
	copy(sorted, qsos)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].WorkedAt.Before(sorted[j].WorkedAt)
	})

	upperMyCall := strings.ToUpper(strings.TrimSpace(myCall))
	if upperMyCall == "" {
		upperMyCall = me
	}

	for _, q := range sorted {
		station := strings.ToUpper(strings.TrimSpace(q.Station))
		if station == "" || q.WorkedAt.IsZero() {
			continue
		}
		when := q.WorkedAt.UTC()
		chase := q.Role == "chase"
		b.WriteString(adifField("CALL", BaseCall(station)))
		b.WriteString(adifField("QSO_DATE", when.Format("20060102")))
		b.WriteString(adifField("TIME_ON", when.Format("150405")))
		b.WriteString(adifField("BAND", band))
		b.WriteString(adifField("MODE", "PKT"))
		b.WriteString(adifField("STATION_CALLSIGN", me))
		b.WriteString(adifField("OPERATOR", me))
		if gridRe.MatchString(strings.ToUpper(q.Grid)) {
			b.WriteString(adifField("GRIDSQUARE", strings.ToUpper(q.Grid)))
		}
		if gridRe.MatchString(strings.ToUpper(q.MyGrid)) {
			b.WriteString(adifField("MY_GRIDSQUARE", strings.ToUpper(q.MyGrid)))
		}
		if q.DistanceKm != nil {
			b.WriteString(adifField("DISTANCE", strconv.FormatFloat(*q.DistanceKm, 'f', 1, 64)))
		}
		if chase {
			b.WriteString(adifField("SIG", "APRSOTA"))
			b.WriteString(adifField("SIG_INFO", station))
		} else {
			b.WriteString(adifField("MY_SIG", "APRSOTA"))
			b.WriteString(adifField("MY_SIG_INFO", upperMyCall))
		}
		b.WriteString(adifField("COMMENT", q.Text))
		b.WriteString("<EOR>\n")
	}
	return b.String()
}
