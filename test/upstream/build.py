"""Convert Pi's own test suites and build them, leaving out each test file
the Go build cannot compile yet (with the reason, in excluded.json).

usage: python3 test/upstream/build.py [pkg...]   (from the pi-scriptgo root)

Each round regenerates the code with scriptgo, compiles the test packages
with `go vet`, and adds the files with compile errors to the exclusions,
until everything left compiles.
"""
import glob, json, os, re, subprocess, sys, time

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
HERE = os.path.join(ROOT, "test/upstream")
EXCL = os.path.join(HERE, "excluded.json")
SCRIPTGO = os.path.join(ROOT, "../scriptgo/.work/bin/scriptgo")

OUT = os.environ.get("UPSTREAM_OUT", ".work/upstream")

excluded = json.load(open(EXCL)) if os.path.exists(EXCL) else {}

_t = [time.time()]


def phase(name):
    """With UPSTREAM_TIMING set, print how long the step took."""
    if os.environ.get("UPSTREAM_TIMING"):
        now = time.time()
        print(f"  {name}: {now - _t[0]:.1f}s", flush=True)
        _t[0] = now


def stem_key(name):
    return re.sub(r"[^a-z0-9]", "", name.lower().removesuffix(".ts").removesuffix(".test").removesuffix("_test.go").removesuffix(".go").removesuffix("_test"))


def write_runners():
    """Write runner_test.go into each generated test package: the list of
    test files with their init functions, from the package's Init()."""
    tmpl = open(os.path.join(HERE, "runner_test.go.tmpl")).read()
    for d in glob.glob(os.path.join(ROOT, "gen/upstream/*/")):
        if os.path.basename(d.rstrip("/")) == "src":
            continue
        pkg = os.path.basename(d.rstrip("/"))
        if not os.path.exists(os.path.join(d, "scriptgo_types.go")):
            continue  # not generated this round
        types = open(os.path.join(d, "scriptgo_types.go")).read()
        body = types[types.index("func Init() {"):]
        body = body[:body.index("\n}")]
        tdir = os.path.join(ROOT, ".work/pi-1.7.0/packages", pkg, "test")
        if not os.path.isdir(tdir):
            continue
        names = {stem_key(f): f for f in os.listdir(tdir) if f.endswith(".test.ts")}
        files = ""
        for fn in re.findall(r"\t(Init_\w+)\(\)", body):
            f = names.get(stem_key(fn.removeprefix("Init_")))
            if f:
                files += f'\t{{"{f}", {fn}}},\n'
        out = tmpl.replace("\"{{PKG}}\"", "\"" + pkg + "\"").replace("{{PKG}}", pkg.replace("-", "_")).replace("{{FILES}}", files)
        open(os.path.join(d, "runner_test.go"), "w").write(out)


if sys.argv[1:] == ["--runners"]:
    write_runners()
    sys.exit(0)

# --retry PKG...: forget those packages' exclusions and find them again.
if sys.argv[1:2] == ["--retry"]:
    for pkg in sys.argv[2:]:
        excluded.pop(pkg, None)

for round_ in range(60):
    os.environ["UPSTREAM_EXCLUDED"] = json.dumps(excluded)
    subprocess.run([sys.executable, os.path.join(HERE, "config.py")], check=True, cwd=ROOT)
    phase("config")
    gen = subprocess.run([SCRIPTGO, "build", "-c", "scriptgo.upstream.json", "-o", "."], cwd=ROOT, capture_output=True, text=True)
    bad = {}
    for line in re.sub(r"\x1b\[[0-9;]*m", "", gen.stderr + gen.stdout).splitlines():
        # A type error in a test file (vitest does not type-check them).
        t = re.match(r".*packages/(\w[\w-]*)/test/([^:]+\.ts):\d+:\d+ - error (TS\d+: .*)", line)
        if t:
            bad.setdefault((t.group(1), t.group(2)), "type error " + t.group(3)[:200])
            continue
        m = re.match(r".*/packages/(\w[\w-]*)/test/([^:]+\.ts):\d+: unsupported (.*)", line)
        if m and "unsupported" in line:
            bad.setdefault((m.group(1), m.group(2)), "unsupported " + m.group(3))
    write_runners()
    phase("scriptgo")
    lib = subprocess.run(["go", "build", "./gen/upstream/src/..."], cwd=ROOT, capture_output=True, text=True)
    if lib.returncode:
        sys.exit(lib.stderr)
    phase("go build sources")
    # Compile each test package (in parallel, with every error: -e), into
    # the binary run.sh runs, with the same flags so run.sh reuses it.
    pkgs = [os.path.basename(p) for p in glob.glob(os.path.join(ROOT, "gen/upstream/*")) if os.path.isdir(p) and not p.endswith("/src")]
    os.makedirs(os.path.join(ROOT, OUT), exist_ok=True)
    procs = [subprocess.Popen(["go", "test", "-c", "-gcflags=-e", "-o", os.path.join(OUT, p + ".test"), "./gen/upstream/" + p],
                              cwd=ROOT, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True) for p in pkgs]
    out = "".join(p.communicate()[0] for p in procs)
    phase("go test -c")
    for line in out.splitlines():
        m = re.match(r"(?:vet: )?gen/upstream/([\w-]+)/([\w.]+\.go):\d+:\d+: (.*)", line)
        if not m:
            continue
        pkg, gofile, err = m.groups()
        tdir = os.path.join(ROOT, ".work/pi-1.7.0/packages", pkg, "test")
        key = stem_key(gofile)
        for f in os.listdir(tdir):
            if f.endswith(".ts") and stem_key(f) == key:
                bad.setdefault((pkg, f), err)
    bad = {k: v for k, v in bad.items() if k[1] not in excluded.get(k[0], {})}
    if not bad:
        print("all remaining test files compile")
        break
    for (pkg, f), why in sorted(bad.items()):
        print(f"exclude {pkg}/test/{f}: {why}")
        excluded.setdefault(pkg, {})[f] = why
    json.dump(excluded, open(EXCL, "w"), indent="\t", sort_keys=True)
else:
    sys.exit("too many rounds")
