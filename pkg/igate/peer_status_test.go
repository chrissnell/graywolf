package igate

import (
	"bufio"
	"context"
	"strings"
	"testing"
	"time"
)

func TestLoginAdvertisedServer(t *testing.T) {
	for _, tc := range []struct {
		line, want string
		reject     bool
	}{
		{"# aprsc 2.1\r\n# logresp W1ABC verified, server T2EXAMPLE\r\n", "T2EXAMPLE", false},
		{"# logresp W1ABC verified, server T2-NODE.example\n", "T2-NODE.example", false},
		{"# logresp W1ABC verified\n", "", false},
		{"# logresp W1ABC verified, server <script>\n", "", false},
		{"# logresp W1ABC verified, server " + strings.Repeat("A", 129) + "\n", "", false},
		{"# logresp W1ABC unverified, server T2BAD\n", "", true},
		{"W1ABC>APRS:early data\n", "", false},
	} {
		name, err := awaitLogin(bufio.NewReader(strings.NewReader(tc.line)), "W1ABC", "12345")
		if name != tc.want || (err != nil) != tc.reject {
			t.Errorf("login %q: name=%q err=%v", tc.line, name, err)
		}
	}
	if name := advertisedServerName("# arbitrary banner server T2FALSE"); name != "" {
		t.Fatal(name)
	}
}

func waitPeerStatus(t *testing.T, ig *Igate, test func(Status) bool) Status {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s := ig.Status()
		if test(s) {
			return s
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("status condition not reached: %+v", ig.Status())
	return Status{}
}

func TestPeerStatusConnectedAndClearedOnStop(t *testing.T) {
	srv := newMockServer(t, "# logresp W1ABC verified, server T2ONE")
	defer srv.close()
	go srv.serve(t)
	ig, err := New(Config{Server: srv.addr(), StationCallsign: "W1ABC"})
	if err != nil {
		t.Fatal(err)
	}
	if err = ig.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer ig.Stop()
	s := waitPeerStatus(t, ig, func(s Status) bool { return s.Connected })
	if s.Server != srv.addr() || s.RemoteAddr != srv.addr() || s.ServerName != "T2ONE" {
		t.Fatalf("peer status: %+v", s)
	}
	ig.Stop()
	s = ig.Status()
	if s.Connected || s.ServerName != "" || s.RemoteAddr != "" || s.Server != srv.addr() {
		t.Fatalf("stopped status: %+v", s)
	}
}

func TestPeerStatusRefreshesAfterReconnect(t *testing.T) {
	srv := newMockServer(t, "# logresp W1ABC verified, server T2ONE")
	defer srv.close()
	go srv.serve(t)
	ig, err := New(Config{Server: srv.addr(), StationCallsign: "W1ABC"})
	if err != nil {
		t.Fatal(err)
	}
	if err = ig.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer ig.Stop()
	waitPeerStatus(t, ig, func(s Status) bool { return s.ServerName == "T2ONE" })
	srv.mu.Lock()
	conn := srv.conn
	srv.mu.Unlock()
	_ = conn.Close()
	s := waitPeerStatus(t, ig, func(s Status) bool { return !s.Connected })
	if s.ServerName != "" || s.RemoteAddr != "" {
		t.Fatalf("disconnected identity leaked: %+v", s)
	}
	// The same configured address can lead to another advertised pool node.
	next := &mockServer{ln: srv.ln, logresp: "# logresp W1ABC verified, server T2TWO", readyCh: make(chan struct{})}
	go next.serve(t)
	s = waitPeerStatus(t, ig, func(s Status) bool { return s.Connected && s.ServerName == "T2TWO" })
	if s.RemoteAddr != srv.addr() {
		t.Fatalf("wrong peer address: %+v", s)
	}
}

func TestPeerStatusMissingNameAndRejectedLogin(t *testing.T) {
	for _, line := range []string{"# logresp W1ABC verified", "# logresp W1ABC unverified, server T2BAD"} {
		t.Run(line, func(t *testing.T) {
			srv := newMockServer(t, line)
			defer srv.close()
			go srv.serve(t)
			ig, err := New(Config{Server: srv.addr(), StationCallsign: "W1ABC"})
			if err != nil {
				t.Fatal(err)
			}
			if err = ig.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			defer ig.Stop()
			<-srv.readyCh
			if strings.Contains(line, "unverified") {
				time.Sleep(20 * time.Millisecond)
				s := ig.Status()
				if s.Connected || s.ServerName != "" || s.RemoteAddr != "" {
					t.Fatalf("rejected status: %+v", s)
				}
			} else {
				s := waitPeerStatus(t, ig, func(s Status) bool { return s.Connected })
				if s.ServerName != "" || s.RemoteAddr != srv.addr() {
					t.Fatalf("unnamed status: %+v", s)
				}
			}
		})
	}
}
