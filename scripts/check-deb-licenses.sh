#!/bin/sh
set -eu

if [ "$#" -ne 1 ] || [ ! -f "$1" ]; then
  echo "usage: $0 PACKAGE.deb (a single, existing file)" >&2
  exit 2
fi
package=$(dpkg-deb -f "$1" Package)
case "$package" in
  frostyard-chairlift) files='copyright THIRD_PARTY_NOTICES.txt' ;;
  frostyard-chairlift-system-integration) files='copyright' ;;
  *) echo "error: unexpected package $package" >&2; exit 2 ;;
esac
listing=$(dpkg-deb -c "$1")
status=0
for file in $files; do
  path="./usr/share/doc/$package/$file"
  if ! printf '%s\n' "$listing" | awk -v path="$path" '
    $1 == "-rw-r--r--" && $3 > 0 && $NF == path { found = 1 }
    END { exit !found }
  '; then
    echo "error: $1 lacks a non-empty 0644 file at $path" >&2
    status=1
  fi
done
exit "$status"
