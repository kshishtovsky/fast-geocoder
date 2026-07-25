#!/usr/bin/env bash
#
# scripts/e2e_benchmark.sh
#
# End-to-end benchmark of the geocoder pipeline on real-world
# cartographic data (Natural Earth Admin 0 Countries, ~13 MB
# GeoJSON, ~250 countries with multi-polygon geometry).
#
# Steps:
#   1. Download Natural Earth admin-0 countries (GeoJSON) if
#      the data file is missing or older than 7 days.
#   2. Run cmd/builder to convert it into the .bin format.
#   3. Report file sizes and the dp-cli stdout summary.
#
# Usage:
#   scripts/e2e_benchmark.sh                # full run
#   scripts/e2e_benchmark.sh --skip-build   # reuse existing data/

set -euo pipefail

# Locate repo root (script lives in scripts/).
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/.." && pwd)
DATA_DIR="$ROOT/data"
GEOJSON="$DATA_DIR/countries.geojson"
BIN="$DATA_DIR/countries.bin"

# Stable URL — the official Natural Earth vector mirror on
# GitHub. The legacy d2ad6b4ur7yvpq.cloudfront.net URL in
# the original spec is no longer reachable.
URL=${GEOJSON_URL:-"https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_10m_admin_0_countries.geojson"}
TOLERANCE=${TOLERANCE:-0.005}

SKIP_BUILD=0
for arg in "$@"; do
  case "$arg" in
    --skip-build) SKIP_BUILD=1 ;;
  esac
done

mkdir -p "$DATA_DIR"

# 1) Download.
if [[ ! -s "$GEOJSON" ]] || [[ $(find "$GEOJSON" -mmin +10080 2>/dev/null) ]]; then
  echo "[e2e] downloading $URL"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --max-time 120 "$URL" -o "$GEOJSON.tmp" \
      && mv "$GEOJSON.tmp" "$GEOJSON"
  elif command -v wget >/dev/null 2>&1; then
    wget -q --timeout=120 "$URL" -O "$GEOJSON.tmp" \
      && mv "$GEOJSON.tmp" "$GEOJSON"
  else
    echo "e2e: neither curl nor wget found in PATH" >&2
    exit 1
  fi
else
  echo "[e2e] reusing cached $GEOJSON (less than 7 days old)"
fi

echo "[e2e] GeoJSON size:"
ls -lh "$GEOJSON" | awk '{print "  " $5, $9}'

# 2) Build the .bin file via cmd/builder.
if [[ $SKIP_BUILD -eq 0 ]]; then
  echo "[e2e] building $BIN (tolerance=$TOLERANCE)"
  (cd "$ROOT" && go run ./cmd/builder \
    --input  "$GEOJSON" \
    --output "$BIN" \
    --tolerance "$TOLERANCE")
else
  echo "[e2e] skipping build (--skip-build)"
fi

# 3) Report.
echo
echo "=== e2e summary ==="
ls -lh "$GEOJSON" "$BIN" 2>/dev/null | awk '{print $5, $9}'
echo
echo "Run benchmarks:"
echo "  (cd $ROOT && go test -bench=BenchmarkRealDataLookup -benchmem -run='^TestReal' -cpuprofile=/tmp/cpu.prof ./internal/index/...)"
echo
echo "Inspect profile:"
echo "  go tool pprof -top -cum /tmp/cpu.prof"
