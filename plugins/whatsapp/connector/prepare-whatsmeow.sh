#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$root"
version=$(awk '$1 == "go.mau.fi/whatsmeow" { print $2 }' go.mod)
if [ -z "$version" ]; then
	echo "missing pinned whatsmeow version" >&2
	exit 1
fi
download=$(go mod download -json "go.mau.fi/whatsmeow@$version")
source_dir=$(printf '%s\n' "$download" | sed -n 's/^[[:space:]]*"Dir": "\(.*\)",$/\1/p')
if [ -z "$source_dir" ] || [ ! -d "$source_dir" ]; then
	echo "could not find downloaded whatsmeow source" >&2
	exit 1
fi

if command -v shasum >/dev/null 2>&1; then
	shasum -a 256 -c whatsmeow-send-safety.patch.sha256
else
	sha256sum -c whatsmeow-send-safety.patch.sha256
fi

destination="$root/build/third_party/whatsmeow"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for copy in module verify; do
	cp -R "$source_dir" "$tmp/$copy"
	chmod -R u+w "$tmp/$copy"
	(cd "$tmp/$copy" && git apply --no-index "$root/whatsmeow-send-safety.patch")
done
diff -ruN "$tmp/module" "$tmp/verify"
mkdir -p "$(dirname "$destination")"
rm -rf "$destination"
cp -R "$tmp/module" "$destination"
diff -ruN "$tmp/verify" "$destination"
