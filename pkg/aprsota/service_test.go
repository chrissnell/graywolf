package aprsota

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/chrissnell/graywolf/pkg/aprs"
	"github.com/chrissnell/graywolf/pkg/configstore"
	"github.com/chrissnell/graywolf/pkg/gps"
	"github.com/chrissnell/graywolf/pkg/messages"
)

type fakeMsgSender struct {
	mu   sync.Mutex
	sent []messages.SendMessageRequest
}

func (f *fakeMsgSender) SendMessage(_ context.Context, req messages.SendMessageRequest) (*configstore.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, req)
	return &configstore.Message{
		ToCall: req.To,
		Text:   req.Text,
		MsgID:  "m1",
	}, nil
}

type fakeBeaconStore struct {
	beacons []configstore.Beacon
}

func (f *fakeBeaconStore) ListBeacons(_ context.Context) ([]configstore.Beacon, error) {
	return f.beacons, nil
}

type fakePosReader struct {
	fix gps.Fix
	ok  bool
}

func (f fakePosReader) Get() (gps.Fix, bool) { return f.fix, f.ok }

func openTestOTADB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	stmts := []string{
		`CREATE TABLE aprs_ota_config (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			api_token TEXT NOT NULL DEFAULT '',
			ota_user_id TEXT NOT NULL DEFAULT '',
			api_base_url TEXT NOT NULL DEFAULT 'https://aprsota.org',
			default_via TEXT NOT NULL DEFAULT 'is_fallback',
			auto_beacon INTEGER NOT NULL DEFAULT 1,
			beacon_id INTEGER NOT NULL DEFAULT 0,
			updated_at DATETIME NOT NULL
		)`,
		`CREATE TABLE aprs_ota_state (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			hosting INTEGER NOT NULL DEFAULT 0,
			host_started_at DATETIME,
			host_until DATETIME,
			host_description TEXT NOT NULL DEFAULT '',
			chasing TEXT NOT NULL DEFAULT '',
			chasing_since DATETIME,
			awaiting_beacon TEXT NOT NULL DEFAULT '',
			chasers_json TEXT NOT NULL DEFAULT '[]',
			worked_json TEXT NOT NULL DEFAULT '{}',
			op_end_json TEXT NOT NULL DEFAULT '{}',
			op_since_json TEXT NOT NULL DEFAULT '{}',
			last_seen_at DATETIME,
			updated_at DATETIME NOT NULL
		)`,
		`CREATE TABLE aprs_ota_qsos (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			role TEXT NOT NULL,
			station TEXT NOT NULL,
			base_call TEXT NOT NULL,
			grid TEXT NOT NULL DEFAULT '',
			my_grid TEXT NOT NULL DEFAULT '',
			distance_km REAL,
			text TEXT NOT NULL DEFAULT '',
			worked_at DATETIME NOT NULL,
			created_at DATETIME NOT NULL
		)`,
		`CREATE TABLE aprs_ota_awards (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			earned_at DATETIME NOT NULL
		)`,
		`CREATE TABLE aprs_ota_feed (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL,
			from_call TEXT NOT NULL DEFAULT '',
			text TEXT NOT NULL DEFAULT '',
			via TEXT NOT NULL DEFAULT '',
			msg_id TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL
		)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return db
}

func TestServiceHostAndChaseEndToEnd(t *testing.T) {
	now := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC)
	db := openTestOTADB(t)
	sender := &fakeMsgSender{}
	sentBeaconIDs := make(chan uint32, 4)

	svc, err := NewService(ServiceConfig{
		DB:       db,
		OurCall:  func() string { return "KV4S-7" },
		Position: fakePosReader{fix: gps.Fix{Latitude: 33.52, Longitude: -86.80}, ok: true},
		Beacons: &fakeBeaconStore{beacons: []configstore.Beacon{
			{ID: 1, Type: "position", Enabled: true, SendPath: "rf_only"},
		}},
		BeaconSendNow: func(_ context.Context, id uint32) error {
			sentBeaconIDs <- id
			return nil
		},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	svc.SetMessageSender(sender)

	// 1. HOST forces rf_only even if caller asks for is_only.
	if _, err := svc.SendCommand(context.Background(), SendCommandRequest{
		Text: "HOST Oak Mountain",
		Via:  messages.FallbackPolicyISOnly,
	}); err != nil {
		t.Fatalf("SendCommand HOST: %v", err)
	}
	if len(sender.sent) != 1 || sender.sent[0].FallbackPolicyOverride != messages.FallbackPolicyRFOnly {
		t.Fatalf("HOST did not force rf_only: %+v", sender.sent)
	}

	// 2. Inbound beacon prompt + on_air + chaser + QSL.
	svc.ObserveInboundMessage(context.Background(), &aprs.DecodedAPRSPacket{Direction: aprs.DirectionRF}, "OTA",
		&aprs.Message{Addressee: "KV4S-7", Text: "Send a position report within 5 minutes to go on the air"})
	select {
	case <-sentBeaconIDs:
	case <-time.After(time.Second):
		t.Fatal("expected auto confirming beacon to fire")
	}

	svc.ObserveInboundMessage(context.Background(), &aprs.DecodedAPRSPacket{Direction: aprs.DirectionRF}, "OTA",
		&aprs.Message{Addressee: "KV4S-7", Text: "KV4S-7 is on the air for 60 minutes."})
	svc.ObserveInboundMessage(context.Background(), &aprs.DecodedAPRSPacket{Direction: aprs.DirectionRF}, "OTA",
		&aprs.Message{Addressee: "KV4S-7", Text: "DE K0TFU-6 DN40bs hello from UT"})

	if _, err := svc.SendCommand(context.Background(), SendCommandRequest{
		Text: "QSL K0TFU-6 thanks 73",
		Via:  messages.FallbackPolicyISOnly,
	}); err != nil {
		t.Fatalf("SendCommand QSL: %v", err)
	}
	if sender.sent[1].FallbackPolicyOverride != messages.FallbackPolicyRFOnly {
		t.Fatalf("QSL did not force rf_only: %+v", sender.sent[1])
	}

	// 3. Rate limit check on CQ!
	if _, err := svc.SendCommand(context.Background(), SendCommandRequest{Text: "CQ!"}); err != nil {
		t.Fatalf("SendCommand CQ!: %v", err)
	}
	_, err = svc.SendCommand(context.Background(), SendCommandRequest{Text: "CQ!"})
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) {
		t.Fatalf("expected RateLimitError on immediate 2nd CQ!, got %v", err)
	}

	snap, err := svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !snap.State.Hosting || snap.Stats.Hosted != 1 || snap.Stats.Total != 1 {
		t.Fatalf("unexpected snapshot: hosting=%v stats=%+v", snap.State.Hosting, snap.Stats)
	}
}

// A repeated QSL is transmitted again (RF can be lost) but is one contact per op.
func TestServiceRepeatQSLLogsOneContactPerOp(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC)
	sender := &fakeMsgSender{}
	svc, err := NewService(ServiceConfig{
		DB:      openTestOTADB(t),
		OurCall: func() string { return "KV4S" },
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	svc.SetMessageSender(sender)

	goOnAir := func() {
		svc.ObserveInboundMessage(ctx, nil, "OTA",
			&aprs.Message{Addressee: "KV4S", Text: "KV4S is on the air from EM63qi."})
	}
	qsl := func(text string) {
		t.Helper()
		if _, err := svc.SendCommand(ctx, SendCommandRequest{Text: text}); err != nil {
			t.Fatalf("SendCommand %q: %v", text, err)
		}
		now = now.Add(10 * time.Second)
	}
	wantHosted := func(want, wantSent int) {
		t.Helper()
		snap, err := svc.Snapshot(ctx)
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		if snap.Stats.Hosted != want || len(sender.sent) != wantSent {
			t.Fatalf("hosted=%d sent=%d, want hosted=%d sent=%d", snap.Stats.Hosted, len(sender.sent), want, wantSent)
		}
	}

	goOnAir()
	qsl("QSL XE3JCL-9 73")
	qsl("QSL XE3JCL-9 73")
	qsl("@XE3JCL QSL thanks again")
	wantHosted(1, 3)

	qsl("QSL KE4PIC 73")
	wantHosted(2, 4)

	// The same station in a later op is a new contact.
	now = now.Add(90 * time.Minute)
	goOnAir()
	qsl("QSL XE3JCL-9 73")
	wantHosted(3, 5)
}
