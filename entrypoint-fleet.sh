#!/bin/sh
set -eu

# The node master owns the Factorio processes and their API ports. It starts first, on the
# loopback of this container, and the manager reaches it at 127.0.0.1:8080. The games are
# not autostarted; the manager starts them, exactly as before.
/opt/node &
node_pid=$!

# If the manager exits, the node goes with it rather than leaving orphaned games behind.
trap 'kill "$node_pid" 2>/dev/null || true' TERM INT EXIT

exec /opt/docker-entrypoint.sh
