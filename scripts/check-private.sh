#!/usr/bin/env bash
# This repository is public. Fails if a file holds a hardware address that is not made up.
# Made-up addresses start with 02:00, or 00:00:5e:00:53 (reserved for examples by RFC 7042).
set -euo pipefail
found=$(git ls-files -co --exclude-standard | grep -vE '(^|/)(package-lock\.json|oui[^/]*)$|^internal/webui/dist/' |
  while read -r f; do [ ! -f "$f" ] || grep -HnIoiE '\b([0-9a-f]{2}[:-]){5}[0-9a-f]{2}\b' "$f" || true; done |
  grep -viE ':(02[:-]00[:-]|00:00:5e:00:53:|00:00:00:00:00:00|ff:ff:ff:ff:ff:ff)' || true)
[ -z "$found" ] || { echo "Use a made-up address (02:00:...) instead:"; echo "$found"; exit 1; }
