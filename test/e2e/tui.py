"""Drive pi's interactive TUI in a pseudo-terminal (120x40).

usage: tui.py OUT_RAW -- pi-command...
Waits for the header, types "hi", waits for the mock reply, saves the raw
terminal output at that point to OUT_RAW, then exits pi with ctrl+c/ctrl+d.
Exit status 0 when both the header and the reply appeared.
"""
import os, pty, re, select, struct, sys, time, fcntl, termios

out_raw = sys.argv[1]
argv = sys.argv[sys.argv.index("--") + 1:]
pid, fd = pty.fork()
if pid == 0:
    os.environ["TERM"] = "xterm-256color"
    os.execvp(argv[0], argv)
fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))
buf = b""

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

def text():
    return re.sub(rb"\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-B]|\x1b[=>78]", b"", buf).decode("utf-8", "replace")

def wait_for(pat, t=20):
    end = time.time() + t
    while time.time() < end:
        if not pump(0.1):
            break
        if re.search(pat, text()):
            return True
    return False

started = wait_for(r"v\d+\.\d+\.\d+")
pump(1.5)
os.write(fd, b"hi")
pump(0.5)
os.write(fd, b"\r")
replied = wait_for(r"Hello from mock")
pump(1.0)
open(out_raw, "wb").write(buf)
os.write(fd, b"\x03"); pump(0.5); os.write(fd, b"\x03"); pump(0.5); os.write(fd, b"\x04")
pump(2)
try:
    os.kill(pid, 9)
except ProcessLookupError:
    pass
print(f"started={started} replied={replied}")
sys.exit(0 if started and replied else 1)
