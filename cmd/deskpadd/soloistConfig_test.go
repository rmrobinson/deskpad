package main

import (
	"testing"
	"time"

	"github.com/spf13/viper"
)

func TestLoadSoloistSettings(t *testing.T) {
	tests := []struct {
		name       string
		values     map[string]interface{}
		want       soloistSettings
		wantErrMsg bool
	}{
		{
			name:   "nothing set uses the default ws address and no issued date",
			values: map[string]interface{}{},
			want:   soloistSettings{WSAddr: soloistDefaultWSAddr},
		},
		{
			name:   "explicit ws address overrides the default",
			values: map[string]interface{}{"soloist.ws-addr": "127.0.0.1:9999"},
			want:   soloistSettings{WSAddr: "127.0.0.1:9999"},
		},
		{
			name:   "valid issued date is parsed",
			values: map[string]interface{}{"soloist.key-issued-on": "2026-12-12"},
			want: soloistSettings{
				WSAddr:         soloistDefaultWSAddr,
				KeyIssuedOn:    time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
				KeyIssuedOnSet: true,
			},
		},
		{
			name:       "invalid issued date is an error",
			values:     map[string]interface{}{"soloist.key-issued-on": "Dec 12 2026"},
			wantErrMsg: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := viper.New()
			for k, val := range tt.values {
				v.Set(k, val)
			}

			got, err := loadSoloistSettings(v)
			if tt.wantErrMsg {
				if err == nil {
					t.Fatalf("loadSoloistSettings() = %+v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadSoloistSettings() error: %s", err)
			}
			if got.WSAddr != tt.want.WSAddr || !got.KeyIssuedOn.Equal(tt.want.KeyIssuedOn) || got.KeyIssuedOnSet != tt.want.KeyIssuedOnSet {
				t.Errorf("loadSoloistSettings() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
