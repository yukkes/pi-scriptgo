#!/bin/bash
# Verify Milestone 2 size, startup latency, idle TUI RSS, and optional
# scan/bindgen gates for the built pi binary.
#
# Usage:
#   scripts/check-gates.sh [--with-scan] [--config scriptgo.json]
#
# Environment overrides:
#   PI_BIN           path to pi binary (default: .work/bin/pi)
#   SCRIPTGO         path to scriptgo binary (default: .work/bin/scriptgo)
#   EXPECT_VERSION   optional expected --version stdout (e.g. 1.7.0)
#   MAX_TEXT_MB      max .text size in MiB (default: 40)
#   MAX_BIN_MB       max binary size in MiB (default: 60)
#   MAX_STARTUP_MS   max median --version time in ms (default: 200)
#   MAX_RSS_MB       max idle TUI VmRSS after 3s in MiB (default: 80)
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
PI_BIN="${PI_BIN:-$ROOT/.work/bin/pi}"
SCRIPTGO="${SCRIPTGO:-$ROOT/.work/bin/scriptgo}"
CONFIG="$ROOT/scriptgo.json"
WITH_SCAN=0

while [ $# -gt 0 ]; do
	case "$1" in
	--with-scan)
		WITH_SCAN=1
		shift
		;;
	--config)
		CONFIG="$2"
		shift 2
		;;
	*)
		echo "usage: $0 [--with-scan] [--config scriptgo.json]" >&2
		exit 2
		;;
	esac
done

if [ ! -x "$PI_BIN" ]; then
	echo "error: $PI_BIN not found or not executable; run scripts/build-pi.sh first" >&2
	exit 1
fi

if [ "$WITH_SCAN" = "1" ]; then
	if [ ! -x "$SCRIPTGO" ]; then
		echo "error: $SCRIPTGO not found or not executable" >&2
		exit 1
	fi
	"$SCRIPTGO" bindgen -c "$CONFIG" --check
	SCAN_JSON=$("$SCRIPTGO" scan -c "$CONFIG")
	python3 - "$SCAN_JSON" <<'PY'
import json, sys
r = json.loads(sys.argv[1])
print(
    f"scan: {r['files']} files, {r['topLevelStatements']} stmts, "
    f"blocked={r['blockedUnits']}, typed={r['typedPercent']}%"
)
if r["blockedUnits"] != 0:
    print(f"FAIL: blockedUnits={r['blockedUnits']} (gate == 0)", file=sys.stderr)
    sys.exit(1)
PY
fi

python3 - "$PI_BIN" <<'PY'
import fcntl
import os
import pty
import re
import select
import shutil
import struct
import subprocess
import sys
import tempfile
import termios
import time

pi_bin = sys.argv[1]
max_text_mb = float(os.environ.get("MAX_TEXT_MB", "40"))
max_bin_mb = float(os.environ.get("MAX_BIN_MB", "60"))
max_startup_ms = float(os.environ.get("MAX_STARTUP_MS", "200"))
max_rss_mb = float(os.environ.get("MAX_RSS_MB", "80"))
expect_ver = os.environ.get("EXPECT_VERSION", "").strip()

failures = []

# 1. Binary size & ELF .text section
raw_bytes = os.path.getsize(pi_bin)
raw_mib = raw_bytes / (1024 * 1024)

stripped_mib = raw_mib
if shutil.which("strip"):
    with tempfile.NamedTemporaryFile(prefix="pi-strip-", delete=False) as tf:
        strip_path = tf.name
    try:
        shutil.copy2(pi_bin, strip_path)
        subprocess.run(["strip", strip_path], check=True)
        stripped_mib = os.path.getsize(strip_path) / (1024 * 1024)
    finally:
        if os.path.exists(strip_path):
            os.remove(strip_path)

print(f"binary size:       {raw_mib:.2f} MiB unstripped / {stripped_mib:.2f} MiB stripped [gate <= {max_bin_mb:.0f} MiB]")
if stripped_mib > max_bin_mb:
    failures.append(f"stripped binary size {stripped_mib:.2f} MiB > {max_bin_mb:.0f} MiB")

if shutil.which("readelf"):
    out = subprocess.check_output(["readelf", "-S", "-W", pi_bin], text=True)
    sections = {}
    for line in out.splitlines():
        m = re.search(r"\[\s*\d+\]\s+(\S+)\s+\S+\s+[0-9a-f]+\s+[0-9a-f]+\s+([0-9a-f]+)", line)
        if m:
            sections[m.group(1)] = int(m.group(2), 16)
    text_bytes = sections.get(".text", 0)
    gopclntab_bytes = sections.get(".gopclntab", 0)
    text_mib = text_bytes / (1024 * 1024)
    text_mb_dec = text_bytes / 1_000_000
    gopclntab_mib = gopclntab_bytes / (1024 * 1024)
    print(f".text:             {text_mib:.2f} MiB ({text_mb_dec:.2f} MB, 0x{text_bytes:x} bytes) [gate <= {max_text_mb:.0f} MiB]")
    print(f".gopclntab:        {gopclntab_mib:.2f} MiB (0x{gopclntab_bytes:x} bytes)")
    if text_bytes == 0:
        failures.append("could not read .text section size")
    elif text_mib > max_text_mb:
        failures.append(f".text {text_mib:.2f} MiB > {max_text_mb:.0f} MiB")

# 2. --version startup latency (median of 7 runs)
times = []
ver = ""
for _ in range(7):
    t0 = time.perf_counter()
    p = subprocess.run([pi_bin, "--version"], capture_output=True, text=True, check=True)
    times.append((time.perf_counter() - t0) * 1000)
    ver = p.stdout.strip()
times.sort()
median_ms = times[len(times) // 2]
print(f"--version ({ver}): median {median_ms:.1f} ms (min {times[0]:.1f}, max {times[-1]:.1f}) [gate <= {max_startup_ms:.0f} ms]")
if expect_ver and ver != expect_ver:
    failures.append(f"--version {ver!r} != expected {expect_ver!r}")
if median_ms > max_startup_ms:
    failures.append(f"--version median {median_ms:.1f} ms > {max_startup_ms:.0f} ms")

# 3. Idle TUI RSS after 3 seconds (Linux /proc/<pid>/status)
if os.path.isdir("/proc"):
    tmp = tempfile.mkdtemp(prefix="pi-rss-")
    try:
        stub_bin = os.path.join(tmp, "bin")
        os.makedirs(stub_bin)
        for tool in ("fd", "rg"):
            tp = os.path.join(stub_bin, tool)
            with open(tp, "w") as f:
                f.write(f'#!/bin/sh\necho "{tool} 0.0.0"\n')
            os.chmod(tp, 0o755)
        env = os.environ.copy()
        env["PATH"] = stub_bin + ":" + env.get("PATH", "/usr/bin:/bin")
        env["HOME"] = os.path.join(tmp, "home")
        env["PI_CODING_AGENT_DIR"] = os.path.join(tmp, "agent")
        env["PI_OFFLINE"] = "1"
        env["TERM"] = "xterm-256color"
        os.makedirs(env["HOME"])
        os.makedirs(env["PI_CODING_AGENT_DIR"])

        pid, fd = pty.fork()
        if pid == 0:
            os.chdir(tmp)
            os.execvpe(pi_bin, [pi_bin, "--no-session", "--no-extensions", "--no-skills"], env)

        fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))
        buf = bytearray()

        def pump(dur):
            end = time.time() + dur
            while time.time() < end:
                r, _, _ = select.select([fd], [], [], 0.05)
                if r:
                    try:
                        d = os.read(fd, 65536)
                    except OSError:
                        return False
                    if not d:
                        return False
                    buf.extend(d)
            return True

        def clean(b):
            return re.sub(
                rb"\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-B]|\x1b[=>78]",
                b"",
                bytes(b),
            ).decode("utf-8", "replace")

        ready = False
        deadline = time.time() + 15
        while time.time() < deadline:
            if not pump(0.1):
                break
            if re.search(r"v\d+\.\d+\.\d+", clean(buf)):
                ready = True
                break
        if not ready:
            failures.append(f"TUI did not render version header within 15s: {clean(buf)[:200]!r}")
        else:
            pump(3.0)
            status = open(f"/proc/{pid}/status").read()
            rss_kb = int(re.search(r"VmRSS:\s+(\d+)\s+kB", status).group(1))
            hwm_kb = int(re.search(r"VmHWM:\s+(\d+)\s+kB", status).group(1))
            rss_mib = rss_kb / 1024
            hwm_mib = hwm_kb / 1024
            print(f"idle TUI RSS (3s): {rss_mib:.2f} MiB (VmHWM {hwm_mib:.2f} MiB) [gate <= {max_rss_mb:.0f} MiB]")
            if rss_mib > max_rss_mb:
                failures.append(f"idle TUI RSS {rss_mib:.2f} MiB > {max_rss_mb:.0f} MiB")

        try:
            os.kill(pid, 9)
            os.waitpid(pid, 0)
        except Exception:
            pass
        os.close(fd)
    finally:
        shutil.rmtree(tmp, ignore_errors=True)

if failures:
    for msg in failures:
        print(f"FAIL: {msg}", file=sys.stderr)
    sys.exit(1)
print("ok: all Milestone 2 gates passed")
PY
