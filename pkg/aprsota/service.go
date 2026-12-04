package aprsota

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/chrissnell/graywolf/pkg/aprs"
	"github.com/chrissnell/graywolf/pkg/configstore"
	"github.com/chrissnell/graywolf/pkg/gps"
	"github.com/chrissnell/graywolf/pkg/messages"
)

const duplicateWindow = 30 * time.Second

// RateLimitError indicates a bot command is currently in a cooldown window.
type RateLimitError struct {
	Command string
	Wait    time.Duration
}

func (e *RateLimitError) Error() string {
	secs := int(math.Ceil(e.Wait.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return fmt.Sprintf("OTA bot rate limit for %s: wait %ds", e.Command, secs)
}

// MessageSender is the narrow outbound messaging interface needed by Service.
type MessageSender interface {
	SendMessage(ctx context.Context, req messages.SendMessageRequest) (*configstore.Message, error)
}

// PositionReader provides the local station's current position.
type PositionReader interface {
	Get() (gps.Fix, bool)
}

// BeaconLister lists configured beacons.
type BeaconLister interface {
	ListBeacons(ctx context.Context) ([]configstore.Beacon, error)
}

// BeaconSendFunc triggers an immediate transmission of a beacon by ID.
type BeaconSendFunc func(ctx context.Context, id uint32) error

// ServiceConfig configures a new APRS OTA Service.
type ServiceConfig struct {
	DB            *gorm.DB
	OurCall       func() string
	Position      PositionReader
	Beacons       BeaconLister
	BeaconSendNow BeaconSendFunc
	Logger        *slog.Logger
	Now           func() time.Time
}

// ConfigView is the safe, token-redacted configuration returned to the UI.
type ConfigView struct {
	HasToken   bool   `json:"has_token"`
	OTAUserID  string `json:"ota_user_id"`
	APIBaseURL string `json:"api_base_url"`
	DefaultVia string `json:"default_via"`
	AutoBeacon bool   `json:"auto_beacon"`
	BeaconID   uint32 `json:"beacon_id"`
}

// UpdateConfigRequest updates APRS OTA configuration.
type UpdateConfigRequest struct {
	APIToken   string `json:"api_token"`
	ClearToken bool   `json:"clear_token"`
	APIBaseURL string `json:"api_base_url"`
	DefaultVia string `json:"default_via"`
	AutoBeacon *bool  `json:"auto_beacon"`
	BeaconID   uint32 `json:"beacon_id"`
}

// SendCommandRequest describes an outbound command to the OTA bot.
type SendCommandRequest struct {
	Text string `json:"text"`
	Via  string `json:"via"`
}

// OpView enriches Op with local station distance and worked status.
type OpView struct {
	Op
	DistanceKm   *float64   `json:"distance_km,omitempty"`
	Worked       bool       `json:"worked"`
	LastWorkedAt *time.Time `json:"last_worked_at,omitempty"`
	ChasingThis  bool       `json:"chasing_this"`
}

// Snapshot is the complete APRS OTA state returned by GET /api/aprsota/state.
type Snapshot struct {
	OurCall         string         `json:"our_call"`
	State           *State         `json:"state"`
	Ops             []OpView       `json:"ops"`
	OpsUpdatedAt    *time.Time     `json:"ops_updated_at,omitempty"`
	OpsSource       string         `json:"ops_source"` // "none" | "rf" | "api" | "both"
	Feed            []FeedEntry    `json:"feed"`
	UnreadCount     int            `json:"unread_count"`
	Stats           Stats          `json:"stats"`
	Awards          []AwardEntry   `json:"awards"`
	Cooldowns       map[string]int `json:"cooldowns"`
	Config          ConfigView     `json:"config"`
	APILastSyncAt   *time.Time     `json:"api_last_sync_at,omitempty"`
	APILastError    string         `json:"api_last_error,omitempty"`
}

// Service coordinates APRS OTA protocol state, RF bot messaging, confirming beacons,
// local logbook persistence, and optional HTTP API enrichment.
type Service struct {
	store         *Store
	httpAPI       *HTTPClient
	ourCall       func() string
	position      PositionReader
	beacons       BeaconLister
	beaconSendNow BeaconSendFunc
	logger        *slog.Logger
	nowFn         func() time.Time

	mu            sync.Mutex
	msgSender     MessageSender
	limiter       *Limiter
	state         *State
	lastSeenAt    *time.Time
	rfOps         map[string]Op
	rfOpsHeardAt  time.Time
	apiOps        []Op
	apiNowAt      time.Time
	apiLastError  string
	recentInbound map[string]time.Time
	chaserGrids   map[string]string
	lastChaseVia  string

	// qsoMu makes the repeat-QSL check and the insert one step.
	qsoMu sync.Mutex
}

// NewService constructs an APRS OTA Service.
func NewService(cfg ServiceConfig) (*Service, error) {
	if cfg.DB == nil {
		return nil, errors.New("aprsota: DB is required")
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	ourCall := cfg.OurCall
	if ourCall == nil {
		ourCall = func() string { return "" }
	}

	store := NewStore(cfg.DB)
	now := nowFn()
	st, lastSeen, err := store.LoadState(context.Background(), now)
	if err != nil {
		return nil, fmt.Errorf("aprsota: load state: %w", err)
	}
	if _, err := store.GetConfig(context.Background()); err != nil {
		return nil, fmt.Errorf("aprsota: init config: %w", err)
	}

	return &Service{
		store:         store,
		httpAPI:       NewHTTPClient(),
		ourCall:       ourCall,
		position:      cfg.Position,
		beacons:       cfg.Beacons,
		beaconSendNow: cfg.BeaconSendNow,
		logger:        logger,
		nowFn:         nowFn,
		limiter:       NewLimiter(),
		state:         st,
		lastSeenAt:    lastSeen,
		rfOps:         make(map[string]Op),
		recentInbound: make(map[string]time.Time),
		chaserGrids:   make(map[string]string),
		lastChaseVia:  messages.FallbackPolicyISFallback,
	}, nil
}

// SetMessageSender binds the outbound messaging service after messages wiring completes.
func (s *Service) SetMessageSender(sender MessageSender) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgSender = sender
}

// SetHTTPClientForTest swaps the HTTPClient (used in unit tests).
func (s *Service) SetHTTPClientForTest(client *HTTPClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.httpAPI = client
}

// ObserveInboundMessage implements messages.InboundObserver.
func (s *Service) ObserveInboundMessage(ctx context.Context, pkt *aprs.DecodedAPRSPacket, source string, msg *aprs.Message) {
	if msg == nil || !IsBot(source) {
		return
	}
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return
	}

	now := s.nowFn()
	via := ""
	if pkt != nil {
		via = string(pkt.Direction)
	}

	s.mu.Lock()
	for k, t := range s.recentInbound {
		if now.Sub(t) > duplicateWindow {
			delete(s.recentInbound, k)
		}
	}
	if _, dup := s.recentInbound[text]; dup {
		s.mu.Unlock()
		return
	}
	s.recentInbound[text] = now

	s.readBotOpsLocked(text, now)
	me := s.ourCall()
	happened := s.state.Follow(text, now, me)
	stateCopy := s.cloneStateLocked()
	lastSeen := s.lastSeenAt

	var newQSO *QSOEntry
	if de, ok := ParseDE(text); ok {
		if happened == FollowQSL && de.IsQSL {
			grid := ""
			var opLat, opLon *float64
			for k, o := range s.rfOps {
				if BaseCall(k) == BaseCall(de.Call) {
					grid = o.Grid
					opLat = o.Lat
					opLon = o.Lon
					break
				}
			}
			newQSO = s.buildQSO("chase", de.Call, de.Text, grid, opLat, opLon, now)
			s.state.Worked[BaseCall(de.Call)] = now
		} else if !de.IsQSL && de.Grid != "" {
			s.chaserGrids[BaseCall(de.Call)] = de.Grid
		}
	}
	awaiting := s.state.AwaitingBeacon
	s.mu.Unlock()

	kind := "in"
	if IsMachineReply(text) {
		kind = "data"
	}
	_ = s.store.AppendFeed(ctx, &FeedEntry{
		Kind:      kind,
		FromCall:  BotCallsign,
		Text:      text,
		Via:       via,
		MsgID:     msg.MessageID,
		CreatedAt: now,
	})
	_ = s.store.SaveState(ctx, stateCopy, lastSeen)

	if newQSO != nil {
		_ = s.store.InsertQSO(ctx, newQSO)
	}
	if award, ok := ParseAward(text); ok {
		_, _ = s.store.InsertAward(ctx, award, now)
	}

	if happened == FollowBeacon && awaiting != "" {
		cfg, err := s.store.GetConfig(ctx)
		if err == nil && cfg.AutoBeacon {
			go func() {
				bctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if err := s.SendConfirmingBeacon(bctx, 0); err != nil {
					s.logger.Debug("aprsota auto-beacon skipped or failed", "error", err)
				}
			}()
		}
	}
}

func (s *Service) readBotOpsLocked(text string, now time.Time) {
	if idx := strings.Index(text, ": "); idx > 0 {
		head := strings.ToUpper(strings.TrimSpace(text[:idx]))
		rest := strings.TrimSpace(text[idx+2:])
		if op, ok := s.rfOps[head]; ok && rest != "" {
			op.Description = rest
			s.rfOps[head] = op
		}
	}
	if page, ok := ParseCQ(text, now); ok {
		if page.Number == 1 {
			s.rfOps = make(map[string]Op)
		}
		for _, op := range page.Items {
			s.rfOps[op.Station] = op
			s.state.OpHeard(op)
		}
		s.rfOpsHeardAt = now
		return
	}
	if strings.HasPrefix(strings.ToLower(text), "no ops on the air") {
		s.rfOps = make(map[string]Op)
		s.rfOpsHeardAt = now
		return
	}
	if info, ok := ParseInfo(text, now); ok {
		switch info.Kind {
		case InfoKindNil:
			delete(s.rfOps, info.Station)
			for k := range s.rfOps {
				if BaseCall(k) == BaseCall(info.Station) {
					delete(s.rfOps, k)
				}
			}
		case InfoKindDesc:
			op, exists := s.rfOps[info.Station]
			if !exists {
				op = Op{
					Callsign: BaseCall(info.Station),
					Station:  info.Station,
					State:    "on_air",
					HeardAt:  now,
					Source:   "rf",
				}
			}
			op.Description = info.Description
			s.rfOps[info.Station] = op
		case InfoKindOp:
			if info.Op != nil {
				if old, exists := s.rfOps[info.Station]; exists && info.Op.Description == "" {
					info.Op.Description = old.Description
				}
				s.rfOps[info.Station] = *info.Op
				s.state.OpHeard(*info.Op)
			}
		}
	}
}

// SendCommand validates and transmits an APRS message to the OTA bot.
func (s *Service) SendCommand(ctx context.Context, req SendCommandRequest) (*FeedEntry, error) {
	text := strings.Join(strings.Fields(req.Text), " ")
	if text == "" {
		return nil, errors.New("command text is required")
	}
	if len(text) > messages.DefaultMaxMessageText {
		return nil, fmt.Errorf("command exceeds %d character APRS limit", messages.DefaultMaxMessageText)
	}
	ourCall := strings.ToUpper(strings.TrimSpace(s.ourCall()))
	if ourCall == "" || BaseCall(ourCall) == "N0CALL" {
		return nil, errors.New("configure your station callsign before messaging OTA")
	}

	cmd := CommandOf(text)
	now := s.nowFn()

	s.mu.Lock()
	sender := s.msgSender
	if wait := s.limiter.Wait(cmd, now); wait > 0 {
		s.mu.Unlock()
		return nil, &RateLimitError{Command: cmd, Wait: wait}
	}
	s.mu.Unlock()

	if sender == nil {
		return nil, errors.New("messages service is not available")
	}

	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	via := strings.TrimSpace(req.Via)
	if via == "" {
		via = cfg.DefaultVia
	}
	via = messages.NormalizeFallbackPolicy(via)
	if IsRFOnlyCommand(cmd) {
		via = messages.FallbackPolicyRFOnly
	}

	msgRow, err := sender.SendMessage(ctx, messages.SendMessageRequest{
		To:                     BotCallsign,
		Text:                   text,
		OurCall:                ourCall,
		ThreadKind:             messages.ThreadKindDM,
		FallbackPolicyOverride: via,
	})
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	s.limiter.Note(cmd, now)
	if cmd == "CHASE" {
		s.lastChaseVia = via
	}
	if cmd == "HOST" {
		words := strings.Fields(text)
		if len(words) > 1 {
			s.state.HostDescription = strings.Join(words[1:], " ")
		}
	}
	var hostQSO *QSOEntry
	var opStart time.Time
	if cmd == "QSL" {
		words := strings.Fields(text)
		target, said := "", ""
		if strings.HasPrefix(text, "@") && len(words) > 1 && strings.EqualFold(words[1], "QSL") {
			target = strings.TrimPrefix(words[0], "@")
			said = strings.Join(words[2:], " ")
		} else if len(words) > 1 {
			target = strings.TrimPrefix(words[1], "@")
			said = strings.Join(words[2:], " ")
		}
		if target != "" {
			targetUpper := strings.ToUpper(target)
			filtered := s.state.Chasers[:0]
			for _, c := range s.state.Chasers {
				if BaseCall(c) != BaseCall(targetUpper) {
					filtered = append(filtered, c)
				}
			}
			s.state.Chasers = filtered
			grid := s.chaserGrids[BaseCall(targetUpper)]
			hostQSO = s.buildQSO("host", targetUpper, said, grid, nil, nil, now)
			opStart = s.opStartLocked(now)
		}
	}
	stateCopy := s.cloneStateLocked()
	lastSeen := s.lastSeenAt
	s.mu.Unlock()

	_ = s.store.SaveState(ctx, stateCopy, lastSeen)
	if hostQSO != nil {
		_ = s.logHostQSO(ctx, hostQSO, opStart)
	}

	entry := &FeedEntry{
		Kind:      "out",
		FromCall:  ourCall,
		Text:      msgRow.Text,
		Via:       via,
		MsgID:     msgRow.MsgID,
		CreatedAt: now,
	}
	_ = s.store.AppendFeed(ctx, entry)
	return entry, nil
}

// SendConfirmingBeacon triggers a beacon for an active HOST or CHASE prompt.
func (s *Service) SendConfirmingBeacon(ctx context.Context, beaconID uint32) error {
	if s.beaconSendNow == nil || s.beacons == nil {
		return errors.New("beacon scheduler is not available")
	}
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return err
	}
	beacons, err := s.beacons.ListBeacons(ctx)
	if err != nil {
		return err
	}

	s.mu.Lock()
	why := s.state.AwaitingBeacon
	s.mu.Unlock()

	targetID := beaconID
	if targetID == 0 {
		targetID = cfg.BeaconID
	}

	var chosen *configstore.Beacon
	for i := range beacons {
		b := &beacons[i]
		if targetID != 0 && b.ID == targetID {
			chosen = b
			break
		}
	}
	if chosen == nil {
		// Pick first enabled position/tracker beacon, preferring RF-capable when hosting.
		for i := range beacons {
			b := &beacons[i]
			if !b.Enabled || (b.Type != "position" && b.Type != "tracker") {
				continue
			}
			if why == "HOST" && b.SendPath == "is_only" {
				continue
			}
			chosen = b
			break
		}
	}
	if chosen == nil {
		for i := range beacons {
			b := &beacons[i]
			if b.Enabled {
				chosen = b
				break
			}
		}
	}
	if chosen == nil {
		return errors.New("no enabled beacon configured")
	}
	if why == "HOST" && chosen.SendPath == "is_only" {
		return errors.New("HOST confirming beacon must transmit on RF (selected beacon is APRS-IS only)")
	}

	if err := s.beaconSendNow(ctx, chosen.ID); err != nil {
		_ = s.store.AppendFeed(ctx, &FeedEntry{
			Kind:      "note",
			FromCall:  s.ourCall(),
			Text:      fmt.Sprintf("Confirming beacon failed: %v", err),
			CreatedAt: s.nowFn(),
		})
		return err
	}

	noteText := "Confirming position beacon sent"
	if why != "" {
		noteText = fmt.Sprintf("Confirming %s position beacon sent", why)
	}
	_ = s.store.AppendFeed(ctx, &FeedEntry{
		Kind:      "note",
		FromCall:  s.ourCall(),
		Text:      noteText,
		CreatedAt: s.nowFn(),
	})
	return nil
}

// RefreshNow polls GET /api/v1/now if an HTTP API token is configured.
func (s *Service) RefreshNow(ctx context.Context) (*Snapshot, error) {
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.APIToken) == "" {
		return nil, ErrNoToken
	}

	resp, err := s.httpAPI.GetNow(ctx, cfg.APIBaseURL, cfg.APIToken, cfg.OTAUserID)
	now := s.nowFn()

	s.mu.Lock()
	if err != nil {
		s.apiLastError = err.Error()
		s.mu.Unlock()
		return nil, err
	}
	s.apiOps = resp.OnAir
	s.apiNowAt = now
	s.apiLastError = ""
	for _, op := range resp.OnAir {
		o := op
		o.HeardAt = now
		o.Source = "api"
		s.state.OpHeard(o)
	}
	s.mu.Unlock()

	return s.Snapshot(ctx)
}

// Snapshot builds the complete current APRS OTA view for the UI.
func (s *Service) Snapshot(ctx context.Context) (*Snapshot, error) {
	now := s.nowFn()
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	qsos, err := s.store.ListQSOs(ctx, 0)
	if err != nil {
		return nil, err
	}
	awards, err := s.store.ListAwards(ctx)
	if err != nil {
		return nil, err
	}
	feed, err := s.store.ListFeed(ctx, 120)
	if err != nil {
		return nil, err
	}

	var hereLat, hereLon *float64
	if s.position != nil {
		if fix, ok := s.position.Get(); ok {
			hereLat = &fix.Latitude
			hereLon = &fix.Longitude
		}
	}

	s.mu.Lock()
	s.state.Expire(now)
	stateCopy := s.cloneStateLocked()
	lastSeen := s.lastSeenAt
	rfMap := make(map[string]Op, len(s.rfOps))
	for k, v := range s.rfOps {
		rfMap[k] = v
	}
	apiSlice := append([]Op(nil), s.apiOps...)
	rfHeardAt := s.rfOpsHeardAt
	apiNowAt := s.apiNowAt
	apiErr := s.apiLastError
	cooldowns := s.limiter.Cooldowns(now)
	s.mu.Unlock()

	unread, _ := s.store.CountUnread(ctx, lastSeen)

	merged := make(map[string]Op)
	for _, op := range apiSlice {
		op.Source = "api"
		if op.Position != nil {
			lat, lon := op.Position.Lat, op.Position.Lon
			op.Lat = &lat
			op.Lon = &lon
		} else if op.Grid != "" {
			if lat, lon, ok := GridToLatLon(op.Grid); ok {
				op.Lat = &lat
				op.Lon = &lon
			}
		}
		if op.HeardAt.IsZero() {
			op.HeardAt = apiNowAt
		}
		merged[strings.ToUpper(op.Station)] = op
	}
	for k, rfOp := range rfMap {
		if existing, ok := merged[k]; ok {
			existing.Source = "both"
			if rfOp.HeardAt.After(apiNowAt) {
				if rfOp.QSOs != nil {
					existing.QSOs = rfOp.QSOs
				}
				if rfOp.Incomplete != nil {
					existing.Incomplete = rfOp.Incomplete
				}
				if rfOp.Points != nil {
					existing.Points = rfOp.Points
				}
				if rfOp.MinutesLeft != nil {
					existing.MinutesLeft = rfOp.MinutesLeft
					existing.HeardAt = rfOp.HeardAt
					exp := rfOp.HeardAt.Add(time.Duration(*rfOp.MinutesLeft) * time.Minute)
					existing.ExpiresAt = &exp
				}
				if rfOp.Description != "" {
					existing.Description = rfOp.Description
				}
			}
			merged[k] = existing
		} else {
			merged[k] = rfOp
		}
	}

	var ops []OpView
	for _, op := range merged {
		rem := op.RemainingMinutes(now)
		if rem != nil && *rem == 0 {
			continue
		}
		op.MinutesLeft = rem
		worked := stateCopy.HasWorked(op.Station, now, &op)
		var lastWorked *time.Time
		if !worked {
			lastWorked, _ = s.store.LastChaseWorkedAt(ctx, op.Station)
		}
		var dist *float64
		if hereLat != nil && hereLon != nil && op.Lat != nil && op.Lon != nil {
			d := HaversineKm(*hereLat, *hereLon, *op.Lat, *op.Lon)
			dist = &d
		}
		chasingThis := stateCopy.Chasing != "" && BaseCall(op.Station) == BaseCall(stateCopy.Chasing)
		ops = append(ops, OpView{
			Op:           op,
			DistanceKm:   dist,
			Worked:       worked,
			LastWorkedAt: lastWorked,
			ChasingThis:  chasingThis,
		})
	}

	sort.Slice(ops, func(i, j int) bool {
		if ops[i].Worked != ops[j].Worked {
			return !ops[i].Worked
		}
		li, lj := ops[i].MinutesLeft, ops[j].MinutesLeft
		if (li == nil) != (lj == nil) {
			return li != nil
		}
		if li != nil && lj != nil && *li != *lj {
			return *li < *lj
		}
		return ops[i].Station < ops[j].Station
	})

	opsSource := "none"
	var opsUpdatedAt *time.Time
	hasRF := !rfHeardAt.IsZero()
	hasAPI := !apiNowAt.IsZero()
	switch {
	case hasRF && hasAPI:
		opsSource = "both"
		if apiNowAt.After(rfHeardAt) {
			opsUpdatedAt = &apiNowAt
		} else {
			opsUpdatedAt = &rfHeardAt
		}
	case hasAPI:
		opsSource = "api"
		opsUpdatedAt = &apiNowAt
	case hasRF:
		opsSource = "rf"
		opsUpdatedAt = &rfHeardAt
	}

	var apiLastSync *time.Time
	if !apiNowAt.IsZero() {
		apiLastSync = &apiNowAt
	}

	return &Snapshot{
		OurCall:       strings.ToUpper(strings.TrimSpace(s.ourCall())),
		State:         stateCopy,
		Ops:           ops,
		OpsUpdatedAt:  opsUpdatedAt,
		OpsSource:     opsSource,
		Feed:          feed,
		UnreadCount:   unread,
		Stats:         ComputeStats(qsos, now),
		Awards:        awards,
		Cooldowns:     cooldowns,
		Config:        configViewFromModel(cfg),
		APILastSyncAt: apiLastSync,
		APILastError:  apiErr,
	}, nil
}

// MarkRead clears the unread bot reply count.
func (s *Service) MarkRead(ctx context.Context) error {
	now := s.nowFn()
	s.mu.Lock()
	s.lastSeenAt = &now
	s.mu.Unlock()
	return s.store.MarkRead(ctx, now)
}

// ListQSOs returns logged QSOs and aggregate stats.
func (s *Service) ListQSOs(ctx context.Context) ([]QSOEntry, Stats, error) {
	qsos, err := s.store.ListQSOs(ctx, 0)
	if err != nil {
		return nil, Stats{}, err
	}
	return qsos, ComputeStats(qsos, s.nowFn()), nil
}

// ExportADIF exports the local QSO logbook as ADIF 3.1.4.
func (s *Service) ExportADIF(ctx context.Context, band, version string) (string, error) {
	qsos, err := s.store.ListQSOs(ctx, 0)
	if err != nil {
		return "", err
	}
	return ExportADIF(qsos, s.ourCall(), "graywolf", version, band), nil
}

// GetConfig returns the redacted ConfigView.
func (s *Service) GetConfig(ctx context.Context) (ConfigView, error) {
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return ConfigView{}, err
	}
	return configViewFromModel(cfg), nil
}

// UpdateConfig persists operator preferences and optional API token.
func (s *Service) UpdateConfig(ctx context.Context, req UpdateConfigRequest) (ConfigView, error) {
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return ConfigView{}, err
	}
	tokenChanged := false
	if req.ClearToken {
		cfg.APIToken = ""
		tokenChanged = true
	} else if tok := strings.TrimSpace(req.APIToken); tok != "" {
		cfg.APIToken = tok
		tokenChanged = true
	}
	if base := strings.TrimRight(strings.TrimSpace(req.APIBaseURL), "/"); base != "" {
		cfg.APIBaseURL = base
	}
	if req.DefaultVia != "" {
		cfg.DefaultVia = messages.NormalizeFallbackPolicy(req.DefaultVia)
	}
	if req.AutoBeacon != nil {
		cfg.AutoBeacon = *req.AutoBeacon
	}
	cfg.BeaconID = req.BeaconID

	if err := s.store.SaveConfig(ctx, cfg); err != nil {
		return ConfigView{}, err
	}
	if tokenChanged {
		s.httpAPI.ClearCache()
		s.mu.Lock()
		s.apiLastError = ""
		if cfg.APIToken == "" {
			s.apiOps = nil
			s.apiNowAt = time.Time{}
		}
		s.mu.Unlock()
	}
	return configViewFromModel(cfg), nil
}

// ValidateToken verifies a supplied or stored API token against GET /api/v1/client.
func (s *Service) ValidateToken(ctx context.Context, tokenOverride string) (*ClientInfo, error) {
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	tok := strings.TrimSpace(tokenOverride)
	if tok == "" {
		tok = cfg.APIToken
	}
	return s.httpAPI.ValidateClient(ctx, cfg.APIBaseURL, tok, cfg.OTAUserID)
}

// ListPlans proxies GET /api/v1/plans.
func (s *Service) ListPlans(ctx context.Context, page, perPage int) (*PlanPage, error) {
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	return s.httpAPI.ListPlans(ctx, cfg.APIBaseURL, cfg.APIToken, cfg.OTAUserID, page, perPage)
}

// ListRecentOps proxies GET /api/v1/ops?state=ended.
func (s *Service) ListRecentOps(ctx context.Context, page, perPage int) (*OpPage, error) {
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	return s.httpAPI.ListOps(ctx, cfg.APIBaseURL, cfg.APIToken, cfg.OTAUserID, "ended", page, perPage)
}

// GetOperator proxies GET /api/v1/operators/{callsign}.
func (s *Service) GetOperator(ctx context.Context, callsign string) (*OperatorProfile, error) {
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	return s.httpAPI.GetOperator(ctx, cfg.APIBaseURL, cfg.APIToken, cfg.OTAUserID, callsign)
}

// GetOperatorScoreboard proxies GET /api/v1/operators/{callsign}/scoreboard.
func (s *Service) GetOperatorScoreboard(ctx context.Context, callsign string) (*Scoreboard, error) {
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	return s.httpAPI.GetOperatorScoreboard(ctx, cfg.APIBaseURL, cfg.APIToken, cfg.OTAUserID, callsign)
}

// GetOperatorOp proxies GET /api/v1/operators/{callsign}/ops/{number}.
func (s *Service) GetOperatorOp(ctx context.Context, callsign string, number int) (*OpDetail, error) {
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	return s.httpAPI.GetOperatorOp(ctx, cfg.APIBaseURL, cfg.APIToken, cfg.OTAUserID, callsign, number)
}

func (s *Service) buildQSO(role, station, text, grid string, opLat, opLon *float64, now time.Time) *QSOEntry {
	var hereLat, hereLon *float64
	myGrid := ""
	if s.position != nil {
		if fix, ok := s.position.Get(); ok {
			hereLat = &fix.Latitude
			hereLon = &fix.Longitude
			myGrid = LatLonToGrid(fix.Latitude, fix.Longitude)
		}
	}
	if (opLat == nil || opLon == nil) && grid != "" {
		if glat, glon, ok := GridToLatLon(grid); ok {
			opLat = &glat
			opLon = &glon
		}
	}
	var distKm *float64
	if hereLat != nil && hereLon != nil && opLat != nil && opLon != nil {
		d := HaversineKm(*hereLat, *hereLon, *opLat, *opLon)
		distKm = &d
	}
	return &QSOEntry{
		Role:       role,
		Station:    strings.ToUpper(strings.TrimSpace(station)),
		BaseCall:   BaseCall(station),
		Grid:       grid,
		MyGrid:     myGrid,
		DistanceKm: distKm,
		Text:       strings.TrimSpace(text),
		WorkedAt:   now.UTC(),
	}
}

// opStartLocked returns when the op being hosted began. If the bot's "on the
// air" reply was never heard, it reaches back the longest an op can run.
func (s *Service) opStartLocked(now time.Time) time.Time {
	if s.state.Hosting && s.state.HostStartedAt != nil {
		return *s.state.HostStartedAt
	}
	return now.Add(-time.Duration(MaxOpMinutes) * time.Minute)
}

// logHostQSO records a chaser we QSLed, once per op: sending the QSL again
// repeats the transmission, not the contact.
func (s *Service) logHostQSO(ctx context.Context, q *QSOEntry, opStart time.Time) error {
	s.qsoMu.Lock()
	defer s.qsoMu.Unlock()
	last, err := s.store.LastHostWorkedAt(ctx, q.Station)
	if err != nil {
		return err
	}
	if last != nil && !last.Before(opStart) {
		return nil
	}
	return s.store.InsertQSO(ctx, q)
}

func (s *Service) cloneStateLocked() *State {
	cp := *s.state
	cp.Chasers = append([]string(nil), s.state.Chasers...)
	cp.Worked = make(map[string]time.Time, len(s.state.Worked))
	for k, v := range s.state.Worked {
		cp.Worked[k] = v
	}
	cp.OpEnd = make(map[string]time.Time, len(s.state.OpEnd))
	for k, v := range s.state.OpEnd {
		cp.OpEnd[k] = v
	}
	cp.OpSince = make(map[string]time.Time, len(s.state.OpSince))
	for k, v := range s.state.OpSince {
		cp.OpSince[k] = v
	}
	return &cp
}

func configViewFromModel(c *Config) ConfigView {
	return ConfigView{
		HasToken:   strings.TrimSpace(c.APIToken) != "",
		OTAUserID:  c.OTAUserID,
		APIBaseURL: c.APIBaseURL,
		DefaultVia: c.DefaultVia,
		AutoBeacon: c.AutoBeacon,
		BeaconID:   c.BeaconID,
	}
}
