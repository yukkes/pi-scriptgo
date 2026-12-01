#!/bin/bash
# End-to-end test of the generated pi binary in print mode (-p) against a
# mock OpenAI-compatible SSE server (mock.mjs).
#
#   test/e2e/run.sh                 check expected stdout of each scenario
#   PI_NODE_CLI=path/to/dist/cli.js test/e2e/run.sh
#                                   also run upstream Pi on Node and diff the
#                                   request bodies and stdout (parity)
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
PI=${PI_BIN:-$ROOT/.work/bin/pi}
PORT=${MOCK_PORT:-18431}
WORK=$(mktemp -d)
trap 'kill $MOCK 2>/dev/null; rm -rf "$WORK"' EXIT

mkdir -p "$WORK/agent" "$WORK/cwd"
cat > "$WORK/agent/models.json" <<J
{ "providers": { "mock": { "baseUrl": "http://127.0.0.1:$PORT/v1", "api": "openai-completions", "apiKey": "x", "models": [ { "id": "mock-model" } ] } } }
J

MOCK=
start_mock() {
	[ -n "$MOCK" ] && kill $MOCK 2>/dev/null && wait $MOCK 2>/dev/null
	mkdir -p "$1"
	MOCK_DUMP=$1 node "$HERE/mock.mjs" "$PORT" 2>/dev/null &
	MOCK=$!
	for _ in $(seq 50); do (echo > /dev/tcp/127.0.0.1/$PORT) 2>/dev/null && return; sleep 0.1; done
}

run_pi() { # bin dumpdir stdin prompt
	local bin=$1 dump=$2 input=$3 prompt=$4
	start_mock "$dump"
	(cd "$WORK/cwd" && printf '%s' "$input" | PI_CODING_AGENT_DIR="$WORK/agent" timeout 60 $bin -p --model mock/mock-model "$prompt") > "$dump.out" 2>&1
}

fail=0
scenario() { # name stdin prompt expected-stdout
	local name=$1 input=$2 prompt=$3 want=$4
	rm -rf "$WORK/sessions" "$WORK/agent/sessions"
	run_pi "$PI" "$WORK/go/$name" "$input" "$prompt"
	local got
	got=$(cat "$WORK/go/$name.out")
	if [ "$got" != "$want" ]; then
		echo "FAIL $name: stdout"; echo "  want: $want"; echo "  got:  $got" | head -20; fail=1
	fi
	if [ -n "${PI_NODE_CLI:-}" ]; then
		rm -rf "$WORK/agent/sessions"
		run_pi "node $PI_NODE_CLI" "$WORK/node/$name" "$input" "$prompt"
		if [ "$(ls "$WORK/node/$name" | wc -l)" != "$(ls "$WORK/go/$name" | wc -l)" ] || [ -z "$(ls "$WORK/node/$name")" ]; then
			echo "FAIL $name: request count node=$(ls "$WORK/node/$name" | wc -l) go=$(ls "$WORK/go/$name" | wc -l)"; fail=1
		fi
		for r in "$WORK/node/$name"/req*.json; do
			[ -e "$r" ] || continue
			local b; b=$(basename "$r")
			if ! diff <(python3 "$HERE/norm.py" "$r") <(python3 "$HERE/norm.py" "$WORK/go/$name/$b" 2>/dev/null) > "$WORK/diff"; then
				echo "FAIL $name: request $b differs from Node"; head -30 "$WORK/diff"; fail=1
			fi
		done
		if ! diff -q "$WORK/node/$name.out" "$WORK/go/$name.out" > /dev/null; then
			echo "FAIL $name: stdout differs from Node"; diff "$WORK/node/$name.out" "$WORK/go/$name.out" | head -10; fail=1
		fi
	fi
	[ $fail = 0 ] && echo "ok   $name"
}

scenario text "" "hi" "Hello from mock"
scenario tool-call "" "run TOOL please" "Tool said: tool-output-42"
scenario stdin "piped" "hi" "Hello from mock"
exit $fail
