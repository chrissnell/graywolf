package configstore

import (
	"slices"
	"testing"
)

func TestAgwEffectivePortChannels(t *testing.T) {
	tests := []struct {
		name, callsigns, channels string
		want                      []uint32
	}{
		{"never configured keeps channel 1", "A,B", "", []uint32{1, 1}},
		{"explicit mapping", "A,B", "2,5", []uint32{2, 5}},
		{"unlisted port follows port 0", "A,B", "2", []uint32{2, 2}},
		{"unassigned port stays unassigned", "A,B", "2,0", []uint32{2, 0}},
		{"extra entries ignored", "A", "2,5", []uint32{2}},
		{"garbage is unassigned", "A", "x", []uint32{0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AgwConfig{Callsigns: tt.callsigns, PortChannels: tt.channels}.EffectivePortChannels()
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
