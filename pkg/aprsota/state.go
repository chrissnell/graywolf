package aprsota

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	minutesLeftRe  = regexp.MustCompile(`(?i)off the air in (\d+)`)
	minLeftShortRe = regexp.MustCompile(`(?i)(\d+) min left`)
)

// Reference is an optional POTA/SOTA reference attached to an op.
type Reference struct {
	Kind string `json:"kind"`
	Code string `json:"code"`
}

// Country is the resolved country for an op's position.
type Country struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Water is an optional body of water for an op's position.
type Water struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// Op represents an on-air or ended APRS OTA operation.
type Op struct {
	Callsign     string     `json:"callsign"`
	Station      string     `json:"station"`
	Number       *int       `json:"number,omitempty"`
	State        string     `json:"state"`
	Description  string     `json:"description"`
	Reference    *Reference `json:"reference,omitempty"`
	Grid         string     `json:"grid"`
	Position     *Position  `json:"position,omitempty"`
	Country      *Country   `json:"country,omitempty"`
	Water        *Water     `json:"water,omitempty"`
	OnAirAt      *time.Time `json:"on_air_at,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	EndReason    string     `json:"end_reason,omitempty"`
	Signoff      string     `json:"signoff,omitempty"`
	MinutesLeft  *int       `json:"minutes_left,omitempty"`
	QSOs         *int       `json:"qsos,omitempty"`
	Incomplete   *int       `json:"incomplete,omitempty"`
	Points       *int       `json:"points,omitempty"`
	Lat          *float64   `json:"lat,omitempty"`
	Lon          *float64   `json:"lon,omitempty"`
	URL          string     `json:"url,omitempty"`
	CardImageURL string     `json:"card_image_url,omitempty"`
	HeardAt      time.Time  `json:"heard_at"`
	Source       string     `json:"source"`
}

// Position holds decimal degree coordinates.
type Position struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// RemainingMinutes returns whole minutes remaining relative to now, or nil if unknown.
func (o *Op) RemainingMinutes(now time.Time) *int {
	if o.ExpiresAt != nil {
		rem := int(o.ExpiresAt.Sub(now) / time.Minute)
		if rem < 0 {
			rem = 0
		}
		return &rem
	}
	if o.MinutesLeft != nil {
		elapsed := int(now.Sub(o.HeardAt) / time.Minute)
		if elapsed < 0 {
			elapsed = 0
		}
		rem := *o.MinutesLeft - elapsed
		if rem < 0 {
			rem = 0
		}
		return &rem
	}
	return nil
}

// EndTime returns the estimated end timestamp for this op, if known.
func (o *Op) EndTime() (time.Time, bool) {
	if o.ExpiresAt != nil {
		return *o.ExpiresAt, true
	}
	if o.MinutesLeft != nil && !o.HeardAt.IsZero() {
		return o.HeardAt.Add(time.Duration(*o.MinutesLeft) * time.Minute), true
	}
	return time.Time{}, false
}

// EffectiveURL returns the canonical aprsota.org URL for this op/operator.
func (o *Op) EffectiveURL() string {
	if o.URL != "" {
		return o.URL
	}
	return DefaultAPIBaseURL + "/" + BaseCall(o.Station)
}

// FollowEvent describes what a bot message changed in State.
type FollowEvent string

const (
	FollowNone    FollowEvent = ""
	FollowBeacon  FollowEvent = "beacon"
	FollowOnAir   FollowEvent = "on_air"
	FollowOffAir  FollowEvent = "off_air"
	FollowChasing FollowEvent = "chasing"
	FollowChaser  FollowEvent = "chaser"
	FollowQSL     FollowEvent = "qsl"
	FollowChasers FollowEvent = "chasers"
	FollowTime    FollowEvent = "time"
	FollowPong    FollowEvent = "pong"
)

// State tracks the local operator's APRS OTA hosting/chasing session.
type State struct {
	Hosting         bool                 `json:"hosting"`
	HostStartedAt   *time.Time           `json:"host_started_at,omitempty"`
	HostUntil       *time.Time           `json:"host_until,omitempty"`
	HostDescription string               `json:"host_description"`
	Chasing         string               `json:"chasing"`
	ChasingSince    *time.Time           `json:"chasing_since,omitempty"`
	AwaitingBeacon  string               `json:"awaiting_beacon"`
	Chasers         []string             `json:"chasers"`
	Worked          map[string]time.Time `json:"worked"`
	OpEnd           map[string]time.Time `json:"op_end"`
	OpSince         map[string]time.Time `json:"op_since"`
}

// NewState initializes an empty State.
func NewState() *State {
	return &State{
		Worked:  make(map[string]time.Time),
		OpEnd:   make(map[string]time.Time),
		OpSince: make(map[string]time.Time),
	}
}

// ensureMaps guarantees maps are non-nil.
func (s *State) ensureMaps() {
	if s.Worked == nil {
		s.Worked = make(map[string]time.Time)
	}
	if s.OpEnd == nil {
		s.OpEnd = make(map[string]time.Time)
	}
	if s.OpSince == nil {
		s.OpSince = make(map[string]time.Time)
	}
}

// OpHeard records when a host's op is expected to end so HasWorked can distinguish
// consecutive ops by the same host.
func (s *State) OpHeard(op Op) {
	s.ensureMaps()
	end, ok := op.EndTime()
	if !ok {
		return
	}
	key := BaseCall(op.Station)
	if last, exists := s.OpEnd[key]; exists {
		if op.HeardAt.After(last) && end.Sub(last) >= time.Duration(MaxOpMinutes-OpMinutes-1)*time.Minute {
			s.OpSince[key] = last
		}
	}
	s.OpEnd[key] = end
}

// HasWorked reports whether we already received a QSL from station's current op.
func (s *State) HasWorked(station string, now time.Time, op *Op) bool {
	s.ensureMaps()
	key := BaseCall(station)
	when, ok := s.Worked[key]
	if !ok {
		return false
	}
	var end time.Time
	var hasEnd bool
	if op != nil {
		end, hasEnd = op.EndTime()
	}
	if !hasEnd {
		return now.Sub(when) < time.Duration(MaxOpMinutes)*time.Minute
	}
	if when.Before(end.Add(-time.Duration(MaxOpMinutes) * time.Minute)) {
		return false
	}
	if !when.Before(end.Add(-time.Duration(OpMinutes) * time.Minute)) {
		return true
	}
	if since, ok := s.OpSince[key]; ok {
		return !when.Before(since)
	}
	return true
}

// Expire clears stale chasing/hosting state whose window has elapsed.
func (s *State) Expire(now time.Time) bool {
	s.ensureMaps()
	changed := false
	if s.Hosting && s.HostUntil != nil && !s.HostUntil.After(now) {
		s.Hosting = false
		s.HostUntil = nil
		s.HostStartedAt = nil
		s.HostDescription = ""
		s.Chasers = nil
		if s.AwaitingBeacon == "HOST" {
			s.AwaitingBeacon = ""
		}
		changed = true
	}
	if s.Chasing != "" {
		key := BaseCall(s.Chasing)
		end, hasEnd := s.OpEnd[key]
		since := now
		if s.ChasingSince != nil {
			since = *s.ChasingSince
		}
		if (hasEnd && since.Before(end) && end.Before(now)) || now.Sub(since) > time.Duration(MaxOpMinutes)*time.Minute {
			s.Chasing = ""
			s.ChasingSince = nil
			changed = true
		}
	}
	return changed
}

// Follow applies an inbound message from the OTA bot to s and returns the event kind.
func (s *State) Follow(text string, now time.Time, me string) FollowEvent {
	s.ensureMaps()
	t := strings.TrimSpace(text)
	low := strings.ToLower(t)
	now = now.UTC()

	if strings.HasPrefix(low, BeaconPromptPrefix) {
		if strings.HasSuffix(low, "go on the air") {
			s.AwaitingBeacon = "HOST"
		} else {
			s.AwaitingBeacon = "CHASE"
		}
		return FollowBeacon
	}

	meLower := strings.ToLower(strings.TrimSpace(me))
	if meLower != "" && strings.HasPrefix(low, meLower+" is on the air") {
		until := now.Add(time.Duration(OpMinutes) * time.Minute)
		s.Hosting = true
		s.HostStartedAt = &now
		s.HostUntil = &until
		s.Chasers = nil
		s.AwaitingBeacon = ""
		return FollowOnAir
	}

	if strings.HasPrefix(low, "op complete") {
		s.Hosting = false
		s.HostUntil = nil
		s.HostStartedAt = nil
		s.HostDescription = ""
		s.Chasers = nil
		s.AwaitingBeacon = ""
		return FollowOffAir
	}

	if strings.HasPrefix(low, "now chasing ") {
		words := strings.Fields(t)
		if len(words) >= 3 {
			s.Chasing = strings.TrimRight(strings.ToUpper(words[2]), ".,;:!")
			s.ChasingSince = &now
			s.AwaitingBeacon = ""
			return FollowChasing
		}
	}

	if strings.HasPrefix(low, "no beacon") || strings.HasPrefix(low, "beacons arrived") || strings.HasPrefix(low, "beacons had") {
		s.AwaitingBeacon = ""
		return FollowNone
	}

	if strings.HasPrefix(low, "staying on the air") || strings.HasPrefix(low, "at the 2 hour max") {
		if m := minutesLeftRe.FindStringSubmatch(t); len(m) == 2 {
			if mins, err := strconv.Atoi(m[1]); err == nil {
				until := now.Add(time.Duration(mins) * time.Minute)
				s.HostUntil = &until
			}
		}
		return FollowTime
	}

	if strings.HasPrefix(low, "time! ") {
		words := strings.Fields(t)
		if len(words) > 1 {
			if mins, err := strconv.Atoi(words[1]); err == nil {
				until := now.Add(time.Duration(mins) * time.Minute)
				s.HostUntil = &until
			}
		}
		return FollowTime
	}

	if strings.HasPrefix(low, "chasers! ") {
		if page, ok := ParseChasers(t); ok {
			if page.Number == 1 {
				s.Chasers = page.Items
			} else {
				s.Chasers = append(s.Chasers, page.Items...)
			}
		}
		return FollowChasers
	}

	if strings.HasPrefix(low, "no one is waiting") {
		s.Chasers = nil
		return FollowChasers
	}

	if strings.HasPrefix(low, "done needs an op") ||
		strings.HasPrefix(low, "stay needs an op") ||
		strings.HasPrefix(low, "chasers needs an op") ||
		strings.HasPrefix(low, "qsl needs an op") {
		s.Hosting = false
		s.HostUntil = nil
		s.Chasers = nil
		return FollowOffAir
	}

	if strings.HasSuffix(low, "went off the air. send cq to find another op.") && s.Chasing != "" {
		words := strings.Fields(t)
		if len(words) > 0 && BaseCall(words[0]) == BaseCall(s.Chasing) {
			s.Chasing = ""
			s.ChasingSince = nil
		}
		return FollowChasing
	}

	if _, _, ok := ParsePong(t); ok {
		return FollowPong
	}

	if de, ok := ParseDE(t); ok {
		if de.IsQSL {
			s.Worked[BaseCall(de.Call)] = now
			if s.Chasing != "" && BaseCall(de.Call) == BaseCall(s.Chasing) {
				s.Chasing = ""
				s.ChasingSince = nil
			}
			return FollowQSL
		}
		if s.Hosting {
			found := false
			for _, c := range s.Chasers {
				if c == de.Call {
					found = true
					break
				}
			}
			if !found {
				s.Chasers = append(s.Chasers, de.Call)
			}
		}
		return FollowChaser
	}

	if s.Hosting && strings.Contains(low, "chasing") {
		if m := minLeftShortRe.FindStringSubmatch(t); len(m) == 2 {
			if mins, err := strconv.Atoi(m[1]); err == nil {
				until := now.Add(time.Duration(mins) * time.Minute)
				s.HostUntil = &until
			}
		}
		return FollowTime
	}

	return FollowNone
}
