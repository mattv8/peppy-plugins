#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
set -eu

packages=$(mktemp)
trap 'rm -f "$packages"' EXIT
dpkg-query -W -f='${source:Package} ${source:Version}\n' > "$packages"
test -s "$packages"
LC_ALL=C sort -u "$packages" | awk '
  NF != 2 || $1 !~ /^[a-z0-9][a-z0-9+.-]*$/ || $2 !~ /^[a-zA-Z0-9.+:~_-]+$/ {
    print "Invalid Debian source package entry: " $0 > "/dev/stderr"
    failed = 1
    next
  }
  {
    encoded = $2
    gsub(/:/, "%3A", encoded)
    gsub(/\+/, "%2B", encoded)
    printf "%s %s https://snapshot.debian.org/package/%s/%s/\n", $1, $2, $1, encoded
  }
  END { if (failed) exit 1 }
'
