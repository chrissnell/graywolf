package dto

import "github.com/chrissnell/graywolf/pkg/aprsota"

// AprsOtaCommandRequest sends a command to the OTA APRS bot.
type AprsOtaCommandRequest struct {
	Text string `json:"text"`
	Via  string `json:"via,omitempty"`
}

// AprsOtaBeaconRequest triggers a confirming position beacon.
type AprsOtaBeaconRequest struct {
	BeaconID uint32 `json:"beacon_id,omitempty"`
}

// AprsOtaConfigRequest updates APRS OTA settings and optional API token.
type AprsOtaConfigRequest struct {
	APIToken   string `json:"api_token,omitempty"`
	ClearToken bool   `json:"clear_token,omitempty"`
	APIBaseURL string `json:"api_base_url,omitempty"`
	DefaultVia string `json:"default_via,omitempty"`
	AutoBeacon *bool  `json:"auto_beacon,omitempty"`
	BeaconID   uint32 `json:"beacon_id,omitempty"`
}

// AprsOtaValidateTokenRequest tests a candidate or stored aprsota.org API token.
type AprsOtaValidateTokenRequest struct {
	APIToken string `json:"api_token,omitempty"`
}

// AprsOtaQSOsResponse wraps logged APRS OTA QSOs and aggregate statistics.
type AprsOtaQSOsResponse struct {
	QSOs  []aprsota.QSOEntry `json:"qsos"`
	Stats aprsota.Stats      `json:"stats"`
}
