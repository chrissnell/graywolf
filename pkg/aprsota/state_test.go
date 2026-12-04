package aprsota

import (
	"testing"
	"time"
)

func TestStateFollowHostAndChaseFlows(t *testing.T) {
	st := NewState()
	now := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC)

	if ev := st.Follow("Send a position report within 5 min to go on the air", now, "KV4S-7"); ev != FollowBeacon || st.AwaitingBeacon != "HOST" {
		t.Fatalf("unexpected beacon prompt: ev=%s awaiting=%q", ev, st.AwaitingBeacon)
	}
	if ev := st.Follow("KV4S-7 is on the air for 60 minutes.", now.Add(time.Minute), "KV4S-7"); ev != FollowOnAir || !st.Hosting || st.AwaitingBeacon != "" {
		t.Fatalf("unexpected on_air: ev=%s hosting=%v", ev, st.Hosting)
	}
	if ev := st.Follow("DE W1XYZ-5 FN42ab hello!", now.Add(2*time.Minute), "KV4S-7"); ev != FollowChaser || len(st.Chasers) != 1 || st.Chasers[0] != "W1XYZ-5" {
		t.Fatalf("unexpected chaser: ev=%s chasers=%v", ev, st.Chasers)
	}
	if ev := st.Follow("Staying on the air. Off the air in 85 minutes.", now.Add(5*time.Minute), "KV4S-7"); ev != FollowTime {
		t.Fatalf("unexpected stay: ev=%s", ev)
	}
	if ev := st.Follow("Op complete. 1 QSO.", now.Add(10*time.Minute), "KV4S-7"); ev != FollowOffAir || st.Hosting {
		t.Fatalf("unexpected off_air: ev=%s hosting=%v", ev, st.Hosting)
	}

	// Chasing flow
	if ev := st.Follow("Now chasing K0TFU-6. Waiting on QSL.", now.Add(15*time.Minute), "KV4S-7"); ev != FollowChasing || st.Chasing != "K0TFU-6" {
		t.Fatalf("unexpected chasing: ev=%s chasing=%q", ev, st.Chasing)
	}
	if ev := st.Follow("DE K0TFU-6 QSL thanks 73", now.Add(16*time.Minute), "KV4S-7"); ev != FollowQSL || st.Chasing != "" {
		t.Fatalf("unexpected QSL: ev=%s chasing=%q", ev, st.Chasing)
	}
	if !st.HasWorked("K0TFU-6", now.Add(17*time.Minute), nil) {
		t.Fatal("expected HasWorked(K0TFU-6) = true")
	}
}
