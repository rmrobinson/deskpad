package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// soloistCallTimeout bounds every command sent to Soloist, mirroring linuxMediaPlayerCallTimeout's
	// role for MPRIS calls.
	soloistCallTimeout = 5 * time.Second

	soloistReconnectInitialDelay = 1 * time.Second
	soloistReconnectMaxDelay     = 30 * time.Second
)

// soloistItem is the track/episode shape Soloist's WebSocket API sends inside playback_state and
// track_changed messages. Only the fields deskpad actually surfaces are parsed.
type soloistItem struct {
	URI         string `json:"uri"`
	Decorations struct {
		Identity struct {
			Name string `json:"name"`
		} `json:"identity"`
		VisualIdentity struct {
			Cover []struct {
				URL  string `json:"url"`
				Size string `json:"size"`
			} `json:"cover"`
		} `json:"visual_identity"`
		Parent struct {
			Entity struct {
				Decorations struct {
					Identity struct {
						Name string `json:"name"`
					} `json:"identity"`
				} `json:"decorations"`
			} `json:"entity"`
		} `json:"parent"`
		Creators []struct {
			Entity struct {
				Decorations struct {
					Identity struct {
						Name string `json:"name"`
					} `json:"identity"`
				} `json:"decorations"`
			} `json:"entity"`
		} `json:"creators"`
	} `json:"decorations"`
}

func (it *soloistItem) artists() []string {
	if it == nil {
		return nil
	}
	artists := make([]string, 0, len(it.Decorations.Creators))
	for _, c := range it.Decorations.Creators {
		if name := c.Entity.Decorations.Identity.Name; name != "" {
			artists = append(artists, name)
		}
	}
	return artists
}

func (it *soloistItem) albumArtURL() string {
	if it == nil || len(it.Decorations.VisualIdentity.Cover) == 0 {
		return ""
	}
	for _, c := range it.Decorations.VisualIdentity.Cover {
		if c.Size == "large" {
			return c.URL
		}
	}
	return it.Decorations.VisualIdentity.Cover[0].URL
}

// soloistState is the cached playback snapshot built from Soloist's push events. Reading it never
// makes a network call, unlike LinuxMediaPlayer's per-call MPRIS/D-Bus queries.
type soloistState struct {
	connected  bool
	loggedIn   bool
	isActive   bool
	status     string // "playing", "paused", "buffering", or "" before the first playback_state
	item       *soloistItem
	positionMs int64
	shuffle    bool
	volume     int
}

func (s soloistState) isPlaying() bool { return s.status == "playing" }

// SoloistClient is a WebSocket client for Spotify Soloist's local control API. It plays the role
// *dbus.Conn and *pulseaudio.Client play for LinuxMediaPlayer: SoloistMediaPlayer talks to Soloist
// entirely through this type.
//
// The protocol has no request/response correlation id (confirmed against a real Soloist instance):
// a control command's acknowledgement is a bare {"type":"command_result","command":"<name>"}, and an
// error is a bare {"type":"error","message":"..."} naming neither the offending command nor the
// connection. Command therefore serializes calls - only one is ever in flight at a time - and treats
// the next command_result/error received as the answer to the call currently in flight.
type SoloistClient struct {
	wsAddr string

	// writeMu serializes Command calls end-to-end, including waiting for the response. This is what
	// makes the lack of a correlation id safe: no second command is ever sent while one is pending.
	writeMu sync.Mutex

	connMu sync.Mutex
	conn   *websocket.Conn

	pendingMu      sync.Mutex
	pendingCommand string
	pendingCh      chan error

	stateMu sync.RWMutex
	state   soloistState

	closed chan struct{}
}

// NewSoloistClient dials the Soloist WebSocket API at wsAddr (host:port, no scheme) and starts a
// background read loop that keeps the cached state current and reconnects with backoff on
// disconnect. The initial auth_state/playback_state Soloist pushes on connect seed the cache before
// this returns.
func NewSoloistClient(ctx context.Context, wsAddr string) (*SoloistClient, error) {
	c := &SoloistClient{
		wsAddr: wsAddr,
		closed: make(chan struct{}),
	}

	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	c.conn = conn
	c.state.connected = true

	go c.readLoop(conn)

	return c, nil
}

func (c *SoloistClient) dial(ctx context.Context) (*websocket.Conn, error) {
	dialer := websocket.Dialer{HandshakeTimeout: soloistCallTimeout}
	conn, _, err := dialer.DialContext(ctx, "ws://"+c.wsAddr, nil)
	if err != nil {
		return nil, fmt.Errorf("dial soloist websocket at %s: %w", c.wsAddr, err)
	}
	return conn, nil
}

// Close stops the read loop and closes the underlying connection.
func (c *SoloistClient) Close() error {
	select {
	case <-c.closed:
		return nil
	default:
		close(c.closed)
	}

	// Fail fast rather than making a caller - or Command's own timeout-drain goroutine - wait
	// out the rest of its timeout: readLoop's own error path skips resolvePending once closed is
	// already closed, since that path exists to report unexpected disconnects, not a deliberate
	// shutdown.
	c.resolvePending("", errors.New("soloist: client closed"))

	c.connMu.Lock()
	conn := c.conn
	c.connMu.Unlock()

	if conn != nil {
		return conn.Close()
	}
	return nil
}

func (c *SoloistClient) currentConn() *websocket.Conn {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	return c.conn
}

// Command sends a control command (play, pause, skip_next, seek, set_volume, ...) and waits for its
// command_result or error. fields are merged as top-level keys in the command envelope alongside
// "type" and "command" - Soloist's parameters are flat, not nested under a "params" object (e.g.
// set_volume takes a top-level "volume", not {"params":{"volume":N}}).
func (c *SoloistClient) Command(ctx context.Context, command string, fields map[string]any) error {
	c.writeMu.Lock()

	respCh := make(chan error, 1)
	c.pendingMu.Lock()
	c.pendingCommand = command
	c.pendingCh = respCh
	c.pendingMu.Unlock()

	// release frees the pending slot and writeMu for the next Command call. It only clears the
	// slot if it's still pointing at respCh: see the ctx.Done() case below for why that guard
	// matters.
	release := func() {
		c.pendingMu.Lock()
		if c.pendingCh == respCh {
			c.pendingCh = nil
			c.pendingCommand = ""
		}
		c.pendingMu.Unlock()
		c.writeMu.Unlock()
	}

	envelope := map[string]any{"type": "command", "command": command}
	for k, v := range fields {
		envelope[k] = v
	}
	b, err := json.Marshal(envelope)
	if err != nil {
		release()
		return fmt.Errorf("marshal soloist command %s: %w", command, err)
	}

	conn := c.currentConn()
	if conn == nil {
		release()
		return errors.New("soloist: not connected")
	}
	if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
		release()
		return fmt.Errorf("soloist: write %s: %w", command, err)
	}

	select {
	case err := <-respCh:
		release()
		return err
	case <-ctx.Done():
		// The caller is giving up, but Soloist (confirmed against the real protocol: no
		// correlation id exists) may still send a reply naming this same command. If we freed
		// the slot now, a later Command call for the same command name could have its own,
		// genuine reply misattributed to this abandoned one. Instead keep writeMu held - so no
		// new Command can even start - until this reply is drained or a hard upper bound
		// elapses, bounding the race this protocol can't fully rule out rather than leaving it
		// wide open.
		go func() {
			select {
			case err := <-respCh: // drain the stale reply, if it ever arrives; its value doesn't matter
				_ = err
			case <-time.After(soloistCallTimeout):
			}
			release()
		}()
		return ctx.Err()
	}
}

// resolvePending delivers err to the command currently waiting in Command, if any. requireCommand,
// when non-empty, only delivers if it matches the command Command is waiting on - this guards against
// a stray late command_result being misdelivered to a different, unrelated call that started
// afterward (see the ctx.Done() case in Command for the primary defense against that). Soloist's
// error messages don't name a command at all, so callers pass "" for those and rely on strict
// one-at-a-time serialization instead.
func (c *SoloistClient) resolvePending(requireCommand string, err error) {
	c.pendingMu.Lock()
	ch := c.pendingCh
	expected := c.pendingCommand
	c.pendingMu.Unlock()

	if ch == nil {
		return
	}
	if requireCommand != "" && requireCommand != expected {
		return
	}

	select {
	case ch <- err:
	default:
	}
}

// Snapshot returns a copy of the cached playback state.
func (c *SoloistClient) Snapshot() soloistState {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.state
}

func (c *SoloistClient) setConnected(connected bool) {
	c.stateMu.Lock()
	c.state.connected = connected
	c.stateMu.Unlock()
}

// readLoop dispatches every message from conn into the cached state and, for command_result/error
// messages, to whichever Command call is currently waiting. On a read error it marks the client
// disconnected and reconnects with capped exponential backoff - this is deskpad's own resilience on
// top of the fact that Soloist already reconnects its own upstream Spotify session automatically
// (confirmed during the h033 trial: 5 transient "ws_transport_failure" blips over ~2.5 days, each
// recovered by Soloist itself in under a second).
func (c *SoloistClient) readLoop(conn *websocket.Conn) {
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			select {
			case <-c.closed:
				return
			default:
			}

			log.Printf("soloist: websocket read error, reconnecting: %s\n", err.Error())
			c.setConnected(false)
			c.resolvePending("", fmt.Errorf("soloist: connection lost: %w", err))

			conn = c.reconnect()
			if conn == nil {
				return // Close was called while reconnecting.
			}
			continue
		}

		c.dispatch(msg)
	}
}

// reconnect retries dialing with capped exponential backoff until it succeeds or Close is called.
func (c *SoloistClient) reconnect() *websocket.Conn {
	delay := soloistReconnectInitialDelay
	for {
		select {
		case <-c.closed:
			return nil
		case <-time.After(delay):
		}

		ctx, cancel := context.WithTimeout(context.Background(), soloistCallTimeout)
		conn, err := c.dial(ctx)
		cancel()
		if err != nil {
			log.Printf("soloist: reconnect failed, retrying in %s: %s\n", delay, err.Error())
			delay *= 2
			if delay > soloistReconnectMaxDelay {
				delay = soloistReconnectMaxDelay
			}
			continue
		}

		c.connMu.Lock()
		c.conn = conn
		c.connMu.Unlock()
		c.setConnected(true)
		log.Printf("soloist: reconnected\n")
		return conn
	}
}

func (c *SoloistClient) dispatch(msg []byte) {
	var envelope struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(msg, &envelope); err != nil {
		log.Printf("soloist: unable to parse message: %s\n", err.Error())
		return
	}

	switch envelope.Type {
	case "command_result":
		var r struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal(msg, &r); err != nil {
			log.Printf("soloist: unable to parse command_result: %s\n", err.Error())
			return
		}
		c.resolvePending(r.Command, nil)

	case "error":
		var e struct {
			Message string `json:"message"`
		}
		if err := json.Unmarshal(msg, &e); err != nil {
			log.Printf("soloist: unable to parse error message: %s\n", err.Error())
			return
		}
		c.resolvePending("", fmt.Errorf("soloist: %s", e.Message))

	case "auth_state":
		var a struct {
			LoggedIn bool `json:"logged_in"`
			IsActive bool `json:"is_active"`
		}
		if err := json.Unmarshal(msg, &a); err != nil {
			log.Printf("soloist: unable to parse auth_state: %s\n", err.Error())
			return
		}
		c.stateMu.Lock()
		c.state.loggedIn = a.LoggedIn
		c.state.isActive = a.IsActive
		c.stateMu.Unlock()

	case "playback_state":
		var p struct {
			Status   string       `json:"status"`
			Item     *soloistItem `json:"item"`
			Position struct {
				PositionMs int64 `json:"position_ms"`
			} `json:"position"`
			Volume   int  `json:"volume"`
			IsActive bool `json:"is_active"`
			Options  struct {
				Shuffle bool `json:"shuffle"`
			} `json:"options"`
		}
		if err := json.Unmarshal(msg, &p); err != nil {
			log.Printf("soloist: unable to parse playback_state: %s\n", err.Error())
			return
		}
		c.stateMu.Lock()
		c.state.status = p.Status
		c.state.item = p.Item
		c.state.positionMs = p.Position.PositionMs
		c.state.volume = p.Volume
		c.state.isActive = p.IsActive
		c.state.shuffle = p.Options.Shuffle
		c.stateMu.Unlock()

	case "playback_changed":
		var p struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(msg, &p); err != nil {
			log.Printf("soloist: unable to parse playback_changed: %s\n", err.Error())
			return
		}
		c.stateMu.Lock()
		c.state.status = p.Status
		c.stateMu.Unlock()

	case "track_changed":
		var t struct {
			Item *soloistItem `json:"item"`
		}
		if err := json.Unmarshal(msg, &t); err != nil {
			log.Printf("soloist: unable to parse track_changed: %s\n", err.Error())
			return
		}
		c.stateMu.Lock()
		c.state.item = t.Item
		c.stateMu.Unlock()

	case "position_sync":
		var p struct {
			Position struct {
				PositionMs int64 `json:"position_ms"`
			} `json:"position"`
		}
		if err := json.Unmarshal(msg, &p); err != nil {
			log.Printf("soloist: unable to parse position_sync: %s\n", err.Error())
			return
		}
		c.stateMu.Lock()
		c.state.positionMs = p.Position.PositionMs
		c.stateMu.Unlock()

	case "volume_changed":
		var v struct {
			Volume int `json:"volume"`
		}
		if err := json.Unmarshal(msg, &v); err != nil {
			log.Printf("soloist: unable to parse volume_changed: %s\n", err.Error())
			return
		}
		c.stateMu.Lock()
		c.state.volume = v.Volume
		c.stateMu.Unlock()

	case "options_changed":
		var o struct {
			Options struct {
				Shuffle bool `json:"shuffle"`
			} `json:"options"`
		}
		if err := json.Unmarshal(msg, &o); err != nil {
			log.Printf("soloist: unable to parse options_changed: %s\n", err.Error())
			return
		}
		c.stateMu.Lock()
		c.state.shuffle = o.Options.Shuffle
		c.stateMu.Unlock()

	case "device_changed":
		var d struct {
			IsActive bool `json:"is_active"`
		}
		if err := json.Unmarshal(msg, &d); err != nil {
			log.Printf("soloist: unable to parse device_changed: %s\n", err.Error())
			return
		}
		c.stateMu.Lock()
		c.state.isActive = d.IsActive
		c.stateMu.Unlock()

		// auth_state, playback_state etc. above cover everything SoloistMediaPlayer needs; other
		// known event types (queue_changed) aren't used by the MediaPlayerController surface and are
		// intentionally ignored here.
	}
}
