"""Normalize an E2E artifact so the Go and Node runs can be diffed.

usage: norm.py FILE [WORKDIR]

JSON and JSON Lines files are re-serialized (keeping key order). In every file,
values that legitimately differ between two runs are replaced by
placeholders: UUIDs, ISO timestamps, epoch-millisecond times, the temporary
work directory and the location of Pi's package directory.
"""
import json, re, sys

path = sys.argv[1]
work = sys.argv[2] if len(sys.argv) > 2 else None
raw = open(path, encoding="utf-8", errors="replace").read()

TIME_KEYS = {"timestamp", "createdAt", "updatedAt", "modified", "created", "startedAt", "endedAt", "lastModified", "mtime", "durationMs", "duration", "elapsedMs"}


ORD = {}


def ordinal(kind, v):
    """Name random ids by order of first appearance, keeping their identity."""
    return ORD.setdefault(v, f"<{kind}{sum(1 for k in ORD.values() if k.startswith('<' + kind))+1}>")


def srt(x, key=None):
    if isinstance(x, dict):
        # Key order is kept: it is part of what Pi writes.
        return {k: srt(x[k], k) for k in x}
    if isinstance(x, list):
        return [srt(i) for i in x]
    if key in TIME_KEYS and isinstance(x, (int, float)) and not isinstance(x, bool):
        return "<time>"
    if isinstance(x, str) and key and (key == "id" or key.endswith("Id")) and re.fullmatch(r"[0-9a-f]{8}", x):
        return ordinal("id", x)
    return x


def as_json(text):
    try:
        return json.dumps(srt(json.loads(text)), indent=1, ensure_ascii=False)
    except ValueError:
        return None


out = as_json(raw)
if out is None and path.endswith((".jsonl", ".out", ".err")):
    lines = []
    for line in raw.splitlines():
        j = as_json(line) if line.startswith(("{", "[")) else None
        lines.append(json.dumps(json.loads(j), ensure_ascii=False) if j else line)
    out = "\n".join(lines)
if out is None:
    out = raw

if work:
    out = out.replace(work, "<work>")
out = re.sub(r'[^ "\'(]*/packages/coding-agent/', "<pkg>/", out)
# A session file name the TUI wrapped across two screen lines.
out = re.sub(r"_([0-9a-f-]{20,})\n ([0-9a-f-]*)\.jsonl", lambda m: "_" + (m.group(1) + m.group(2)) + ".jsonl\n ", out)
out = re.sub(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}", lambda m: ordinal("uuid", m.group(0)), out)
out = re.sub(r"pi-[a-z]+-[0-9a-f]{16}", lambda m: ordinal("tmp", m.group(0)), out)
out = re.sub(r"\d{4}-\d{2}-\d{2}T\d{2}[:-]\d{2}[:-]\d{2}(?:[.-]\d+)?Z?", "<iso>", out)
out = re.sub(r"\b1[6-9]\d{11}\b", "<ms>", out)
print(out)
