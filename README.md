# deskpad

deskpad turns a button grid into a control surface for the media and devices around a desk. The primary client is a
15-button Elgato Stream Deck; a web UI that mirrors the same grid (with PWA support) is served by the same daemon.
Both are equal clients of one control model, and the daemon, `cmd/deskpadd`, wires them to optional integrations
(Spotify and Linux media control, weather, a Divoom Timebox, Bluetooth settings, house device control).

See [AGENTS.md](AGENTS.md) for the code layout, HTTP API, configuration reference and contributor guidance, and
[cmd/deskpadd/example_config.yaml](cmd/deskpadd/example_config.yaml) for a full configuration.

## How it fits together

```mermaid
flowchart TB
  accTitle: deskpad architecture
  accDescr: Clients connect to deskpadd. A local Stream Deck uses HID through StreamDeckSurface; the browser and deskpad-surface use the HTTP API, which sends key presses to the Deck and streams snapshots from WebSurface. The Deck routes key presses to the active screen, screens call controllers, and controllers talk to Spotify, MPRIS, Soloist, PulseAudio, BlueZ, the Timebox, weather-server and house bridges. A house aggregator controls deskpadd through the Bridge gRPC server, which changes screens on the Deck and drives the media controllers.

  subgraph Clients
    direction LR
    SD["Stream Deck<br/>USB on the daemon host"]
    WEB["Browser / PWA"]
    SURF["deskpad-surface<br/>+ Stream Deck on another host"]
    AGG["house aggregator"]
  end

  subgraph DP["deskpadd"]
    SDS["StreamDeckSurface"]
    API["HTTP API :1337<br/>web UI, /api/ui/"]
    WS["WebSurface<br/>snapshot, SSE"]
    BR["Bridge<br/>gRPC server"]
    DECK["Deck<br/>event loop,<br/>active screen"]
    SCR["Screens<br/>key images,<br/>key actions"]
    CTL["Controllers<br/>integrations,<br/>cached state"]
  end

  subgraph Integrations["Integrations (dashed: optional or local mode only)"]
    direction LR
    SPOT["Spotify<br/>Web API"]
    MPRIS["MPRIS player<br/>spotifyd, D-Bus"]
    SOLO["Soloist<br/>WebSocket API"]
    PA["PulseAudio"]
    BLUEZ["BlueZ<br/>D-Bus"]
    TB["Divoom Timebox<br/>Bluetooth"]
    WX["weather-server<br/>gRPC"]
    HB["house bridge<br/>gRPC, mTLS"]
  end

  SD <-->|HID| SDS
  WEB <-->|HTTP + SSE| API
  SURF <-->|HTTP + SSE| API
  AGG -->|"gRPC, mTLS"| BR
  SDS -->|key press| DECK
  API -->|key press| DECK
  DECK -->|snapshots| SDS
  DECK -->|snapshots| WS
  API -->|subscribe| WS
  BR -->|"change screen"| DECK
  BR -->|"media, volume"| CTL
  DECK -->|key press| SCR
  SCR --> CTL
  CTL --> SPOT
  CTL -.-> MPRIS & SOLO & PA & BLUEZ & TB & WX & HB
```

- **Clients** paint the key grid and send key presses. A locally attached Stream Deck talks HID to
  `StreamDeckSurface`. The web UI and `deskpad-surface` (a Stream Deck on another machine) use the HTTP API: key
  presses go straight to the Deck, and the grid comes back from `WebSurface` as a snapshot plus an SSE stream.
- **Deck** owns the active screen. It sends every key press, whichever surface it came from, to that screen and
  pushes every redraw to all surfaces at once, so all clients always show the same thing.
- **Screens** are views: they map each key to an image and an action. **Controllers** do the actual work, calling
  out to the integrations and caching their state.
- **Bridge** is the reverse direction. It lets a house aggregator control this deskpad as a media player device
  (playback, volume, and the active screen). The *house bridge* in the integrations row is the opposite role:
  deskpad as a client, controlling other devices from its house screens.

## Features

- **Media playback**: play/pause, skip, seek and volume, plus a playlist screen populated from `media-playlists`.
  Driven entirely through the Spotify Web API, or locally over MPRIS/PulseAudio or Spotify's own Soloist receiver
  (see [How playback works](#how-playback-works)).
- **Audio output selection**: switch between PulseAudio sinks, or Spotify Connect devices when PulseAudio isn't in use.
- **Bluetooth**: device settings through BlueZ.
- **Weather**: current conditions from a weather-server gRPC endpoint.
- **Divoom Timebox**: clock, temperature, weather and scoreboard display over Bluetooth.
- **House devices**: per-room device list and control screens, talking to a house bridge or aggregator over gRPC.
- **House bridge server**: exposes this deskpad itself to a house aggregator as a media player device (playback,
  volume, and the active screen).
- **Web UI and API**: a browser/PWA mirror of the grid plus a small JSON and SSE API on `web.addr` (default `:1337`).
- **Remote Stream Deck**: drive a Stream Deck plugged into a different machine (see
  [Remote Stream Deck](#remote-stream-deck)).

Every integration except Spotify is optional and is skipped when its config block is missing. Once configured,
the local hardware ones (Stream Deck, Timebox, Bluetooth adapter, D-Bus/PulseAudio under `local` control, and
Soloist's WebSocket API under `soloist` control) must be reachable at startup or deskpadd exits; the network clients
(weather, house) log the failure and carry on without it.

## Getting started

1. **Install Go** at the version in [go.mod](go.mod). On Linux the Stream Deck's HID library also needs the
   `libudev` development headers.
2. **Create a Spotify app** in the Spotify developer dashboard and add `http://127.0.0.1:8037/completeLogin` as a
   redirect URI. Export its credentials; they are read by the Spotify client library for both login and token
   refresh:

   ```sh
   export SPOTIFY_ID=...
   export SPOTIFY_SECRET=...
   ```

3. **Write a config.** Copy [cmd/deskpadd/example_config.yaml](cmd/deskpadd/example_config.yaml) to
   `~/.deskpad/deskpad.yaml` (or `deskpad.yaml` in the directory you run from) and delete the blocks for
   integrations you don't use. Set `use-streamdeck: false` if there is no Stream Deck attached.
4. **Run it and log in.**

   ```sh
   cd cmd/deskpadd
   go run .
   ```

   On first start deskpadd prints a Spotify login URL and listens on `127.0.0.1:8037` for the redirect. The token
   is saved as `token.json` (mode `0600`) in the working directory and reused, and refreshed, after that.
5. **Open the web UI** at `http://localhost:1337/`. Key presses from the browser are disabled until
   `web.auth-token` is set; enter the same token in the page's *Write token* field.

## How playback works

Spotify is involved in every playback setup. `playback.control` chooses how much of the control it does.

| `playback.control` | Spotify's role | Needs | Good for |
|---|---|---|---|
| `spotify` (default) | Controls everything through the Web API | Nothing local | macOS, or any machine that is not playing the audio itself |
| `local` | Only launches media; MPRIS and PulseAudio then control it | Linux, the D-Bus session bus, PulseAudio, and a player such as spotifyd | A headless Linux box wired to speakers |
| `soloist` | Only launches media; Spotify's own Soloist receiver then controls it over its local WebSocket API | A running Soloist process (see [deploy/soloist](deploy/soloist/README.md)); its API key/build expire every 90 days with manual-only renewal | A headless box wired to speakers, without MPRIS's unofficial-receiver risk |

### `local` control

```mermaid
flowchart LR
  subgraph Clients
    SD["Stream Deck<br/>USB HID"]
    WEB["Web UI<br/>browser / PWA"]
  end

  subgraph Host["Linux host (user session)"]
    subgraph DP["deskpadd"]
      LMP["LinuxMediaPlayer<br/>transport, state, volume"]
      SC["SpotifyConnect<br/>launches playlists"]
    end
    SPD["spotifyd<br/>Connect receiver 'deskpad'"]
    PA["PulseAudio"]
  end

  subgraph Spotify["Spotify"]
    API["Web API<br/>deskpad's own app"]
    CONN["Connect"]
  end

  SPK["Speaker<br/>Bluetooth A2DP"]

  SD -->|key press| DP
  WEB -->|HTTP| DP
  LMP -->|PlayURI| SC
  SC -->|"1. list devices, Play(device, playlist)"| API
  API --> CONN
  CONN -->|"2. launch"| SPD
  LMP <-->|"3. MPRIS over D-Bus: play, pause, next, state"| SPD
  SPD -->|"4. audio"| PA
  LMP -->|"5. volume, mute"| PA
  PA --> SPK
```

1. **Launch.** Starting a playlist asks Spotify, with deskpad's own Spotify app, to play it on the named Connect
   device. This is the only call that has to go through Spotify: a Connect receiver such as spotifyd only exposes
   MPRIS once it is the active device, and a third-party player asked to open a playlist makes its own Web API calls
   on a shared, rate-limited client ID.
2. **Everything after is local.** Transport, state and volume use MPRIS and PulseAudio, so they are instant and use
   no API quota. A Spotify Connect launch that fails is returned as an error; it is not retried through MPRIS.
3. **Resilience.** Every MPRIS call has a 2s deadline, so a player that stops answering can't block a key press. The
   player is looked up on the bus when used, so it may start after deskpadd or restart under a new name.

If `playback.connect-device` is not set, the MPRIS player is asked to open the playlist itself (`OpenUri`).

### `soloist` control

```mermaid
flowchart LR
  subgraph Clients
    SD["Stream Deck<br/>USB HID"]
    WEB["Web UI<br/>browser / PWA"]
  end

  subgraph Host["Linux host (user session)"]
    subgraph DP["deskpadd"]
      SMP["SoloistMediaPlayer<br/>transport, state, volume"]
      SC["SpotifyConnect<br/>launches playlists"]
    end
    SOLO["Soloist<br/>Connect receiver 'deskpad-soloist'"]
    PA["PulseAudio"]
  end

  subgraph Spotify["Spotify"]
    API["Web API<br/>deskpad's own app"]
    CONN["Connect"]
  end

  SPK["Speaker<br/>Bluetooth A2DP"]

  SD -->|key press| DP
  WEB -->|HTTP| DP
  SMP -->|PlayURI| SC
  SC -->|"1. list devices, Play(device, playlist)"| API
  API --> CONN
  CONN -->|"2. launch"| SOLO
  SMP <-->|"3. local WebSocket: play, pause, next, state"| SOLO
  SOLO -->|"4. audio"| PA
  SMP -->|"5. volume"| SOLO
```

Same shape as `local` control - Spotify only launches the playlist, everything else is local - but the receiver is
Spotify's own official Soloist instead of spotifyd, controlled over its local WebSocket API instead of MPRIS, and
volume goes through Soloist itself rather than PulseAudio (it only ever touches its own PulseAudio sink-input, never
the shared hardware sink). Unlike `local`, `playback.connect-device` is required: Soloist has no equivalent of
MPRIS's `OpenUri` fallback. See [deploy/soloist](deploy/soloist/README.md) for running Soloist itself, including the
90-day API key/build expiry that has no automated renewal.

### `spotify` control

```mermaid
flowchart LR
  SD["Stream Deck / Web UI"] --> DP["deskpadd<br/>SpotifyMediaPlayer"]
  DP -->|"Web API: play, pause, next, state"| API["Spotify Web API"]
  API --> DEV["Whichever device<br/>Spotify considers active"]
```

### Configuration

```yaml
playback:
  control: local            # spotify | local | soloist
  connect-device: deskpad   # local and soloist only (required for soloist): Spotify Connect device playlists are launched on
  mpris-prefix: org.mpris.MediaPlayer2.spotifyd   # local only: only control players with this D-Bus name prefix

soloist:
  ws-addr: 127.0.0.1:5934    # soloist only: Soloist's local WebSocket API address; this is the default
  key-issued-on: "2026-12-12"   # soloist only: drives the /status API key expiry warning
```

`connect-device` and `mpris-prefix` are ignored, with a warning in the log, where they don't apply to the current
`control` mode (`connect-device` is ignored under `spotify`; `mpris-prefix` is ignored under anything but `local`).
With `control: local`, deskpadd refuses to start if the D-Bus session bus or PulseAudio isn't reachable, rather
than quietly switching modes; with `control: soloist`, `connect-device` is required outright rather than ignored,
since Soloist has no local fallback to open a playlist itself. The older `use-mpris` key still works when
`playback.control` is unset (`true` is `local`, `false` is `spotify`) and logs a deprecation notice.

## Deploying deskpadd

Linux deployment files live in [deploy/](deploy/README.md): installing `deskpadd` as a systemd `--user` service on the
machine with the Stream Deck plugged in. It has to be built on that machine, because the Stream Deck's HID library
needs the target's `libudev` headers and doesn't cross-compile cleanly; `deploy/install.sh --build` does it in place.

## Setting up spotifyd

`local` control needs a Spotify Connect receiver on the machine. [deploy/spotifyd](deploy/spotifyd/README.md) has the
steps to build it as a `.deb`, install it with apt, log in, and run it as a user service.

## Setting up Soloist

`soloist` control needs Spotify's own official Soloist Connect receiver on the machine instead.
[deploy/soloist](deploy/soloist/README.md) has the steps to provision its API key, run it as a user service, and
renew the key/build before they expire (every 90 days, with no automated renewal).

## Remote Stream Deck

The Stream Deck does not have to be plugged into the machine running `deskpadd`. `cmd/deskpad-surface` runs on a
small host next to the Stream Deck (a Raspberry Pi, say), paints the daemon's keys over its HTTP API and sends key
presses back. The daemon and all its integrations stay where they are. See [deploy/surface](deploy/surface/README.md).

## Build and test

```sh
make build           # bin/deskpadd
make build-surface   # bin/deskpad-surface
make test            # go test ./...
```

The D-Bus integration tests in `ui/controllers` run fake MPRIS players on a real session bus and skip themselves
when none is available (set `DESKPAD_REQUIRE_DBUS=1` to make that a failure). CI runs the same checks on every PR,
with a session bus, so they always run there. `cmd/deskpad-surface`'s `TestAgainstLiveDaemon` checks the surface API against a running
daemon when `DESKPAD_SMOKE_SERVER` is set to its base URL.

The house gRPC bindings are vendored in [housepb/](housepb) (wired in with a `replace` in `go.mod`), because the
upstream house repository doesn't commit its generated Go code. Regenerate them with
[scripts/gen-housepb.sh](scripts/gen-housepb.sh) when the upstream `.proto` files change.

## License

See [LICENSE](LICENSE).
