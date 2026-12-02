#!/bin/bash
# Build the converted upstream tests, run them on Go and Node, and compare.
# usage: test/upstream/run.sh [pkg] [-v]
set -e
cd "$(dirname "$0")/../.."
pkg=${1:-tui}
out=${UPSTREAM_OUT:-.work/upstream}
mkdir -p "$out"
# build.py also compiles the test binaries ($out/<pkg>.test).
UPSTREAM_OUT="$out" python3 test/upstream/build.py | grep -v '^wrote' || true
(cd "gen/upstream/$pkg" && ulimit -v 8000000 && GOMEMLIMIT=3GiB UPSTREAM_RESULTS="$PWD/../../../$out/go_$pkg.json" \
	timeout 900 "../../../$out/$pkg.test" > "../../../$out/go_$pkg.txt" 2>&1) || true
files=$(grep -o '"[a-z0-9-]*\.test\.ts"' "gen/upstream/$pkg/runner_test.go" | tr -d '"')
# Node results are cached until the converted file list changes.
if [ ! -f "$out/node_$pkg.json" ] || [ -n "$UPSTREAM_NODE" ] || [ "$files" != "$(cat "$out/node_$pkg.files" 2>/dev/null)" ]; then
	python3 test/upstream/node_results.py "$pkg" "$out/node_$pkg.json" $files
	echo "$files" > "$out/node_$pkg.files"
fi
python3 test/upstream/compare.py "$out/node_$pkg.json" "$out/go_$pkg.json" $2
