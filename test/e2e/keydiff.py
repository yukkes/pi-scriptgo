"""Show where two JSON/JSONL files differ in key order or keys.

usage: keydiff.py NODE_FILE GO_FILE
"""
import json, sys


def load(p):
    raw = open(p, encoding="utf-8").read()
    try:
        return [json.loads(raw)]
    except ValueError:
        return [json.loads(l) for l in raw.splitlines() if l.startswith(("{", "["))]


def walk(a, b, path, seen):
    if isinstance(a, dict) and isinstance(b, dict):
        if list(a) != list(b):
            sig = (path.split("[")[0], tuple(a), tuple(b))
            if sig not in seen:
                seen.add(sig)
                print(path, "\n  node", list(a), "\n  go  ", list(b))
        for k in a:
            if k in b:
                walk(a[k], b[k], path + "." + k, seen)
    elif isinstance(a, list) and isinstance(b, list):
        for i, (x, y) in enumerate(zip(a, b)):
            walk(x, y, f"{path}[{i}]", seen)


seen = set()
for i, (a, b) in enumerate(zip(load(sys.argv[1]), load(sys.argv[2]))):
    walk(a, b, f"L{i}", seen)
