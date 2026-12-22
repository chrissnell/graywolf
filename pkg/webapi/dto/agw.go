package dto

import (
	"context"
	"fmt"
	"strings"

	"github.com/chrissnell/graywolf/pkg/configstore"
)

// First-run defaults seeded into the response DTO when the source model
// field is the Go zero value. These mirror the gorm column defaults on
// configstore.AgwConfig so GET /api/agw on a fresh install returns a
// populated, UI-ready config. See IGate defaults for the "zero means
// unset" caveat.
const (
	DefaultAgwListenAddr = "0.0.0.0:8000"
	DefaultAgwCallsigns  = "N0CALL"
)

// AgwRequest is the body accepted by PUT /api/agw (singleton).
type AgwRequest struct {
	ListenAddr string `json:"listen_addr"`
	Callsigns  string `json:"callsigns"`
	// Channels holds the channel ID each AGW port transmits on, in the
	// same order as Callsigns (index 0 = port 0). 0 leaves a port
	// unassigned. Omit the field to keep the saved mapping.
	Channels []uint32 `json:"channels"`
	Enabled  bool     `json:"enabled"`
}

func (r AgwRequest) Validate() error {
	if ports := len(strings.Split(r.Callsigns, ",")); len(r.Channels) > ports {
		return fmt.Errorf("channels: got %d entries for %d callsigns", len(r.Channels), ports)
	}
	return nil
}

// ValidateChannels rejects a mapping to a channel that does not exist.
func (r AgwRequest) ValidateChannels(ctx context.Context, lookup ChannelLookup) error {
	for port, ch := range r.Channels {
		if err := ValidateChannelRef(ctx, lookup, fmt.Sprintf("channels[%d]", port), ch); err != nil {
			return err
		}
	}
	return nil
}

func (r AgwRequest) ToModel() configstore.AgwConfig {
	return configstore.AgwConfig{
		ListenAddr:   r.ListenAddr,
		Callsigns:    r.Callsigns,
		PortChannels: configstore.FormatPortChannels(r.Channels),
		Enabled:      r.Enabled,
	}
}

// AgwResponse is the body returned by GET/PUT for the singleton.
type AgwResponse struct {
	ID uint32 `json:"id"`
	AgwRequest
}

func AgwFromModel(m configstore.AgwConfig) AgwResponse {
	listenAddr := m.ListenAddr
	if listenAddr == "" {
		listenAddr = DefaultAgwListenAddr
	}
	callsigns := m.Callsigns
	if callsigns == "" {
		callsigns = DefaultAgwCallsigns
	}
	return AgwResponse{
		ID: m.ID,
		AgwRequest: AgwRequest{
			ListenAddr: listenAddr,
			Callsigns:  callsigns,
			Channels:   m.EffectivePortChannels(),
			Enabled:    m.Enabled,
		},
	}
}
