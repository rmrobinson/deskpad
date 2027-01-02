package main

import (
	"reflect"
	"testing"

	"github.com/spf13/viper"
)

func TestLoadPlaybackSettings(t *testing.T) {
	tests := []struct {
		name       string
		values     map[string]interface{}
		want       playbackSettings
		wantErrMsg bool
	}{
		{
			name:   "nothing set uses Spotify control",
			values: map[string]interface{}{},
			want:   playbackSettings{Control: playbackControlSpotify},
		},
		{
			name:   "spotify control",
			values: map[string]interface{}{"playback.control": "spotify"},
			want:   playbackSettings{Control: playbackControlSpotify},
		},
		{
			name:       "unknown control mode",
			values:     map[string]interface{}{"playback.control": "bogus"},
			wantErrMsg: true,
		},
		{
			name:   "use-mpris is ignored",
			values: map[string]interface{}{"use-mpris": true},
			want:   playbackSettings{Control: playbackControlSpotify, Ignored: []string{"use-mpris"}},
		},
		{
			name: "soloist control with connect device",
			values: map[string]interface{}{
				"playback.control":        "soloist",
				"playback.connect-device": "deskpad",
			},
			want: playbackSettings{Control: playbackControlSoloist, ConnectDevice: "deskpad"},
		},
		{
			name:   "soloist control is case-insensitive",
			values: map[string]interface{}{"playback.control": "Soloist", "playback.connect-device": "deskpad"},
			want:   playbackSettings{Control: playbackControlSoloist, ConnectDevice: "deskpad"},
		},
		{
			name:       "soloist control without a connect device is an error",
			values:     map[string]interface{}{"playback.control": "soloist"},
			wantErrMsg: true,
		},
		{
			name: "connect-device is ignored with Spotify control",
			values: map[string]interface{}{
				"playback.control":        "spotify",
				"playback.connect-device": "deskpad",
			},
			want: playbackSettings{
				Control: playbackControlSpotify,
				Ignored: []string{"playback.connect-device"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := viper.New()
			for k, val := range tt.values {
				v.Set(k, val)
			}

			got, err := loadPlaybackSettings(v)
			if tt.wantErrMsg {
				if err == nil {
					t.Fatalf("loadPlaybackSettings() = %+v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadPlaybackSettings() error: %s", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("loadPlaybackSettings() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
