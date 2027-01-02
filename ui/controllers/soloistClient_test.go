package controllers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// fakeSoloistServer is a minimal fake of Soloist's WebSocket API, built on a real
// httptest.Server/websocket.Upgrader rather than a fake D-Bus peer. Unlike linuxMediaPlayer_dbus_test.go
// (which needs a real OS D-Bus session bus and is skipped without one), this runs everywhere, including
// CI and macOS, since it needs no OS-level IPC mechanism.
type fakeSoloistServer struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	received []map[string]any
	handler  func(cmd map[string]any, conn *websocket.Conn)
}

func newFakeSoloistServer(t *testing.T) *fakeSoloistServer {
	f := &fakeSoloistServer{t: t}
	upgrader := websocket.Upgrader{}

	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %s", err)
			return
		}
		defer conn.Close()

		// Seed state exactly as the real daemon does on connect.
		conn.WriteJSON(map[string]any{"type": "auth_state", "logged_in": true, "is_active": true})
		conn.WriteJSON(map[string]any{"type": "playback_state", "status": "paused", "volume": 42})

		for {
			var msg map[string]any
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}

			f.mu.Lock()
			f.received = append(f.received, msg)
			handler := f.handler
			f.mu.Unlock()

			if handler != nil {
				handler(msg, conn)
				continue
			}

			conn.WriteJSON(map[string]any{"type": "command_result", "command": msg["command"]})
		}
	}))

	return f
}

func (f *fakeSoloistServer) wsAddr() string {
	u, _ := url.Parse(f.srv.URL)
	return u.Host
}

func (f *fakeSoloistServer) lastReceived() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.received) == 0 {
		return nil
	}
	return f.received[len(f.received)-1]
}

func (f *fakeSoloistServer) close() {
	f.srv.Close()
}

func newTestSoloistClient(t *testing.T, f *fakeSoloistServer) *SoloistClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	c, err := NewSoloistClient(ctx, f.wsAddr())
	if err != nil {
		t.Fatalf("NewSoloistClient() error: %s", err)
	}
	t.Cleanup(func() { c.Close() })

	// Give the read loop a moment to process the seeded auth_state/playback_state. connected is set
	// synchronously by NewSoloistClient right after dialing, before the read loop has processed
	// anything, so status (only set once the seeded playback_state is dispatched) is the signal that
	// the initial snapshot has actually landed.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if c.Snapshot().status != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	return c
}

func TestSoloistClientSeedsStateFromInitialPush(t *testing.T) {
	f := newFakeSoloistServer(t)
	defer f.close()

	c := newTestSoloistClient(t, f)

	state := c.Snapshot()
	if !state.connected {
		t.Fatalf("connected = false, want true")
	}
	if state.volume != 42 {
		t.Fatalf("volume = %d, want 42 from the seeded playback_state", state.volume)
	}
	if state.status != "paused" {
		t.Fatalf("status = %q, want paused", state.status)
	}
}

func TestSoloistClientCommandSendsFlatEnvelope(t *testing.T) {
	f := newFakeSoloistServer(t)
	defer f.close()

	c := newTestSoloistClient(t, f)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Command(ctx, "set_volume", map[string]any{"volume": 77}); err != nil {
		t.Fatalf("Command() error: %s", err)
	}

	got := f.lastReceived()
	if got["type"] != "command" || got["command"] != "set_volume" {
		t.Fatalf("received = %+v, want type=command command=set_volume", got)
	}
	// Params must be flat top-level fields, not nested under "params" - confirmed against the real
	// Soloist daemon, which rejects a nested params object.
	if _, nested := got["params"]; nested {
		t.Fatalf("received = %+v, want volume as a top-level field, not nested under params", got)
	}
	if vol, ok := got["volume"].(float64); !ok || vol != 77 {
		t.Fatalf("received volume = %v, want 77 as a top-level field", got["volume"])
	}
}

func TestSoloistClientCommandReturnsErrorMessage(t *testing.T) {
	f := newFakeSoloistServer(t)
	defer f.close()
	f.handler = func(cmd map[string]any, conn *websocket.Conn) {
		conn.WriteJSON(map[string]any{"type": "error", "message": "boom"})
	}

	c := newTestSoloistClient(t, f)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := c.Command(ctx, "pause", nil)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("Command() error = %v, want it to contain the server's error message", err)
	}
}

func TestSoloistClientEventsUpdateCachedState(t *testing.T) {
	f := newFakeSoloistServer(t)
	defer f.close()
	f.handler = func(cmd map[string]any, conn *websocket.Conn) {
		conn.WriteJSON(map[string]any{"type": "volume_changed", "volume": 15})
		conn.WriteJSON(map[string]any{"type": "command_result", "command": cmd["command"]})
	}

	c := newTestSoloistClient(t, f)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Command(ctx, "set_volume", map[string]any{"volume": 15}); err != nil {
		t.Fatalf("Command() error: %s", err)
	}

	if got := c.Snapshot().volume; got != 15 {
		t.Fatalf("volume after event = %d, want 15", got)
	}
}

func TestSoloistClientCommandIsBoundedByContext(t *testing.T) {
	f := newFakeSoloistServer(t)
	defer f.close()
	f.handler = func(cmd map[string]any, conn *websocket.Conn) {
		// Never respond - simulates a frozen/unresponsive daemon.
	}

	c := newTestSoloistClient(t, f)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := c.Command(ctx, "pause", nil)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatalf("Command() against a frozen server returned nil error, want a timeout")
	}
	if elapsed > time.Second {
		t.Fatalf("Command() took %s to give up, want it bounded by the context deadline", elapsed)
	}
}

// TestSoloistClientDoesNotMisattributeStaleReplyAfterTimeout guards against a real race found in
// review: Soloist's protocol has no correlation id, so a command_result that arrives after its own
// Command call already gave up via ctx could previously be delivered to a later, unrelated call for
// the same command name instead. Command now keeps the pending slot (and writeMu) claimed until that
// stale reply is drained, so no later call can ever receive it.
func TestSoloistClientDoesNotMisattributeStaleReplyAfterTimeout(t *testing.T) {
	f := newFakeSoloistServer(t)
	defer f.close()

	var count int32
	f.handler = func(cmd map[string]any, conn *websocket.Conn) {
		if atomic.AddInt32(&count, 1) == 1 {
			// The first call's reply is slow enough to arrive well after that call's own
			// context has already given up.
			time.Sleep(150 * time.Millisecond)
			conn.WriteJSON(map[string]any{"type": "command_result", "command": cmd["command"]})
			return
		}
		conn.WriteJSON(map[string]any{"type": "error", "message": "second call failed"})
	}

	c := newTestSoloistClient(t, f)

	firstCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := c.Command(firstCtx, "play", nil); err == nil {
		t.Fatalf("first Command() = nil error, want a timeout since the server hasn't replied yet")
	}

	secondCtx, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	err := c.Command(secondCtx, "play", nil)
	if err == nil || !strings.Contains(err.Error(), "second call failed") {
		t.Fatalf("second Command() error = %v, want it to contain the second call's own error, not the first call's stale reply", err)
	}
}

func TestSoloistItemHelpers(t *testing.T) {
	var raw = []byte(`{
		"uri": "spotify:track:abc",
		"decorations": {
			"identity": {"name": "Song Title"},
			"visual_identity": {"cover": [
				{"url": "https://example.test/small.png", "size": "small"},
				{"url": "https://example.test/large.png", "size": "large"}
			]},
			"creators": [
				{"entity": {"decorations": {"identity": {"name": "Artist One"}}}},
				{"entity": {"decorations": {"identity": {"name": "Artist Two"}}}}
			]
		}
	}`)

	var item soloistItem
	if err := json.Unmarshal(raw, &item); err != nil {
		t.Fatalf("unmarshal: %s", err)
	}

	if got := item.artists(); len(got) != 2 || got[0] != "Artist One" || got[1] != "Artist Two" {
		t.Fatalf("artists() = %v, want [Artist One Artist Two]", got)
	}
	if got := item.albumArtURL(); got != "https://example.test/large.png" {
		t.Fatalf("albumArtURL() = %q, want the large cover", got)
	}

	var nilItem *soloistItem
	if got := nilItem.artists(); got != nil {
		t.Fatalf("nil item artists() = %v, want nil", got)
	}
	if got := nilItem.albumArtURL(); got != "" {
		t.Fatalf("nil item albumArtURL() = %q, want empty", got)
	}
}
