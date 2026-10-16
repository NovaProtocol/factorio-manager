#!/bin/sh
set -eu

# One-shot service. Puts the requested Factorio build in the shared cache so six
# game containers extract from it instead of pulling 61 MB each, and so changing
# FACTORIO_VERSION adds a second cached build rather than invalidating the first.
#
# Exits 0 once the archive is in place, which is what the game servers wait for.

: "${FACTORIO_VERSION:?FACTORIO_VERSION is required}"

CACHE_DIR="${FACTORIO_CACHE:-/cache}"
ARCHIVE="${CACHE_DIR}/factorio-${FACTORIO_VERSION}.tar.xz"

mkdir -p "${CACHE_DIR}"

if [ -s "${ARCHIVE}" ]; then
    echo "already cached: ${ARCHIVE} ($(wc -c < "${ARCHIVE}") bytes)"
    exit 0
fi

echo "downloading Factorio ${FACTORIO_VERSION}"

# Download to a temporary name and rename, so an interrupted fetch never leaves a
# half-written archive that the next start would happily hand to six servers.
curl -fsSL \
    "https://www.factorio.com/get-download/${FACTORIO_VERSION}/headless/linux64" \
    -o "${ARCHIVE}.part"
mv "${ARCHIVE}.part" "${ARCHIVE}"

echo "cached: ${ARCHIVE} ($(wc -c < "${ARCHIVE}") bytes)"
