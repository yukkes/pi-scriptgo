#!/bin/bash
# End-to-end tests of the generated pi binary against a mock LLM server
# (mock.mjs) that speaks the OpenAI completions/responses, Anthropic and
# Google protocols.
#
#   test/e2e/run.sh [scenario...]   run all (or the named) scenarios and check
#                                   each one's expectations
#   PI_NODE_CLI=path/to/dist/cli.js test/e2e/run.sh
#                                   also run upstream Pi on Node in the same
#                                   environment and diff everything observable:
#                                   request bodies, stdout, stderr, exit codes,
#                                   session files, files in the working
#                                   directory and TUI screens
#   KEEP=1                          keep the work directory for inspection
#   JOBS=N                          scenarios run in parallel (default: CPUs)
#
# Every scenario runs in a fresh agent directory and working directory, so the
# Go and Node runs see identical inputs. Scenarios run in parallel, each with
# its own directories, mock server and port; their output is printed in order.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
PI_GO=${PI_BIN:-$ROOT/.work/bin/pi}
PORT_BASE=${MOCK_PORT:-18431}
XTERM_DIR=${XTERM_DIR:-$ROOT/.work/pi-1.8.0}
WORK=$(mktemp -d)
MOCK=
cleanup() {
	jobs -p | xargs -r kill 2>/dev/null
	if [ -n "${KEEP:-}" ]; then echo "work dir: $WORK"; else rm -rf "$WORK"; fi
}
trap cleanup EXIT

mkdir -p "$WORK/bin" "$WORK/log"
# Stub fd and rg so neither pi downloads them (no network, same screens).
for t in fd rg; do printf '#!/bin/sh\necho "%s 0.0.0"\n' "$t" > "$WORK/bin/$t"; chmod +x "$WORK/bin/$t"; done
export PATH="$WORK/bin:$PATH"
export TZ=UTC LANG=C.UTF-8 PI_OFFLINE=1
unset ANTHROPIC_API_KEY OPENAI_API_KEY GEMINI_API_KEY

start_mock() { # dumpdir
	stop_mock
	mkdir -p "$1"
	if (echo > /dev/tcp/127.0.0.1/$PORT) 2>/dev/null; then
		echo "port $PORT is already in use (set MOCK_PORT)" >&2
		exit 2
	fi
	MOCK_DUMP=$1 node "$HERE/mock.mjs" "$PORT" 2>/dev/null &
	MOCK=$!
	for _ in $(seq 200); do (echo > /dev/tcp/127.0.0.1/$PORT) 2>/dev/null && return; sleep 0.1; done
	echo "mock did not start" >&2
}

stop_mock() {
	if [ -n "$MOCK" ]; then kill $MOCK 2>/dev/null; wait $MOCK 2>/dev/null; MOCK=; fi
}

fresh_env() {
	rm -rf "$AGENT" "$CWD"
	mkdir -p "$AGENT" "$CWD"
	local u=http://127.0.0.1:$PORT
	cat > "$AGENT/models.json" <<J
{ "providers": {
  "mock": { "baseUrl": "$u/v1", "api": "openai-completions", "apiKey": "x",
    "models": [ { "id": "mock-model" }, { "id": "mock-reasoner", "reasoning": true } ] },
  "mock-resp": { "baseUrl": "$u/v1", "api": "openai-responses", "apiKey": "x",
    "models": [ { "id": "resp-model", "reasoning": true } ] },
  "mock-anth": { "baseUrl": "$u", "api": "anthropic-messages", "apiKey": "x",
    "models": [ { "id": "anth-model", "reasoning": true } ] },
  "mock-goog": { "baseUrl": "$u/v1beta", "api": "google-generative-ai", "apiKey": "x",
    "models": [ { "id": "goog-model", "reasoning": true } ] }
} }
J
	printf 'seed line 1\nseed line 2\n' > "$CWD/seed.txt"
}

# pi ARGS...: run the pi under test in the working directory; stdin is passed
# through. Output goes to $OUT/<step>.out/.err/.code, one step per call.
pi() {
	STEP=$((STEP + 1))
	(cd "$CWD" && PI_CODING_AGENT_DIR="$AGENT" timeout 60 $PI "$@") > "$OUT/$STEP.out" 2> "$OUT/$STEP.err"
	echo $? > "$OUT/$STEP.code"
}

# tui KEYS-SCRIPT ARGS...: drive interactive pi in a pty (see tui.py) and
# save the rendered screens.
tui() {
	STEP=$((STEP + 1))
	local keys=$1; shift
	(cd "$CWD" && PI_CODING_AGENT_DIR="$AGENT" timeout 120 python3 "$HERE/tui.py" "$OUT/$STEP" "$keys" -- $PI "$@") > "$OUT/$STEP.tui.log" 2>&1
	echo $? > "$OUT/$STEP.code"
	for raw in "$OUT/$STEP".screen*.raw; do
		[ -e "$raw" ] && node "$HERE/screen.mjs" "$raw" "$XTERM_DIR" > "${raw%.raw}.txt" && rm "$raw"
	done
}

# collect: snapshot sessions and working-directory files after a scenario.
collect() {
	local f
	mkdir -p "$OUT/sessions" "$OUT/files"
	if [ -d "$AGENT/sessions" ]; then
		local i=0
		# Session file names start with their creation time.
		find "$AGENT/sessions" -name '*.jsonl' | sort | while read -r f; do
			i=$((i + 1))
			cp "$f" "$OUT/sessions/s$i.jsonl"
		done
		ls "$AGENT/sessions" > "$OUT/sessions/dirs.txt"
	fi
	(cd "$CWD" && find . -type f ! -path './.pi/*' | sort | while read -r f; do echo "== $f"; head -c 20000 "$f"; done) > "$OUT/files/cwd.txt"
}

FAILED=()
fail() { echo "FAIL $NAME: $*"; FAILED+=("$NAME"); }

# expect FILE REGEX: the Go run's FILE (relative to its output dir) matches.
expect() {
	grep -qE -- "$2" "$GO_OUT/$1" 2>/dev/null || { fail "$1 does not match /$2/"; head -c 600 "$GO_OUT/$1" 2>/dev/null | sed 's/^/    /'; }
}
expect_not() {
	! grep -qE -- "$2" "$GO_OUT/$1" 2>/dev/null || fail "$1 matches /$2/"
}

run_impl() { # impl-dir pi-command scenario-function
	OUT=$WORK/$1/$NAME
	PI=$2
	STEP=0
	mkdir -p "$OUT"
	fresh_env
	start_mock "$OUT/req"
	"$3" < /dev/null
	collect
}

compare() {
	local g=$WORK/go/$NAME n=$WORK/node/$NAME f rel
	(cd "$n" && find . -type f | sort) > "$WORK/log/$NAME.nfiles"
	(cd "$g" && find . -type f | sort) > "$WORK/log/$NAME.gfiles"
	if ! diff "$WORK/log/$NAME.nfiles" "$WORK/log/$NAME.gfiles" > "$WORK/log/$NAME.diff"; then
		fail "different artifacts (< node, > go)"; sed 's/^/    /' "$WORK/log/$NAME.diff" | head -20
	fi
	while read -r rel; do
		f=${rel#./}
		[ -e "$g/$f" ] || continue
		if ! diff <(python3 "$HERE/norm.py" "$n/$f" "$SW") <(python3 "$HERE/norm.py" "$g/$f" "$SW") > "$WORK/log/$NAME.diff"; then
			if grep -qxF "$NAME/$f" "$HERE/known-diffs.txt"; then
				echo "known $NAME: $f differs from Node (known-diffs.txt)"
			else
				fail "$f differs from Node (< node, > go)"; sed 's/^/    /' "$WORK/log/$NAME.diff" | head -${DIFF_LINES:-30}
			fi
		elif grep -qxF "$NAME/$f" "$HERE/known-diffs.txt"; then
			echo "note $NAME: $f now matches Node; remove it from known-diffs.txt"
		fi
	done < "$WORK/log/$NAME.nfiles"
}

scenario() { # name function port: runs in its own subshell; exit 1 on failure
	NAME=$1 PORT=$3
	# Its own temporary directory, as short as $WORK: paths on TUI screens
	# wrap at the same place as in a sequential run.
	SW=$(mktemp -d)
	AGENT=$SW/agent CWD=$SW/cwd
	GO_OUT=$WORK/go/$NAME
	run_impl go "$PI_GO" "$2"
	if [ -n "${PI_NODE_CLI:-}" ]; then
		run_impl node "node $PI_NODE_CLI" "$2"
		compare
	fi
	stop_mock
	[ -n "${KEEP:-}" ] || rm -rf "$SW"
	"check_$2"
	[ ${#FAILED[@]} = 0 ] && echo "ok   $NAME"
	[ ${#FAILED[@]} = 0 ]
}

M="--model mock/mock-model"

# ---- print mode ---------------------------------------------------------------

text() { pi -p $M "hi"; }
check_text() { expect 1.out '^Hello from mock$'; expect 1.code '^0$'; }

tool_call() { pi -p $M "run TOOL please"; }
check_tool_call() { expect 1.out '^Tool said: tool-output-42$'; }

stdin() { printf 'piped' | pi -p $M "hi"; }
check_stdin() { expect 1.out 'Hello from mock'; expect req/req1.json 'piped'; }

fs_tools() { pi -p $M "SCRIPT:fs"; }
check_fs_tools() { expect files/cwd.txt 'BETA'; expect 1.out '^done: '; expect req/req4.json 'BETA'; }

tool_errors() { pi -p $M "SCRIPT:errors"; }
check_tool_errors() { expect req/req2.json 'ENOENT|not found|No such file'; expect 1.out '^done: '; }

parallel_tools() { pi -p $M "SCRIPT:multi"; }
check_parallel_tools() { expect req/req2.json 'one'; expect req/req2.json 'two'; }

big_output() { pi -p $M "SCRIPT:big"; }
check_big_output() { expect req/req2.json 'truncated|Truncated|lines'; }

json_mode() { pi --mode json -p $M "run TOOL please"; }
check_json_mode() { expect 1.out '"type":"agent_end"'; expect 1.out 'tool_execution_end'; }

thinking() { pi -p --model mock/mock-reasoner --thinking high "THINK"; }
check_thinking() { expect 1.out 'Thought about it.'; expect req/req1.json 'reasoning'; }

http_error() { pi -p $M "ERROR400"; }
check_http_error() { expect_not 1.code '^0$'; expect 1.err '400|mock error'; }

for api in resp anth goog; do
	eval "api_${api}_text() { pi -p --model mock-$api/$api-model 'hi'; }"
	eval "check_api_${api}_text() { expect 1.out '^Hello from mock\$'; }"
	eval "api_${api}_tool() { pi -p --model mock-$api/$api-model 'run TOOL please'; }"
	eval "check_api_${api}_tool() { expect 1.out '^Tool said: tool-output-42\$'; }"
	eval "api_${api}_fs() { pi --mode json -p --model mock-$api/$api-model 'SCRIPT:fs'; }"
	eval "check_api_${api}_fs() { expect files/cwd.txt 'BETA'; }"
	eval "api_${api}_think() { pi --mode json -p --model mock-$api/$api-model --thinking medium 'THINK'; }"
	eval "check_api_${api}_think() { expect 1.out 'Let me ponder this'; expect 1.out 'Thought about it'; }"
done

# ---- sessions -----------------------------------------------------------------

session_continue() { pi -p $M "first hi"; pi -p $M -c "run TOOL again"; pi -p $M --continue "and hi"; }
check_session_continue() { expect req/req2.json 'first hi'; expect req/req3.json 'tool-output-42'; expect 3.out 'Hello from mock'; }

session_flags() {
	pi -p $M --no-session "ephemeral"
	pi -p $M --name "My Session" "named"
	pi -p $M --session-id 0123abcd-0000-4000-8000-000000000001 "by id"
	pi -p $M --session-id 0123abcd-0000-4000-8000-000000000001 "by id again"
	pi -p $M --session 0123abcd "partial id"
}
check_session_flags() { expect req/req5.json 'by id again'; expect sessions/dirs.txt '.'; }

export_html() {
	pi -p $M "run TOOL please"
	local f; f=$(find "$AGENT/sessions" -name '*.jsonl' | head -1)
	pi --export "$f" "$CWD/out.html"
}
check_export_html() { expect 2.code '^0$'; expect files/cwd.txt 'Session Export'; }

# ---- prompt assembly ----------------------------------------------------------

system_prompt() {
	pi -p $M --system-prompt "You are a test." --append-system-prompt "Extra rule." "hi"
	printf 'Project rule: be brief.\n' > "$CWD/AGENTS.md"
	pi -p $M "hi"
	pi -p $M --no-context-files "hi"
}
check_system_prompt() { expect req/req1.json 'You are a test'; expect req/req2.json 'be brief'; expect_not req/req3.json 'be brief'; }

tool_flags() {
	pi -p $M --no-tools "hi"
	pi -p $M --tools read,ls "hi"
	pi -p $M --exclude-tools bash,edit "hi"
	pi -p $M --no-builtin-tools "hi"
}
check_tool_flags() { expect_not req/req1.json '"tools"'; expect req/req2.json '"ls"'; expect_not req/req3.json '"bash"'; }

file_args() { printf 'attached content xyz\n' > "$CWD/att.md"; pi -p $M @att.md "summarize"; pi -p $M @missing.md "x"; }
check_file_args() { expect req/req1.json 'attached content xyz'; }

templates_skills() {
	mkdir -p "$CWD/tpl" "$CWD/sk/demo"
	printf -- '---\ndescription: Greets someone\n---\nPlease greet $1 warmly.\n' > "$CWD/tpl/greet.md"
	printf -- '---\nname: demo\ndescription: A demo skill for tests\n---\n# Demo\nDo demo things.\n' > "$CWD/sk/demo/SKILL.md"
	pi -p $M --prompt-template "$CWD/tpl" "/greet world"
	pi -p $M --skill "$CWD/sk/demo" "hi"
	pi -p $M --skill "$CWD/sk/demo" "/skill:demo now"
}
check_templates_skills() { expect req/req1.json 'greet world warmly'; expect req/req2.json 'A demo skill'; expect req/req3.json 'Do demo things'; }

extensions() {
	cat > "$CWD/greeting.ts" <<'TS'
export function formatGreeting(word: string, who: string): string {
	return `${word}, ${who}!`;
}
TS
	cat > "$CWD/demo-ext.ts" <<'TS'
import { Type } from "@earendil-works/pi-ai";
import { defineTool, type ExtensionAPI } from "@earendil-works/pi-coding-agent";

export default function (pi: ExtensionAPI) {
	pi.registerFlag("ext-greeting", { description: "Greeting word", type: "string", default: "Hello" });
	pi.registerTool(
		defineTool({
			name: "greet",
			label: "Greet",
			description: "Greet someone by name",
			parameters: Type.Object({ who: Type.String() }),
			async execute(_id, params) {
				const t = setTimeout(() => {}, 60_000);
				t.unref();
				clearTimeout(t);
				const { formatGreeting } = await import("./greeting.ts");
				const word = String(pi.getFlag("ext-greeting") ?? "Hello");
				return {
					content: [{ type: "text", text: formatGreeting(word, params.who) }],
					details: { word, who: params.who },
				};
			},
		}),
	);
}
TS
	pi -p $M -e "$CWD/demo-ext.ts" --ext-greeting "Ahoy" "SCRIPT:ext"
}
check_extensions() { expect 1.code '^0$'; expect 1.out '^done: Ahoy, Pi!$'; }

bundled_extensions() {
	local ex="$XTERM_DIR/packages/coding-agent/examples/extensions"
	pi -p $M -e "$ex/hello.ts" "SCRIPT:hello"
	pi -p $M -e "$ex/todo.ts" "SCRIPT:todo"
	pi -p $M -e "$ex/input-transform.ts" "?quick hello"
	pi -p $M -e "$ex/built-in-tool-renderer.ts" "SCRIPT:read_seed"
}
check_bundled_extensions() {
	expect 1.code '^0$'; expect 1.out '^done: Hello, Pi!$'
	expect 2.code '^0$'; expect 2.out 'ship it'
	expect 3.code '^0$'; expect req/req6.json 'Respond briefly in 1-2 sentences: hello'
	expect 4.code '^0$'; expect 4.out 'seed line 1'
}

# ---- other CLI entry points ---------------------------------------------------

cli_misc() {
	pi --version
	pi --help
	pi --list-models
	pi --list-models anth
	pi -p --model nosuch/model "hi"
	pi --bogus-flag
	pi list
}
check_cli_misc() { expect 1.out '^[0-9]+\.[0-9]+\.[0-9]+'; expect 3.out 'mock-model'; expect 4.out 'anth-model'; }

rpc() {
	{
		echo '{"id":"1","type":"get_state"}'
		echo '{"id":"2","type":"prompt","message":"run TOOL please"}'
		sleep 3
		echo '{"id":"3","type":"get_messages"}'
		echo '{"id":"4","type":"get_session_stats"}'
		echo '{"id":"5","type":"set_thinking_level","level":"high"}'
		echo '{"id":"6","type":"get_available_models"}'
		echo '{"id":"7","type":"bash","command":"echo from-rpc"}'
		echo '{"id":"8","type":"nonsense"}'
		sleep 1
	} | pi --mode rpc $M
}
check_rpc() { expect 1.out '"id":"1"'; expect 1.out 'tool-output-42'; expect 1.out 'from-rpc'; }

# ---- interactive TUI ----------------------------------------------------------

tui_basic() { tui 'type hi; enter; wait Hello from mock; screen' $M; }
check_tui_basic() { expect 1.screen1.txt 'Hello from mock'; }

tui_tool() { tui 'type run TOOL please; enter; wait Tool said; screen' $M; }
check_tui_tool() { expect 1.screen1.txt 'Tool said: tool-output-42'; }

tui_think() { tui 'type THINK; enter; wait Thought about it; screen' --model mock/mock-reasoner --thinking high; }
check_tui_think() { expect 1.screen1.txt 'Thought about it'; }

EMOJI='ECHO 🎉 👍🏽 👨‍👩‍👧 한국 \u{1F600} end'
emoji() { pi -p $M "$EMOJI"; pi -p --mode json $M "$EMOJI"; }
check_emoji() { expect 1.out 'echo: 🎉 👍🏽'; }

tui_emoji() { tui 'type ECHO 🎉 x👍🏽y 한국; sleep 0.5; screen; enter; wait echo:; screen' $M; }
check_tui_emoji() { expect 1.screen2.txt 'echo: 🎉'; }

markdown() { pi -p $M "MARKDOWN"; }
check_markdown() { expect 1.out 'Markdown done'; }

tui_markdown() { tui 'type MARKDOWN; enter; wait Markdown done; screen' $M; }
check_tui_markdown() { expect 1.screen1.txt 'Markdown done'; }

tui_slash() {
	tui 'type /; sleep 1; screen; key esc; type /hotkeys; enter; sleep 1; screen; type /session; enter; sleep 1; screen; type /name Renamed; enter; sleep 1; screen' $M
}
check_tui_slash() { expect 1.screen3.txt 'Session'; }

tui_model() { tui 'type /model; enter; sleep 1.5; screen; type anth; sleep 1; screen; enter; sleep 1; screen; type hi; enter; wait Hello from mock; screen' $M; }
check_tui_model() { expect 1.screen4.txt 'Hello from mock'; }

tui_editor() {
	tui 'type first line; key shift-enter; type second line; sleep 0.5; screen; key ctrl-u; sleep 0.5; screen; type @se; sleep 1; screen; key tab; sleep 0.5; screen' $M
}
check_tui_editor() { expect 1.screen1.txt 'second line'; }

tui_resume() { pi -p $M "earlier question"; tui 'sleep 1; screen; type hi; enter; wait Hello from mock; screen' $M -c; }
check_tui_resume() { expect 2.screen1.txt 'earlier question'; }

ALL=(text tool_call stdin fs_tools tool_errors parallel_tools big_output json_mode thinking http_error
	api_resp_text api_resp_tool api_resp_fs api_resp_think api_anth_text api_anth_tool api_anth_fs api_anth_think
	api_goog_text api_goog_tool api_goog_fs api_goog_think
	session_continue session_flags export_html system_prompt tool_flags file_args templates_skills extensions bundled_extensions cli_misc rpc
	markdown emoji tui_basic tui_tool tui_think tui_markdown tui_emoji tui_slash tui_model tui_editor tui_resume)
ONLY=("$@")
JOBS=${JOBS:-$(nproc)}
RUN=()
i=0
for s in "${ALL[@]}"; do
	name=${s//_/-}
	if [ ${#ONLY[@]} -gt 0 ] && [[ ! " ${ONLY[*]} " =~ " $name " ]]; then continue; fi
	while [ "$(jobs -rp | wc -l)" -ge "$JOBS" ]; do wait -n; done
	# A port something else listens on (a stale mock) is skipped.
	while (echo > /dev/tcp/127.0.0.1/$((PORT_BASE + i))) 2>/dev/null; do i=$((i + 1)); done
	( scenario "$name" "$s" $((PORT_BASE + i)) > "$WORK/log/$name" 2>&1 ) &
	RUN+=("$name")
	i=$((i + 1))
done
wait
for name in "${RUN[@]}"; do
	cat "$WORK/log/$name"
	grep -q "^ok   $name\$" "$WORK/log/$name" || FAILED+=("$name")
done
if [ ${#FAILED[@]} -gt 0 ]; then
	echo "failed: $(printf '%s\n' "${FAILED[@]}" | sort -u | tr '\n' ' ')"
	exit 1
fi
echo "all scenarios ok"
