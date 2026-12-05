#!/bin/bash
# Verify Pi's bundled example extensions load and execute cleanly under the
# standalone goja runtime with no Node.js binary on PATH.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
PI_BIN="${PI_BIN:-$ROOT/.work/bin/pi}"
EXT_DIR="${EXT_DIR:-$ROOT/.work/pi-1.8.0/packages/coding-agent/examples/extensions}"

if [ ! -x "$PI_BIN" ]; then
	echo "error: $PI_BIN not found; run scripts/build-pi.sh first" >&2
	exit 1
fi
if [ ! -d "$EXT_DIR" ]; then
	echo "error: $EXT_DIR not found" >&2
	exit 1
fi

python3 - "$PI_BIN" "$EXT_DIR" <<'PY'
import concurrent.futures
import json
import os
import subprocess
import sys
import tempfile

pi_bin, ext_dir = sys.argv[1], sys.argv[2]

# Gondolin is a QEMU micro-VM driver requiring Node >= 23.6 + QEMU + UDP/DNS/TLS sockets.
SKIP = {"README.md", "gondolin"}
entries = sorted(e for e in os.listdir(ext_dir) if e not in SKIP)

# Ensure file-trigger.ts's watched path exists during the smoke test.
trigger_path = "/tmp/agent-trigger.txt"
created_trigger = False
if not os.path.exists(trigger_path):
    open(trigger_path, "w").close()
    created_trigger = True

tmp_root = tempfile.mkdtemp(prefix="pi-ext-verify-")
env = {
    "PATH": "/usr/bin:/bin",
    "HOME": os.path.join(tmp_root, "home"),
    "PI_CODING_AGENT_DIR": os.path.join(tmp_root, "agent"),
}
os.makedirs(env["HOME"], exist_ok=True)
os.makedirs(env["PI_CODING_AGENT_DIR"], exist_ok=True)


def run_rpc(ext_path: str, commands: list[dict]):
    payload = "".join(json.dumps(c) + "\n" for c in commands)
    return subprocess.run(
        [
            pi_bin,
            "--mode", "rpc",
            "--no-session",
            "--no-extensions",
            "--no-skills",
            "--no-prompt-templates",
            "--no-themes",
            "-e", ext_path,
        ],
        input=payload,
        capture_output=True,
        text=True,
        env=env,
        timeout=15,
    )


def probe(name: str):
    p = os.path.join(ext_dir, name)
    try:
        proc = run_rpc(p, [{"type": "get_commands"}, {"type": "get_state"}])
    except subprocess.TimeoutExpired:
        return (name, False, -1, [], ["TIMEOUT"], [])
    cmds, errs = [], []
    has_state = False
    for line in proc.stdout.splitlines():
        try:
            d = json.loads(line)
        except Exception:
            continue
        if d.get("command") == "get_commands" and d.get("success"):
            cmds = [c["name"] for c in d["data"]["commands"]]
        if d.get("command") == "get_state" and d.get("success"):
            has_state = True
        if d.get("type") == "extension_error":
            errs.append(d)
    stderr_lines = [
        l for l in proc.stderr.splitlines()
        if l.strip()
        and not l.startswith("Warning: No models")
        and not l.strip().endswith(("providers.md", "models.md"))
    ]
    ok = proc.returncode == 0 and has_state and not errs and not stderr_lines
    return (name, ok, proc.returncode, cmds, errs, stderr_lines)


try:
    with concurrent.futures.ThreadPoolExecutor(max_workers=4) as ex:
        results = list(ex.map(probe, entries))

    passed = [r for r in results if r[1]]
    failed = [r for r in results if not r[1]]
    print(f"extensions load+session_start: {len(passed)}/{len(results)} ok (PATH=/usr/bin:/bin, no Node.js)")
    for name, _, rc, _, errs, stderr_lines in failed:
        print(f"FAIL {name} (rc={rc}): errs={errs} stderr={stderr_lines}", file=sys.stderr)

    # Also invoke representative non-interactive commands.
    cmd_checks = [
        ("commands.ts", "/commands"),
        ("dynamic-tools.ts", "/add-echo-tool"),
        ("event-bus.ts", "/emit hello"),
        ("bookmark.ts", "/bookmark test"),
        ("todo.ts", "/todos"),
        ("preset.ts", "/preset"),
        ("plan-mode", "/plan"),
    ]
    cmd_failed = 0
    for ext_name, cmd_str in cmd_checks:
        p = os.path.join(ext_dir, ext_name)
        proc = run_rpc(p, [{"type": "prompt", "message": cmd_str}, {"type": "get_state"}])
        errs = []
        for line in proc.stdout.splitlines():
            try:
                d = json.loads(line)
            except Exception:
                continue
            if d.get("type") == "extension_error" or (d.get("type") == "response" and not d.get("success")):
                errs.append(d)
        if proc.returncode != 0 or errs:
            cmd_failed += 1
            print(f"FAIL cmd {ext_name} {cmd_str}: rc={proc.returncode} errs={errs}", file=sys.stderr)
    print(f"extensions command checks: {len(cmd_checks) - cmd_failed}/{len(cmd_checks)} ok")

    if failed or cmd_failed:
        sys.exit(1)
finally:
    if created_trigger and os.path.exists(trigger_path):
        os.remove(trigger_path)
    subprocess.run(["rm", "-rf", tmp_root], check=False)
PY
