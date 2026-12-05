#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Writes plugins/whatsapp/connector/go.work (gitignored) so the connector builds against a local
# Peppy checkout. PEPPY_SRC must name the root of a Peppy repository checkout.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
src=${PEPPY_SRC:?PEPPY_SRC must name a Peppy checkout}
bridge="$src/services/connector/bridge"

if [ ! -f "$bridge/go.mod" ]; then
	echo "go-work.sh: $bridge/go.mod not found; check PEPPY_SRC" >&2
	exit 1
fi

cat > "$root/plugins/whatsapp/connector/go.work" <<WORK
go 1.26.0

use (
	.
	$bridge
)
WORK
echo "wrote $root/plugins/whatsapp/connector/go.work"
sh "$root/plugins/whatsapp/connector/prepare-whatsmeow.sh"
