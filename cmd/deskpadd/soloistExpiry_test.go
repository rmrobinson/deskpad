package main

import (
	"strings"
	"testing"
	"time"
)

func TestSoloistKeyExpiryWarning(t *testing.T) {
	issuedOn := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	wantExpiresAt := issuedOn.Add(90 * 24 * time.Hour)

	tests := []struct {
		name        string
		now         time.Time
		wantWarning bool
		wantSubstr  string
	}{
		{
			name:        "comfortably inside the window",
			now:         issuedOn.Add(10 * 24 * time.Hour),
			wantWarning: false,
		},
		{
			name:        "just inside the 14 day warn window",
			now:         wantExpiresAt.Add(-13 * 24 * time.Hour),
			wantWarning: true,
			wantSubstr:  "expires in",
		},
		{
			name:        "exactly at the warn window boundary",
			now:         wantExpiresAt.Add(-14 * 24 * time.Hour),
			wantWarning: true,
			wantSubstr:  "expires in",
		},
		{
			name:        "just outside the warn window",
			now:         wantExpiresAt.Add(-15 * 24 * time.Hour),
			wantWarning: false,
		},
		{
			name:        "exactly at expiry",
			now:         wantExpiresAt,
			wantWarning: true,
			wantSubstr:  "EXPIRED",
		},
		{
			name:        "past expiry",
			now:         wantExpiresAt.Add(5 * 24 * time.Hour),
			wantWarning: true,
			wantSubstr:  "EXPIRED",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expiresAt, warning := soloistKeyExpiryWarning(issuedOn, tt.now)
			if !expiresAt.Equal(wantExpiresAt) {
				t.Errorf("expiresAt = %s, want %s", expiresAt, wantExpiresAt)
			}
			if tt.wantWarning && warning == "" {
				t.Fatalf("warning = %q, want a non-empty warning containing %q", warning, tt.wantSubstr)
			}
			if !tt.wantWarning && warning != "" {
				t.Fatalf("warning = %q, want no warning", warning)
			}
			if tt.wantWarning && !strings.Contains(warning, tt.wantSubstr) {
				t.Errorf("warning = %q, want it to contain %q", warning, tt.wantSubstr)
			}
		})
	}
}
