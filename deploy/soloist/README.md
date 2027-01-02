# Deploying Soloist

deskpad's `soloist` playback control needs Spotify's official **Soloist** Connect receiver running on the host that
plays the audio. Unlike spotifyd (see [../spotifyd](../spotifyd/README.md)), Soloist is closed-source and
distributed directly by Spotify to developers accepted into its program - there is nothing here to build, and
nothing in this directory may be redistributed further. This README only covers installing and running the binary
you download yourself and wiring deskpad's own config and systemd units around it.

Tested against Soloist 2.0.0.x on Ubuntu 24.04 (aarch64). A Spotify Premium account and developer-program access
are required.

## Why Soloist instead of spotifyd

spotifyd (unofficial, librespot-based) has a known, unfixed upstream bug
([librespot#1700](https://github.com/librespot-org/librespot/issues/1700)): its Connect "dealer" websocket can
silently hang - the process looks healthy, but the device vanishes from the Connect picker and never recovers on
its own. Soloist is Spotify's own official receiver; a multi-day hands-on trial saw it self-heal from every
websocket transport blip it hit, in under a second each time.

The tradeoff: Soloist's **API key and build both expire 90 days after being generated, with no renewal
automation possible** - only a human, logged into the Spotify developer dashboard, can generate a new one. deskpad
surfaces the countdown (`soloist.key-issued-on`, below) in `/status` and the web UI specifically so this doesn't
turn into a surprise outage; there is no way to avoid the manual renewal itself.

## 1. Get the binary and an API key

Both come from the Spotify developer dashboard, which requires Soloist program access:

1. Download the build for your platform.
2. Generate an API key for it.

Extract the tarball and place the `soloist` binary at `~/.local/bin/soloist`.

## 2. Provision the API key

```sh
mkdir -p ~/.deskpad
umask 077 && cat > ~/.deskpad/soloist-api-key    # paste the key, then Ctrl-D on its own line
~/.local/bin/soloist setup-api-key < ~/.deskpad/soloist-api-key
```

`setup-api-key` reads the key from stdin and stores it permanently next to Soloist's own data (default
`~/.local/share/soloist`) - this avoids the key ever showing up in `ps aux` the way a `-k` CLI flag would. It only
needs to be run once per key; the systemd unit below never passes the key directly.

## 3. Install the systemd units

```sh
mkdir -p ~/.config/systemd/user
cp soloist.service soloist-watchdog.service soloist-watchdog.timer ~/.config/systemd/user/
cp soloist-watchdog.sh ~/.deskpad/
chmod +x ~/.deskpad/soloist-watchdog.sh
systemctl --user daemon-reload
systemctl --user enable --now soloist.service soloist-watchdog.timer
sudo loginctl enable-linger "$USER"    # start at boot without logging in
```

`soloist.service` binds the WebSocket control API to a fixed `127.0.0.1:5934` (it has no authentication of its
own, so it must never be exposed beyond loopback) under a distinct device name, `deskpad-soloist` - change both to
match your `deskpad.yaml` if you use different values. `soloist-watchdog.timer` runs a liveness probe every 60s
and restarts the service if `soloist ctl status` fails or times out; see the comment in
[soloist-watchdog.sh](soloist-watchdog.sh) for why this doesn't try to detect the same specific failure spotifyd's
own watchdog does.

The first run authenticates via Zeroconf the first time Spotify is cast to this device from any client - no
separate `soloist ctl --pair` step is needed for normal daemon operation.

## 4. Point deskpad at it

```yaml
playback:
  control: soloist
  connect-device: deskpad-soloist   # must match the -n flag in soloist.service

soloist:
  ws-addr: 127.0.0.1:5934           # must match the --ws flag in soloist.service; this is the default
  key-issued-on: "2026-12-12"       # the date you generated the key in step 1 - drives the /status expiry warning
```

Restart deskpadd. Unlike spotifyd, `playback.connect-device` is **required** in `soloist` mode: Soloist has no
local "open this URI yourself" fallback, so without a Connect device to launch playlists onto, they could never
start.

## Verifying

```sh
systemctl --user is-active soloist.service soloist-watchdog.timer
~/.local/bin/soloist ctl status       # expect "logged in: yes" and the ws port listening
journalctl --user -u soloist.service -f
```

Spotify's own device list (any Spotify client, or `GET /v1/me/player/devices`) should show the configured device
name once deskpad has launched something onto it.

## Renewing the API key (every ~90 days)

There is no automated path for this - it's a dashboard action only:

1. Generate a new API key and re-download the build from the developer dashboard.
2. Repeat step 2 above (`setup-api-key`) with the new key, and replace `~/.local/bin/soloist` with the new build.
3. `systemctl --user restart soloist.service`.
4. Update `soloist.key-issued-on` in `deskpad.yaml` to today's date and restart deskpadd, so the `/status` countdown
   resets.

`/status` and the web UI start warning 14 days before `key-issued-on` + 90 days, and flag it as expired past that.

## Troubleshooting

- **`soloist: command not found`**: `~/.local/bin` usually isn't on `PATH` for a non-interactive shell (e.g. over
  `ssh host cmd`); the systemd unit uses the full path regardless, so this only affects running `soloist ctl`
  by hand.
- **`device '<name>' not found` from deskpad**: Soloist isn't running, isn't logged in, or `playback.connect-device`
  doesn't match the `-n` flag in `soloist.service`; check `soloist ctl status` and the journal.
- **Expired key or build**: Soloist exits or refuses to authenticate once either passes 90 days old; see
  "Renewing the API key" above - there's no partial/automatic recovery.
