#!/bin/bash
# Transpile, build, and optionally verify any unmodified upstream Pi release
# tag (e.g. 1.5.0, 1.6.0, 1.7.0, 1.8.0) using the zero-patch pipeline.
#
# Usage:
#   scripts/build-version.sh <version> [--prepare] [--verify] [extra go build flags...]
#
# Environment overrides:
#   SCRIPTGO   path to scriptgo binary (built from ../scriptgo if unset)
#   OUT        output pi binary path (default: .work/bin/pi-<version>)
set -euo pipefail

if [ $# -lt 1 ]; then
	echo "usage: $0 <version> [--prepare] [--verify] [extra go build flags...]" >&2
	exit 2
fi

VERSION="$1"
shift

PREPARE=0
VERIFY=0
BUILD_FLAGS=()
while [ $# -gt 0 ]; do
	case "$1" in
	--prepare)
		PREPARE=1
		shift
		;;
	--verify)
		VERIFY=1
		shift
		;;
	*)
		BUILD_FLAGS+=("$1")
		shift
		;;
	esac
done

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

PI_DIR="$ROOT/.work/pi-$VERSION"
if [ "$PREPARE" = "1" ] || [ ! -d "$PI_DIR" ]; then
	node scripts/prepare-src.mjs "$VERSION"
fi

# Verify upstream Pi source tree has zero patches/modifications.
if [ -d "$PI_DIR/.git" ]; then
	DIRTY=$(git -C "$PI_DIR" status --porcelain --untracked-files=no)
	if [ -n "$DIRTY" ]; then
		echo "error: upstream Pi tree $PI_DIR has modified tracked files:" >&2
		echo "$DIRTY" >&2
		exit 1
	fi
fi

# Hydrate upstream provider model catalog JSON if not already hydrated.
if [ -f "$PI_DIR/packages/ai/catalog/generate.ts" ] && [ ! -d "$PI_DIR/packages/ai/src/providers/data" ]; then
	(cd "$PI_DIR/packages/ai" && node catalog/generate.ts --strict --data-only)
fi

# Build scriptgo CLI from ../scriptgo unless SCRIPTGO is explicitly overridden.
if [ -z "${SCRIPTGO:-}" ]; then
	SCRIPTGO="$ROOT/.work/bin/scriptgo"
	mkdir -p "$(dirname "$SCRIPTGO")"
	(cd "$ROOT/../scriptgo" && go build -o "$SCRIPTGO" ./gen/cmd/scriptgo)
fi

# Generate version-specific scriptgo config pointing at .work/pi-<version>.
CFG="$ROOT/.work/scriptgo-$VERSION.json"
python3 - "$ROOT/scriptgo.json" "$CFG" "$PI_DIR" <<'PY'
import re, sys
src_path, dst_path, pi_dir = sys.argv[1], sys.argv[2], sys.argv[3]
src = open(src_path, "r", encoding="utf-8").read()
dst = re.sub(r"\.work/pi-[^/\"']+/", pi_dir.rstrip("/") + "/", src)
with open(dst_path, "w", encoding="utf-8") as f:
    f.write(dst)
PY

echo "=== [$VERSION] bindgen --check ==="
"$SCRIPTGO" bindgen -c "$CFG" --check

echo "=== [$VERSION] scan ==="
SCAN_JSON=$("$SCRIPTGO" scan -c "$CFG")
python3 - "$SCAN_JSON" <<'PY'
import json, sys
r = json.loads(sys.argv[1])
print(
    f"scan: {r['files']} files, {r['topLevelStatements']} stmts, "
    f"blocked={r['blockedUnits']}, typed={r['typedPercent']}%"
)
if r["blockedUnits"] != 0:
    print(f"FAIL: blockedUnits={r['blockedUnits']}", file=sys.stderr)
    sys.exit(1)
PY

echo "=== [$VERSION] scriptgo build ==="
rm -rf "$ROOT/gen"
"$SCRIPTGO" build -c "$CFG" -o "$ROOT"

OUT="${OUT:-$ROOT/.work/bin/pi-$VERSION}"
echo "=== [$VERSION] go build -> $OUT ==="
OUT="$OUT" scripts/build-pi.sh "${BUILD_FLAGS[@]}"

if [ "$VERIFY" = "1" ]; then
	echo "=== [$VERSION] Milestone 2 gates ==="
	EXPECT_VERSION="$VERSION" PI_BIN="$OUT" SCRIPTGO="$SCRIPTGO" scripts/check-gates.sh
	echo "=== [$VERSION] extensions smoke ==="
	PI_BIN="$OUT" EXT_DIR="$PI_DIR/packages/coding-agent/examples/extensions" test/extensions/run.sh
	echo "=== [$VERSION] E2E suite ==="
	PI_BIN="$OUT" XTERM_DIR="$PI_DIR" test/e2e/run.sh
fi
