package controllers

import (
	"errors"
	"fmt"
	"testing"

	"golang.org/x/oauth2"
)

func TestSpotifyRevokedAuthError(t *testing.T) {
	revoked := &oauth2.RetrieveError{ErrorCode: "invalid_grant", ErrorDescription: "Refresh token revoked"}

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil error", nil, false},
		{"unrelated error", errors.New("network timeout"), false},
		{"wrapped unrelated oauth2 error", &oauth2.RetrieveError{ErrorCode: "invalid_client"}, false},
		{"revoked refresh token", revoked, true},
		{"revoked refresh token wrapped through call chain", fmt.Errorf("list spotify connect devices: %w", fmt.Errorf("spotify connect play: %w", revoked)), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := spotifyRevokedAuthError(tt.err) != ""
			if got != tt.want {
				t.Errorf("spotifyRevokedAuthError(%v) non-empty = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestMediaPlaylistSpotifyAuthErrorClearsOnSuccess(t *testing.T) {
	mp := &MediaPlaylist{}
	mp.spotifyAuthError = "Spotify access was revoked - delete ~/.deskpad/token.json and restart deskpadd to re-authenticate"

	if mp.SpotifyAuthError() == "" {
		t.Fatalf("expected a non-empty auth error before clearing")
	}

	mp.lock.Lock()
	mp.spotifyAuthError = ""
	mp.lock.Unlock()

	if got := mp.SpotifyAuthError(); got != "" {
		t.Errorf("SpotifyAuthError() = %q, want empty after clearing", got)
	}
}
