package controllers

import (
	"context"
	"errors"
	"sync"
	"testing"
)

type connectCall struct {
	device, uri string
}

type recordingConnectPlayer struct {
	mu    sync.Mutex
	calls []connectCall
	err   error
}

func (r *recordingConnectPlayer) PlayContext(_ context.Context, deviceName, uri string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.calls = append(r.calls, connectCall{device: deviceName, uri: uri})
	return r.err
}

func (r *recordingConnectPlayer) recorded() []connectCall {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]connectCall(nil), r.calls...)
}

func TestClampVolumePct(t *testing.T) {
	tests := []struct {
		in, want int
	}{
		{-5, 0},
		{0, 0},
		{50, 50},
		{100, 100},
		{150, 100},
	}

	for _, tt := range tests {
		if got := clampVolumePct(tt.in); got != tt.want {
			t.Errorf("clampVolumePct(%d) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestClampSeekPositionMs(t *testing.T) {
	tests := []struct {
		name            string
		current, offset int64
		want            int64
	}{
		{"within range", 20000, 10000, 30000},
		{"negative offset stays positive", 20000, -10000, 10000},
		{"negative offset clamps at zero", 5000, -10000, 0},
		{"exactly zero", 10000, -10000, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clampSeekPositionMs(tt.current, tt.offset); got != tt.want {
				t.Errorf("clampSeekPositionMs(%d, %d) = %d, want %d", tt.current, tt.offset, got, tt.want)
			}
		})
	}
}

func TestMediaItemFromSoloistState(t *testing.T) {
	item := &soloistItem{URI: "spotify:track:abc"}
	item.Decorations.Identity.Name = "Song Title"
	item.Decorations.Parent.Entity.Decorations.Identity.Name = "Album Name"

	if got := mediaItemFromSoloistState(soloistState{status: "playing", item: item}); got == nil {
		t.Fatalf("playing with an item = nil, want a MediaItem")
	} else if got.Title != "Song Title" || got.AlbumName != "Album Name" || got.ID != "spotify:track:abc" {
		t.Errorf("mapped item = %+v, want fields copied from soloistItem", got)
	}

	if got := mediaItemFromSoloistState(soloistState{status: "paused", item: item}); got != nil {
		t.Errorf("paused = %+v, want nil", got)
	}
	if got := mediaItemFromSoloistState(soloistState{status: "playing", item: nil}); got != nil {
		t.Errorf("playing with no item = %+v, want nil", got)
	}
}

func TestSoloistMediaPlayerPlayURIRequiresConnect(t *testing.T) {
	m := NewSoloistMediaPlayer(nil, nil, "deskpad")

	if err := m.PlayURI(context.Background(), "spotify:playlist:abc"); err == nil {
		t.Fatalf("PlayURI() with no connect configured = nil error, want a hard failure")
	}
}

func TestSoloistMediaPlayerPlayURIDelegatesToConnect(t *testing.T) {
	connect := &recordingConnectPlayer{}
	m := NewSoloistMediaPlayer(nil, connect, "deskpad")

	if err := m.PlayURI(context.Background(), "spotify:playlist:abc"); err != nil {
		t.Fatalf("PlayURI() error: %s", err)
	}

	calls := connect.recorded()
	if len(calls) != 1 || calls[0].device != "deskpad" || calls[0].uri != "spotify:playlist:abc" {
		t.Fatalf("recorded calls = %+v, want one call to deskpad with the playlist URI", calls)
	}
}

func TestSoloistMediaPlayerPlayURIPropagatesConnectError(t *testing.T) {
	connect := &recordingConnectPlayer{err: errors.New("device not found")}
	m := NewSoloistMediaPlayer(nil, connect, "deskpad")

	if err := m.PlayURI(context.Background(), "spotify:playlist:abc"); err == nil {
		t.Fatalf("PlayURI() with a failing connect = nil error, want it propagated")
	}
}

func TestSoloistMediaPlayerIDReturnsConfiguredDeviceName(t *testing.T) {
	m := NewSoloistMediaPlayer(nil, nil, "deskpad")
	if got := m.ID(); got != "deskpad" {
		t.Errorf("ID() = %q, want deskpad", got)
	}
}
