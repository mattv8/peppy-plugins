#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
set -euo pipefail
umask 022
export LC_ALL=C

: "${COMPANION_REPO:?}" "${COMPANION_REVISION:?}" "${PEPPY_REPO:?}" "${PEPPY_REVISION:?}" "${OUTPUT:?}"
work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/whatsapp-source.XXXXXX")
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/tree/companion" "$work/tree/peppy"
git -C "$COMPANION_REPO" archive "$COMPANION_REVISION" | tar -xf - -C "$work/tree/companion"
git -C "$PEPPY_REPO" archive "$PEPPY_REVISION" services/connector/bridge | tar -xf - -C "$work/tree/peppy"
connector="$work/tree/companion/plugins/whatsapp/connector"
sh "$connector/prepare-whatsmeow.sh"
cat > "$work/tree/go.work" <<'WORK'
go 1.26.0

use (
	./companion/plugins/whatsapp/connector
	./peppy/services/connector/bridge
)
WORK
(cd "$work/tree" && go work vendor)
timestamp=$(git -C "$COMPANION_REPO" show -s --format=%ct "$COMPANION_REVISION")
[[ "$timestamp" =~ ^[0-9]+$ ]]
tar --sort=name --mtime="@$timestamp" --owner=0 --group=0 --numeric-owner \
  --mode='a+rX,u+w,go-w' --format=gnu \
  -cf - -C "$work/tree" . | gzip -n > "$OUTPUT"
test -s "$OUTPUT"
mkdir -p "$work/offline" "$work/empty-modcache" "$work/go-cache"
tar -xzf "$OUTPUT" -C "$work/offline"
(
  cd "$work/offline/companion/plugins/whatsapp/connector"
  GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOMODCACHE="$work/empty-modcache" \
    GOCACHE="$work/go-cache" CGO_ENABLED=1 go build -mod=vendor -o "$work/bridge" ./cmd/peppy-connector-bridge-whatsapp
)
