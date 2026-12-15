package main

import (
	"fmt"
	"time"

	"github.com/spf13/viper"
)

// soloistKeyIssuedOnLayout is the expected format of soloist.key-issued-on: a plain date, since the
// Soloist API key's 90-day lifetime is tracked in whole days, not a specific time of day.
const soloistKeyIssuedOnLayout = "2006-01-02"

// soloistDefaultWSAddr is used when soloist.ws-addr is unset. It matches the fixed port the Phase 1
// systemd unit on h033 runs Soloist's WebSocket API on.
const soloistDefaultWSAddr = "127.0.0.1:5934"

// soloistSettings holds config for talking to a locally-running Spotify Soloist process. It's kept
// separate from playbackSettings (which only covers transport/control mode selection) because
// KeyIssuedOn should survive a temporary rollback between playback.control modes rather than being
// dropped alongside Soloist-only transport settings.
type soloistSettings struct {
	// WSAddr is Soloist's WebSocket API address (host:port, no scheme).
	WSAddr string
	// KeyIssuedOn is when the Soloist API key currently in use was generated, used to compute the
	// 90-day expiry warning surfaced in /status. Zero value means unset.
	KeyIssuedOn time.Time
	// KeyIssuedOnSet reports whether soloist.key-issued-on was configured at all, so callers can tell
	// "not set" apart from a date that happens to parse to the zero time.
	KeyIssuedOnSet bool
}

// loadSoloistSettings reads the soloist.* keys. These are read regardless of playback.control, so the
// expiry warning keeps working even if playback.control is temporarily switched away from "soloist".
func loadSoloistSettings(v *viper.Viper) (soloistSettings, error) {
	s := soloistSettings{WSAddr: v.GetString("soloist.ws-addr")}
	if s.WSAddr == "" {
		s.WSAddr = soloistDefaultWSAddr
	}

	if raw := v.GetString("soloist.key-issued-on"); raw != "" {
		t, err := time.Parse(soloistKeyIssuedOnLayout, raw)
		if err != nil {
			return s, fmt.Errorf("soloist.key-issued-on must be %s, not %q: %w", soloistKeyIssuedOnLayout, raw, err)
		}
		s.KeyIssuedOn = t
		s.KeyIssuedOnSet = true
	}

	return s, nil
}
