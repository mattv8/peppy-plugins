#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Checks the licences of every module the WhatsApp connector's build list names (go list -m all,
# minus the Peppy host module and the connector itself) against
# plugins/whatsapp/connector/license-inventory.json. Fails on a module missing from the inventory,
# a stale inventory entry, a version mismatch, a licence outside the allowlist, and a licence file
# whose hash differs from the recorded one. Run after tooling/go-work.sh.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
connector="$root/plugins/whatsapp/connector"
inventory=${LICENSE_INVENTORY:-"$connector/license-inventory.json"}
modules=$(mktemp)
trap 'rm -f "$modules"' EXIT

cd "$connector"
# Module directories are empty until their sources are in the module cache; download them first so
# the licence files exist even on a clean cache.
go mod download
go list -m -f '{{if not .Main}}{{.Path}}	{{.Version}}	{{.Dir}}{{end}}' all | sort -u > "$modules"

python3 - "$inventory" "$modules" <<'PY'
import hashlib
import json
import pathlib
import sys

HOST = "github.com/mattv8/peppy/services/connector/bridge"
# GPL-3.0 is allowed here: the connector binary is GPL-3.0-or-later (decisions, WhatsApp bridge).
# The Peppy host bridge uses a stricter allowlist in services/connector/bridge/check-licenses.sh.
allowed_terms = {
    "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "GPL-3.0", "GPL-3.0-or-later", "ISC",
    "LGPL-3.0", "MIT", "MPL-2.0", "Unlicense",
}

inventory_path, modules_path = map(pathlib.Path, sys.argv[1:])
inventory = json.loads(inventory_path.read_text())

linked = {}
for line in modules_path.read_text().splitlines():
    if not line.strip():
        continue
    path, version, directory = line.split("\t")
    if path == HOST:
        continue
    linked[path] = (version, pathlib.Path(directory))

entries = {entry["path"]: entry for entry in inventory["modules"]}
if len(entries) != len(inventory["modules"]):
    raise SystemExit("license inventory lists a module more than once")
if set(entries) != set(linked):
    missing = sorted(set(linked) - set(entries))
    stale = sorted(set(entries) - set(linked))
    raise SystemExit(f"license inventory does not match the build list: missing {missing}, stale {stale}")

for path, (version, directory) in sorted(linked.items()):
    entry = entries[path]
    if entry["version"] != version:
        raise SystemExit(f"{path}: inventory version {entry['version']} differs from build list {version}")
    for term in entry["licenseFamily"].split(" AND "):
        if term not in allowed_terms:
            raise SystemExit(f"{path}: licence {term!r} is not on the allowlist")
    license_file = directory / entry["licenseFile"]
    if not license_file.is_file():
        raise SystemExit(f"{path}: licence file {entry['licenseFile']} is missing from the module")
    if hashlib.sha256(license_file.read_bytes()).hexdigest() != entry["licenseSha256"]:
        raise SystemExit(f"{path}: licence text differs from the recorded hash")

print(f"licence check passed for {len(linked)} modules")
PY
