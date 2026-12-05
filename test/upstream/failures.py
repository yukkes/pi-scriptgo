"""Group the Go runner's failure messages (from $UPSTREAM_OUT/go_<pkg>.txt,
default .work/upstream-<Pi version>)
of the tests that pass on Node.

usage: python3 test/upstream/failures.py <pkg> [n]
"""
import collections, json, os, re, sys

from piver import pi_version

pkg = sys.argv[1]
n = int(sys.argv[2]) if len(sys.argv) > 2 else 40
out = os.environ.get("UPSTREAM_OUT", ".work/upstream-" + pi_version())
txt = open(f"{out}/go_{pkg}.txt", errors="replace").read()
node = json.load(open(f"{out}/node_{pkg}.json"))
passing = {(f, re.sub(r"\s", "_", t)) for f, ts in node.items() for t, st in ts.items() if st == "pass"}
msgs, ex = collections.Counter(), {}
for m in re.finditer(r"--- FAIL: TestUpstream/([^/\s]+)/(\S+) \([^)]*\)\n((?:\s{12,}.*\n){1,3})", txt):
    f, t, body = m.groups()
    if (f, t) not in passing:
        continue
    line = re.sub(r"^runner_test\.go:\d+:\s*", "", body.strip().split("\n")[0])
    key = re.sub(r"\d+", "N", line)[:100]
    msgs[key] += 1
    ex.setdefault(key, (f, t))
for k, c in msgs.most_common(n):
    print(c, k, "|", ex[k][0], "::", ex[k][1][:60])
