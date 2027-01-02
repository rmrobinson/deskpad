package controllers

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/rmrobinson/deskpad/ui"
)

// soloistSeekStepMs is how far fast-forward and rewind move, matching linuxMediaPlayerSeekStepMicros'
// 10 second step.
const soloistSeekStepMs = int64(10 * 1000)

// soloistCommandTimeout bounds every call made through SoloistMediaPlayer, mirroring
// linuxMediaPlayerCallTimeout's role and value for MPRIS calls - these run synchronously from the
// key-press path (AGENTS.md: "Keep key handling fast"), so this is deliberately shorter than
// soloistCallTimeout, which only bounds dialing/reconnecting.
const soloistCommandTimeout = linuxMediaPlayerCallTimeout

// SoloistMediaPlayer controls playback on a Spotify Soloist Connect receiver over its local
// WebSocket API (SoloistClient). It implements the same MediaPlayerController surface
// LinuxMediaPlayer does, but needs neither D-Bus/MPRIS nor PulseAudio: Soloist's own set_volume
// controls its own PulseAudio sink-input directly, independent of the shared hardware sink
// (confirmed hands-on during the h033 trial), and its push events give state without a network
// round trip per read, unlike MPRIS's per-call D-Bus queries.
type SoloistMediaPlayer struct {
	client *SoloistClient

	// connect launches playlists on connectDevice through the Spotify Web API, exactly as
	// LinuxMediaPlayer does via WithSpotifyConnect - see spotifyConnect.go. Unlike LinuxMediaPlayer,
	// this is required, not optional: Soloist has no local "open this URI yourself" fallback.
	connect       ConnectPlayer
	connectDevice string

	// lastVolume is the last known non-zero volume, used to synthesize Unmute. Soloist's WebSocket
	// API has no documented mute command.
	lastVolume int
}

// NewSoloistMediaPlayer creates a player that controls client and launches playlists on
// connectDevice through connect.
func NewSoloistMediaPlayer(client *SoloistClient, connect ConnectPlayer, connectDevice string) *SoloistMediaPlayer {
	return &SoloistMediaPlayer{
		client:        client,
		connect:       connect,
		connectDevice: connectDevice,
		lastVolume:    100,
	}
}

func (m *SoloistMediaPlayer) ID() string {
	return m.connectDevice
}

func (m *SoloistMediaPlayer) Play() {
	_ = m.command("play", nil) // logged by command
}

func (m *SoloistMediaPlayer) Pause() {
	_ = m.command("pause", nil) // logged by command
}

// Next skips to the next track. Unlike Play/Pause, the outcome is reported: Bridge.apply surfaces it
// as the result of a SkipForward command, matching LinuxMediaPlayer.Next's contract.
func (m *SoloistMediaPlayer) Next() error {
	return m.command("skip_next", nil)
}

// Previous returns to the previous track. See Next's doc comment.
func (m *SoloistMediaPlayer) Previous() error {
	return m.command("skip_prev", nil)
}

func (m *SoloistMediaPlayer) command(command string, fields map[string]any) error {
	ctx, cancel := context.WithTimeout(context.Background(), soloistCommandTimeout)
	defer cancel()

	if err := m.client.Command(ctx, command, fields); err != nil {
		log.Printf("soloist: %s failed: %s\n", command, err.Error())
		return fmt.Errorf("soloist %s: %w", command, err)
	}
	return nil
}

func (m *SoloistMediaPlayer) FastForward() {
	m.seek(soloistSeekStepMs)
}

func (m *SoloistMediaPlayer) Rewind() {
	m.seek(-soloistSeekStepMs)
}

// seek moves playback by a relative offset. Soloist's seek command takes an absolute position_ms
// (unlike MPRIS's relative-microseconds Seek), so the new position is computed from the cached
// position and clamped at 0.
func (m *SoloistMediaPlayer) seek(offsetMs int64) {
	newPosition := clampSeekPositionMs(m.client.Snapshot().positionMs, offsetMs)
	_ = m.command("seek", map[string]any{"position_ms": newPosition}) // logged by command
}

// clampSeekPositionMs returns current+offset, clamped at 0 since Soloist's seek command takes an
// absolute, non-negative position.
func clampSeekPositionMs(current, offset int64) int64 {
	newPosition := current + offset
	if newPosition < 0 {
		return 0
	}
	return newPosition
}

func (m *SoloistMediaPlayer) VolumeUp() {
	m.SetVolume(m.GetVolume() + linuxMediaPlayerVolumeStepPct)
}

func (m *SoloistMediaPlayer) VolumeDown() {
	m.SetVolume(m.GetVolume() - linuxMediaPlayerVolumeStepPct)
}

// GetVolume returns the cached volume as a 0-100 percentage.
func (m *SoloistMediaPlayer) GetVolume() int {
	return m.client.Snapshot().volume
}

// SetVolume sets Soloist's own playback volume to pct, a 0-100 percentage (clamped). This only
// affects Soloist's own PulseAudio sink-input, not the shared hardware sink.
func (m *SoloistMediaPlayer) SetVolume(pct int) {
	pct = clampVolumePct(pct)

	if pct > 0 {
		m.lastVolume = pct
	}
	_ = m.command("set_volume", map[string]any{"volume": pct}) // logged by command
}

// clampVolumePct clamps pct to the 0-100 range set_volume accepts.
func clampVolumePct(pct int) int {
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

// Mute and Unmute synthesize a mute toggle: Soloist's WebSocket API has no documented mute command.
func (m *SoloistMediaPlayer) Mute() {
	if v := m.GetVolume(); v > 0 {
		m.lastVolume = v
	}
	m.SetVolume(0)
}

func (m *SoloistMediaPlayer) Unmute() {
	m.SetVolume(m.lastVolume)
}

func (m *SoloistMediaPlayer) IsMuted() bool {
	return m.GetVolume() == 0
}

func (m *SoloistMediaPlayer) Shuffle(shuffle bool) {
	_ = m.command("set_shuffle", map[string]any{"enabled": shuffle}) // logged by command
}

func (m *SoloistMediaPlayer) IsShuffle() bool {
	return m.client.Snapshot().shuffle
}

func (m *SoloistMediaPlayer) IsPlaying() bool {
	return m.client.Snapshot().isPlaying()
}

func (m *SoloistMediaPlayer) CurrentlyPlaying() *ui.MediaItem {
	return mediaItemFromSoloistState(m.client.Snapshot())
}

// mediaItemFromSoloistState maps a cached playback snapshot to a ui.MediaItem, or nil if nothing is
// currently playing.
func mediaItemFromSoloistState(state soloistState) *ui.MediaItem {
	if !state.isPlaying() || state.item == nil {
		return nil
	}

	return &ui.MediaItem{
		ID:           state.item.URI,
		Title:        state.item.Decorations.Identity.Name,
		Artists:      state.item.artists(),
		AlbumName:    state.item.Decorations.Parent.Entity.Decorations.Identity.Name,
		AlburmArtURL: state.item.albumArtURL(),
	}
}

// PlayURI starts the supplied playlist/album/track URI through the Spotify Web API Connect
// controller, transferring playback to connectDevice. There is no local fallback: Soloist has no
// MPRIS-style OpenUri equivalent, so a missing connect is a hard failure rather than a silent no-op.
func (m *SoloistMediaPlayer) PlayURI(ctx context.Context, uri string) error {
	if m.connect == nil {
		return errors.New("soloist: no Spotify Connect playback controller configured")
	}

	log.Printf("soloist connect %q: play %s\n", m.connectDevice, uri)
	if err := m.connect.PlayContext(ctx, m.connectDevice, uri); err != nil {
		return fmt.Errorf("soloist connect play: %w", err)
	}
	return nil
}
