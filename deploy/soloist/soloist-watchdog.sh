#!/bin/bash
# Generic liveness probe for soloist.service. Unlike a wedge-specific detector (see spotifyd's own hung-websocket
# history), this doesn't look for a specific known-bad log line: Soloist has no confirmed equivalent of librespot's
# dealer-websocket wedge (deskpad's own multi-day trial saw its transport blips self-heal every time), so instead
# this just confirms the daemon still answers its own control socket, and restarts it if not.
set -euo pipefail

if ! timeout 10 soloist ctl status >/dev/null 2>&1; then
    logger -t soloist-watchdog "soloist ctl status failed or timed out, restarting soloist.service"
    systemctl --user restart soloist.service
fi
