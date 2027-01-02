package main

import (
	"fmt"
	"strings"

	"github.com/spf13/viper"
)

// playbackControl is how media playback is controlled. Spotify is involved either way; the difference is whether
// Spotify does everything or only starts the media.
type playbackControl string

const (
	// playbackControlSpotify controls playback entirely through the Spotify Web API. No local player is needed, so
	// this works on any OS, but the controlled device is whichever one Spotify considers active.
	playbackControlSpotify playbackControl = "spotify"
	// playbackControlSoloist uses Spotify only to launch media on a Spotify Connect device (required), and
	// controls playback, state and volume locally over Spotify Soloist's own WebSocket API.
	playbackControlSoloist playbackControl = "soloist"
)

type playbackSettings struct {
	Control playbackControl
	// ConnectDevice is the Spotify Connect device playlists are launched on. Soloist control only.
	ConnectDevice string
	// Ignored lists configured keys that don't apply to the control mode and were dropped.
	Ignored []string
}

// loadPlaybackSettings reads the playback.* keys.
func loadPlaybackSettings(v *viper.Viper) (playbackSettings, error) {
	s := playbackSettings{
		ConnectDevice: v.GetString("playback.connect-device"),
	}

	if v.IsSet("playback.control") {
		control := playbackControl(strings.ToLower(strings.TrimSpace(v.GetString("playback.control"))))
		if control != playbackControlSpotify && control != playbackControlSoloist {
			return s, fmt.Errorf("playback.control must be %q or %q, not %q", playbackControlSpotify, playbackControlSoloist, v.GetString("playback.control"))
		}
		s.Control = control
	} else {
		s.Control = playbackControlSpotify
	}

	// use-mpris used to select local control when playback.control was unset; local control is gone, so it
	// no longer does anything. Flagged rather than silently honoured, so an old config doesn't change
	// behaviour (falling back to playbackControlSpotify) with nothing in the log to explain why.
	if v.IsSet("use-mpris") {
		s.Ignored = append(s.Ignored, "use-mpris")
	}

	switch s.Control {
	case playbackControlSpotify:
		// ConnectDevice only means something when Spotify is asked to launch media onto a specific local
		// receiver. Leaving it in place while switching to pure Spotify control is harmless, so drop it and
		// say so rather than refusing to start.
		if s.ConnectDevice != "" {
			s.Ignored = append(s.Ignored, "playback.connect-device")
			s.ConnectDevice = ""
		}
	case playbackControlSoloist:
		// Soloist has no fallback path to open a URI itself - without a Connect device to launch onto,
		// playlists could never start, so this is a hard error rather than a silent gap.
		if s.ConnectDevice == "" {
			return s, fmt.Errorf("playback.connect-device is required when playback.control is %q", playbackControlSoloist)
		}
	}

	return s, nil
}
