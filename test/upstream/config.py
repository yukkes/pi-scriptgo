"""Write scriptgo.upstream.json: the build config plus Pi's own test suites
as workspace packages (gen/upstream/<pkg>), for the upstream test runner.

usage: python3 test/upstream/config.py   (from the pi-scriptgo root)
"""
import json, os, re

from piver import PI_PKGS, retarget

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
PKGS = PI_PKGS

# Test files that need what the Go build does not provide yet.
NEEDS = re.compile(r'from "(@xterm/headless|(\./|\.\./\.\./tui/test/)virtual-terminal\.ts|node:vm|node:v8|node:net|node:child_process)"')

SUITES = {
    # package dir: (workspace name of the tests, files to leave out)
    "tui": ("pi-tui-tests", []),
    "schema": ("pi-schema-tests", []),
    "agent": ("pi-agent-tests", []),
    "ai": ("pi-ai-tests", []),
    # custom-editor-keybindings imports a tui test helper, and a test package
    # cannot be imported (its Init names the _test.go files).
    "coding-agent": ("pi-coding-agent-tests", ["custom-editor-keybindings.test.ts"]),
}

# vi.mock replaces modules at load time, which a compiled program cannot.
VI_MOCK = re.compile(r"\bvi\.(mock|doMock)\(")

# The sources are the tests' Pi version too (PI_VERSION may differ from
# the one scriptgo.json names).
cfg = json.loads(retarget(open(os.path.join(ROOT, "scriptgo.json")).read()))
cfg["bindings"]["vitest"] = {
    "package": "scriptgo/rt/vitest",
    "alias": "bind_vitest",
    "dynamic": ["describe", "suite", "it", "test", "expect", "vi", "expectTypeOf"],
    # expect.not is a property: read with rt.GetProp, not a Go method value.
    "dynamicMembers": ["not"],
}
# The sources go to gen/upstream/src/, not gen/: tests make the converter
# emit more (GetField for classes tests box, ...), and separate directories
# keep both builds in Go's cache. The coding agent's sources are a program
# (entry cli.ts); its tests import them, so here they are a library.
for w in cfg["workspace"]:
    if w.get("entry") == "cli.ts":
        del w["entry"]
        w["exclude"] = w.get("exclude", []) + ["cli.ts"]
    base = os.path.basename(w["outDir"])
    w["goPackage"] = "pi-scriptgo/gen/upstream/src/" + base
    w["outDir"] = "gen/upstream/src/" + base
for pkg, (name, extra) in SUITES.items():
    tdir = os.path.join(PKGS, pkg, "test")
    exclude = list(extra) + list(json.loads(os.environ.get("UPSTREAM_EXCLUDED", "{}")).get(pkg, {}))
    src = lambda f: open(os.path.join(tdir, f)).read()
    files = sorted(os.listdir(tdir))
    excluded_helpers = [h for h in exclude if h.endswith(".ts") and not h.endswith(".test.ts")]
    tests = [f for f in files if f.endswith(".test.ts") and f not in extra and not NEEDS.search(src(f)) and not VI_MOCK.search(src(f))
             and not any(("./" + h.removesuffix(".ts")) in src(f) for h in excluded_helpers)]
    for f in files:
        if os.path.isdir(os.path.join(tdir, f)):
            exclude.append(f)
        elif f.endswith(".test.ts"):
            if f not in tests:
                exclude.append(f)
        elif not any(f in src(t) for t in tests) or NEEDS.search(src(f)):
            # Helpers stay when a kept test imports them; benches and demos go.
            exclude.append(f)
    cfg["workspace"].append({
        "name": name,
        "dir": os.path.relpath(tdir, ROOT),
        "goPackage": "pi-scriptgo/gen/upstream/" + pkg,
        "outDir": "gen/upstream/" + pkg,
        "exclude": exclude,
        "tests": True,
    })
json.dump(cfg, open(os.path.join(ROOT, "scriptgo.upstream.json"), "w"), indent="\t")
print("wrote scriptgo.upstream.json")
