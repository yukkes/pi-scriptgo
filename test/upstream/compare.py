"""Compare Go and Node results: of the tests that pass on Node, how many
pass on Go, per file, with the failing names.

usage: python3 test/upstream/compare.py node.json go.json [-v]
"""
import json, sys

import os
node, go = json.load(open(sys.argv[1])), json.load(open(sys.argv[2]))
skips = {}
for files in json.load(open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "skip.json"))).values():
    for f, tests in files.items():
        for t, why in tests.items():
            skips[(f, t)] = why
verbose = "-v" in sys.argv
total = ok = 0
for f in sorted(node):
    want = [t for t, s in node[f].items() if s == "pass"]
    got = go.get(f, {})
    passed = [t for t in want if got.get(t) == "pass"]
    total += len(want)
    ok += len(passed)
    mark = "  " if len(passed) == len(want) else "✗ "
    print(f"{mark}{f:52} {len(passed):4}/{len(want)}")
    if verbose and len(passed) != len(want):
        for t in want:
            if got.get(t) != "pass":
                why = skips.get((f, t))
                print(f"      {got.get(t, 'missing'):7} {t}" + (f"\n              known: {why}" if why else ""))
known = sum(1 for (f, t) in skips if node.get(f, {}).get(t) == "pass")
print(f"\nknown divergences (skip.json): {known}")
print(f"total: {ok}/{total} ({100 * ok / max(total, 1):.1f}%) of Node-passing tests pass on Go")
