"""Drive pi's interactive TUI in a pseudo-terminal (120x40).

usage: tui.py OUT_PREFIX SCRIPT -- pi-command...

SCRIPT is a ';'-separated list of actions run after the header appears:
  type TEXT    type TEXT
  enter        press Enter
  key NAME     press a key: esc tab up down left right ctrl-c ctrl-d ctrl-u
               ctrl-j shift-enter backspace
  wait TEXT    wait (up to 20s) until TEXT appears in new output
  sleep SECS   let pi run for SECS seconds
  screen       save all terminal output so far to OUT_PREFIX.screenN.raw
               (N counts from 1); screen.mjs renders it
At the end pi is closed with ctrl+c ctrl+c ctrl+d. Exit status 0 when the
header and every awaited text appeared.
"""
import os, pty, re, select, struct, sys, time, fcntl, termios

prefix, script = sys.argv[1], sys.argv[2]
argv = sys.argv[sys.argv.index("--") + 1:]
pid, fd = pty.fork()
if pid == 0:
    os.environ["TERM"] = "xterm-256color"
    os.execvp(argv[0], argv)
fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))
buf = b""
mark = 0  # where "wait" starts looking

KEYS = {
    "esc": b"\x1b", "tab": b"\t", "enter": b"\r", "backspace": b"\x7f",
    "up": b"\x1b[A", "down": b"\x1b[B", "right": b"\x1b[C", "left": b"\x1b[D",
    "ctrl-c": b"\x03", "ctrl-d": b"\x04", "ctrl-u": b"\x15", "ctrl-j": b"\n",
    "shift-enter": b"\x1b[13;2u",
}


def pump(t):
    global buf
    end = time.time() + t
    while time.time() < end:
        r, _, _ = select.select([fd], [], [], 0.05)
        if r:
            try:
                d = os.read(fd, 65536)
            except OSError:
                return False
            if not d:
                return False
            buf += d
    return True


def text(b):
    return re.sub(rb"\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-B]|\x1b[=>78]", b"", b).decode("utf-8", "replace")


def wait_for(pat, t=20):
    end = time.time() + t
    while time.time() < end:
        if not pump(0.1):
            break
        if re.search(pat, text(buf[mark:])):
            return True
    return False


ok = wait_for(r"v\d+\.\d+\.\d+")
pump(1.5)
shots = 0
for action in [a.strip() for a in script.split(";") if a.strip()]:
    cmd, _, arg = action.partition(" ")
    if cmd == "type":
        mark = len(buf)
        os.write(fd, arg.encode())
        pump(0.3)
    elif cmd == "enter":
        mark = len(buf)
        os.write(fd, b"\r")
        pump(0.3)
    elif cmd == "key":
        mark = len(buf)
        os.write(fd, KEYS[arg])
        pump(0.3)
    elif cmd == "wait":
        if not wait_for(re.escape(arg)):
            print(f"timeout waiting for {arg!r}")
            ok = False
        pump(1.0)
    elif cmd == "sleep":
        pump(float(arg))
    elif cmd == "screen":
        pump(0.2)
        shots += 1
        open(f"{prefix}.screen{shots}.raw", "wb").write(buf)
    else:
        raise SystemExit(f"unknown action {action!r}")
for k in (b"\x03", b"\x03", b"\x04"):
    try:
        os.write(fd, k)
    except OSError:
        break
    pump(0.5)
pump(1.5)
try:
    os.kill(pid, 9)
except ProcessLookupError:
    pass
print(f"ok={ok}")
sys.exit(0 if ok else 1)
