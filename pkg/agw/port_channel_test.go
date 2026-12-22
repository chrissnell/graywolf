package agw

import (
	"strings"
	"testing"
	"time"

	"github.com/chrissnell/graywolf/pkg/configstore"
)

func TestChannelFor(t *testing.T) {
	mapped := &Server{cfg: ServerConfig{PortToChannel: map[uint8]uint32{0: 2, 1: 0}}}
	for port, want := range map[uint8]uint32{0: 2, 1: 0, 3: 2} {
		if got := mapped.channelFor(port); got != want {
			t.Errorf("channelFor(%d) = %d, want %d", port, got, want)
		}
	}
	if got := (&Server{}).channelFor(0); got != 1 {
		t.Errorf("no mapping: channelFor(0) = %d, want 1", got)
	}
}

// Pat filters replies by port, so an ack on the wrong port makes its
// registration time out.
func TestRegisterAckEchoesPort(t *testing.T) {
	rig := newConnTestRig(t, configstore.ChannelModePacket)
	rig.send(t, &Header{Port: 1, DataKind: KindRegisterCallsign, CallFrom: "N0CALL"}, nil)
	_ = rig.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	h, data, err := ReadFrame(rig.conn)
	if err != nil {
		t.Fatal(err)
	}
	if h.DataKind != KindRegisterCallsign || h.Port != 1 || len(data) != 1 || data[0] != 1 {
		t.Errorf("ack = kind %c port %d data %v, want X on port 1 with [1]", h.DataKind, h.Port, data)
	}
}

// The bug this mapping fixes: a client on port 0 always transmitted on
// channel 1, whatever channel the packet radio was on.
func TestConnectUsesMappedChannel(t *testing.T) {
	rig := newConnTestRigPorts(t, configstore.ChannelModePacket, map[uint8]uint32{0: 2, 1: 0})

	rig.send(t, &Header{Port: 0, DataKind: KindConnect, CallFrom: "N0CALL", CallTo: "W1AW"}, nil)
	select {
	case <-rig.sink.ch:
	case <-time.After(2 * time.Second):
		t.Fatal("no SABM transmitted")
	}
	if got := rig.sink.Captures()[0].Channel; got != 2 {
		t.Errorf("connect transmitted on channel %d, want 2", got)
	}

	rig.send(t, &Header{Port: 1, DataKind: KindConnect, CallFrom: "N0CALL", CallTo: "W1AW"}, nil)
	_ = rig.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	h, data, err := ReadFrame(rig.conn)
	if err != nil {
		t.Fatal(err)
	}
	if h.DataKind != KindDisconnect || !strings.Contains(string(data), "no channel assigned") {
		t.Errorf("unassigned port: got %c %q", h.DataKind, data)
	}
}
