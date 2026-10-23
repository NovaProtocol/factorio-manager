#!/bin/sh
set -eu

# The manager process owns the node master and every Factorio instance. There is no second
# binary to start: the manager calls node.Start() before it opens its own API.
exec /opt/docker-entrypoint.sh
