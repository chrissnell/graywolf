// Package aprsota implements APRS On The Air (aprsota.org) protocol parsing,
// rate limiting, session state tracking, ADIF export, and the optional
// /api/v1 HTTP JSON API client.
package aprsota

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// BotCallsign is the APRS addressee for the APRS OTA service bot.
	BotCallsign = "OTA"
	// DefaultAPIBaseURL is the canonical aprsota.org origin.
	DefaultAPIBaseURL = "https://aprsota.org"
	// OpMinutes is the initial duration of a hosted op.
	OpMinutes = 60
	// MaxOpMinutes is the maximum duration of a hosted op after STAY extensions.
	MaxOpMinutes = 120
	// BeaconPromptPrefix is the prefix the bot sends when waiting for a confirming beacon.
	BeaconPromptPrefix = "send a position report within"
)

var (
	gridRe  = regexp.MustCompile(`^[A-R]{2}\d{2}([A-X]{2})?$`)
	awardRe = regexp.MustCompile(`(?i)^you earned (.+?)!`)
	pongRe  = regexp.MustCompile(`(?i)^pong heard on (rf|aprs-is)(?:\s+(.*))?$`)
)

var synonyms = map[string]string{
	"QRV":    "HOST",
	"QRT":    "DONE",
	"QRT?":   "TIME",
	"QRX":    "PLAN",
	"QST":    "BLAST",
	"CANCEL": "UNPLAN",
}

// IsBot reports whether call is the OTA bot callsign.
func IsBot(call string) bool {
	return strings.EqualFold(strings.TrimSpace(call), BotCallsign)
}

// BaseCall returns the uppercased base callsign without SSID.
func BaseCall(call string) string {
	s := strings.ToUpper(strings.TrimSpace(call))
	if i := strings.IndexByte(s, '-'); i >= 0 {
		return s[:i]
	}
	return s
}

// CommandOf returns the canonical OTA bot command for text
// ("HOST", "CHASE", "QSL", "CQ", etc.; "" for empty input).
func CommandOf(text string) string {
	words := strings.Fields(strings.ToUpper(text))
	if len(words) == 0 {
		return ""
	}
	word := words[0]
	if strings.HasPrefix(word, "@") {
		if len(words) > 1 && words[1] == "QSL" {
			return "QSL"
		}
		return "CHASE"
	}
	if word != "QRT?" {
		word = strings.TrimRight(word, "!")
	}
	if mapped, ok := synonyms[word]; ok {
		return mapped
	}
	return word
}

// IsRFOnlyCommand reports whether cmd must be transmitted over RF (rule #3).
func IsRFOnlyCommand(cmd string) bool {
	return cmd == "HOST" || cmd == "QSL"
}

// IsMachineReply reports whether text is a machine-form bot response.
func IsMachineReply(text string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false
	}
	switch strings.ToUpper(fields[0]) {
	case "CQ!", "INFO!", "CHASERS!", "TIME!":
		return true
	default:
		return false
	}
}

// Page represents one page of a CQ! or CHASERS! machine-form response.
type Page[T any] struct {
	Number int
	Pages  int
	Total  int
	Items  []T
}

func parsePageHead(words []string) (int, int, int, bool) {
	if len(words) < 3 || !strings.Contains(words[1], "/") {
		return 0, 0, 0, false
	}
	parts := strings.SplitN(words[1], "/", 2)
	n, errN := strconv.Atoi(parts[0])
	p, errP := strconv.Atoi(parts[1])
	total, errT := strconv.Atoi(words[2])
	if errN != nil || errP != nil || errT != nil {
		return 0, 0, 0, false
	}
	return n, p, total, true
}

func parseNullStr(v string) string {
	if v == "_" {
		return ""
	}
	return v
}

func parseNullInt(v string) *int {
	if v == "_" || v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return nil
	}
	return &n
}

func parseNullFloat(v string) *float64 {
	if v == "_" || v == "" {
		return nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

// ParseCQ parses "CQ! 1/2 5 OK1ABC-7 JO70fc 12 ...".
func ParseCQ(text string, now time.Time) (*Page[Op], bool) {
	words := strings.Fields(text)
	if len(words) == 0 || !strings.EqualFold(words[0], "CQ!") {
		return nil, false
	}
	n, p, total, ok := parsePageHead(words)
	if !ok {
		return nil, false
	}
	page := &Page[Op]{
		Number: n,
		Pages:  p,
		Total:  total,
	}
	rest := words[3:]
	for i := 0; i+2 < len(rest); i += 3 {
		station := strings.ToUpper(rest[i])
		grid := parseNullStr(rest[i+1])
		mins := parseNullInt(rest[i+2])
		op := Op{
			Callsign:    BaseCall(station),
			Station:     station,
			State:       "on_air",
			Grid:        grid,
			MinutesLeft: mins,
			HeardAt:     now.UTC(),
			Source:      "rf",
		}
		if mins != nil {
			exp := now.UTC().Add(time.Duration(*mins) * time.Minute)
			op.ExpiresAt = &exp
		}
		if lat, lon, ok := GridToLatLon(grid); ok {
			op.Lat = &lat
			op.Lon = &lon
		}
		page.Items = append(page.Items, op)
	}
	return page, true
}

// ParseChasers parses "CHASERS! 1/1 2 OK2XYZ-9 N0CALL-7".
func ParseChasers(text string) (*Page[string], bool) {
	words := strings.Fields(text)
	if len(words) == 0 || !strings.EqualFold(words[0], "CHASERS!") {
		return nil, false
	}
	n, p, total, ok := parsePageHead(words)
	if !ok {
		return nil, false
	}
	var items []string
	for _, w := range words[3:] {
		if strings.Contains(w, ".") || strings.EqualFold(w, "more") || strings.EqualFold(w, "at") {
			continue
		}
		items = append(items, strings.ToUpper(w))
	}
	return &Page[string]{
		Number: n,
		Pages:  p,
		Total:  total,
		Items:  items,
	}, true
}

// InfoKind identifies the variant of an INFO! reply.
type InfoKind string

const (
	InfoKindNil  InfoKind = "nil"
	InfoKindDesc InfoKind = "desc"
	InfoKindOp   InfoKind = "op"
)

// InfoResult is the parsed outcome of an INFO! machine reply.
type InfoResult struct {
	Station     string
	Kind        InfoKind
	Description string
	Op          *Op
}

// ParseInfo parses "INFO! ..." replies (NIL, DESC, or full op record).
func ParseInfo(text string, now time.Time) (*InfoResult, bool) {
	words := strings.Fields(text)
	if len(words) < 3 || !strings.EqualFold(words[0], "INFO!") {
		return nil, false
	}
	station := strings.ToUpper(words[1])
	if strings.EqualFold(words[2], "NIL") {
		return &InfoResult{Station: station, Kind: InfoKindNil}, true
	}
	if words[2] == "DESC" {
		desc := ""
		if idx := strings.Index(text, " DESC "); idx >= 0 {
			desc = strings.TrimSpace(text[idx+len(" DESC "):])
		}
		return &InfoResult{Station: station, Kind: InfoKindDesc, Description: desc}, true
	}
	f := make([]string, 7)
	for i := range f {
		f[i] = "_"
	}
	for i := 0; i < 7 && i+2 < len(words); i++ {
		f[i] = words[i+2]
	}
	grid := parseNullStr(f[0])
	mins := parseNullInt(f[1])
	qsos := parseNullInt(f[2])
	incomplete := parseNullInt(f[3])
	points := parseNullInt(f[4])
	lat := parseNullFloat(f[5])
	lon := parseNullFloat(f[6])

	op := &Op{
		Callsign:    BaseCall(station),
		Station:     station,
		State:       "on_air",
		Grid:        grid,
		MinutesLeft: mins,
		QSOs:        qsos,
		Incomplete:  incomplete,
		Points:      points,
		Lat:         lat,
		Lon:         lon,
		HeardAt:     now.UTC(),
		Source:      "rf",
	}
	if mins != nil {
		exp := now.UTC().Add(time.Duration(*mins) * time.Minute)
		op.ExpiresAt = &exp
	}
	if (op.Lat == nil || op.Lon == nil) && grid != "" {
		if glat, glon, ok := GridToLatLon(grid); ok {
			op.Lat = &glat
			op.Lon = &glon
		}
	}
	return &InfoResult{Station: station, Kind: InfoKindOp, Op: op}, true
}

// RelayDE represents a relayed chaser message or host QSL from the OTA bot.
type RelayDE struct {
	Call  string
	Grid  string
	Text  string
	IsQSL bool
}

// ParseDE parses "DE <call> QSL <text>" or "DE <call> [grid] <text>".
func ParseDE(text string) (*RelayDE, bool) {
	words := strings.Fields(strings.TrimSpace(text))
	if len(words) < 2 || !strings.EqualFold(words[0], "DE") {
		return nil, false
	}
	call := strings.ToUpper(words[1])
	rest := words[2:]
	if len(rest) > 0 && strings.EqualFold(rest[0], "QSL") {
		return &RelayDE{
			Call:  call,
			Text:  strings.TrimSpace(strings.Join(rest[1:], " ")),
			IsQSL: true,
		}, true
	}
	grid := ""
	msgIdx := 0
	if len(rest) > 0 && gridRe.MatchString(strings.ToUpper(rest[0])) {
		grid = rest[0]
		msgIdx = 1
	}
	return &RelayDE{
		Call:  call,
		Grid:  grid,
		Text:  strings.TrimSpace(strings.Join(rest[msgIdx:], " ")),
		IsQSL: false,
	}, true
}

// ParseAward parses "You earned <award>!" from a bot message.
func ParseAward(text string) (string, bool) {
	m := awardRe.FindStringSubmatch(strings.TrimSpace(text))
	if len(m) < 2 {
		return "", false
	}
	return strings.TrimSpace(m[1]), true
}

// ParsePong parses "PONG heard on RF ..." or "PONG heard on APRS-IS ...".
func ParsePong(text string) (via string, echo string, ok bool) {
	m := pongRe.FindStringSubmatch(strings.TrimSpace(text))
	if len(m) < 2 {
		return "", "", false
	}
	via = strings.ToUpper(m[1])
	if len(m) > 2 {
		echo = strings.TrimSpace(m[2])
	}
	return via, echo, true
}

// GridToLatLon returns the center coordinates of a 4- or 6-character Maidenhead grid.
func GridToLatLon(grid string) (float64, float64, bool) {
	g := strings.ToUpper(strings.TrimSpace(grid))
	if !gridRe.MatchString(g) {
		return 0, 0, false
	}
	lon := float64(g[0]-'A')*20.0 - 180.0 + float64(g[2]-'0')*2.0
	lat := float64(g[1]-'A')*10.0 - 90.0 + float64(g[3]-'0')
	if len(g) >= 6 {
		lon += float64(g[4]-'A')/12.0 + 1.0/24.0
		lat += float64(g[5]-'A')/24.0 + 1.0/48.0
	} else {
		lon += 1.0
		lat += 0.5
	}
	return lat, lon, true
}

// LatLonToGrid encodes lat/lon into a 6-character Maidenhead locator.
func LatLonToGrid(lat, lon float64) string {
	if math.IsNaN(lat) || math.IsNaN(lon) || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return ""
	}
	adjLon := lon + 180.0
	adjLat := lat + 90.0
	if adjLon >= 360.0 {
		adjLon = 359.999999
	}
	if adjLat >= 180.0 {
		adjLat = 179.999999
	}
	fieldLon := int(adjLon / 20.0)
	fieldLat := int(adjLat / 10.0)
	sqLon := int(math.Mod(adjLon, 20.0) / 2.0)
	sqLat := int(math.Mod(adjLat, 10.0))
	subLon := int((adjLon - float64(fieldLon*20+sqLon*2)) * 12.0)
	subLat := int((adjLat - float64(fieldLat*10+sqLat)) * 24.0)
	return string([]byte{
		byte('A' + fieldLon),
		byte('A' + fieldLat),
		byte('0' + sqLon),
		byte('0' + sqLat),
		byte('a' + subLon),
		byte('a' + subLat),
	})
}

// HaversineKm returns the great-circle distance in kilometers between two coordinates.
func HaversineKm(lat1, lon1, lat2, lon2 float64) float64 {
	const earthRadiusKm = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180.0)*math.Cos(lat2*math.Pi/180.0)*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return math.Round(earthRadiusKm*c*10) / 10
}
