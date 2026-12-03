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

# Keep Go's build cache bounded: each round adds fresh entries for the
# regenerated packages (scriptgo/scripts/trim-go-cache.py).
subprocess.run([sys.executable, os.path.join(ROOT, "..", "scriptgo", "scripts", "trim-go-cache.py")])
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


IMPORT = re.compile(r'(?:from|import)\s*"(\.[^"]+\.ts)"')


def imports_of(path):
    """The .ts files path imports by relative path."""
    try:
        text = open(path).read()
    except OSError:
        return []
    return [os.path.normpath(os.path.join(os.path.dirname(path), spec)) for spec in IMPORT.findall(text)]


def importers(pkg, rel):
    """The test files of pkg that import pkg/<rel>, directly or through
    other modules."""
    base = os.path.join(ROOT, ".work/pi-1.7.0/packages", pkg)
    target = os.path.normpath(os.path.join(base, rel))
    tdir = os.path.join(base, "test")
    out = []
    for f in sorted(os.listdir(tdir)):
        if not f.endswith(".ts"):
            continue
        seen, work = set(), [os.path.join(tdir, f)]
        while work:
            cur = work.pop()
            if cur in seen:
                continue
            seen.add(cur)
            if cur == target:
                out.append(f)
                break
            work.extend(i for i in imports_of(cur) if not i.startswith(os.path.join(base, "src")))
    return out


def outside_modules(pkg):
    """Modules the tests of pkg import from outside test/ and src/, relative
    to the package."""
    base = os.path.join(ROOT, ".work/pi-1.7.0/packages", pkg)
    tdir = os.path.join(base, "test")
    seen, work = set(), [os.path.join(tdir, f) for f in os.listdir(tdir) if f.endswith(".ts")]
    while work:
        cur = work.pop()
        if cur in seen:
            continue
        seen.add(cur)
        work.extend(i for i in imports_of(cur) if i.startswith(base) and not i.startswith(os.path.join(base, "src")))
    return [os.path.relpath(p, base) for p in seen if not p.startswith(tdir)]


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
            # A test file's module stem ends in _test; a helper module of the
            # same name (test-harness.ts beside test-harness.test.ts) does not.
            if not fn.endswith("_test"):
                continue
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
            continue
        # A module a test imports from outside test/ (../scripts/x.ts): the
        # tests that import it go.
        m = re.match(r".*/packages/(\w[\w-]*)/((?!src/)[^:]+\.ts):\d+: unsupported (.*)", line)
        if m:
            for f in importers(m.group(1), m.group(2)):
                bad.setdefault((m.group(1), f), f"{m.group(2)}: unsupported {m.group(3)}")
    write_runners()
    phase("scriptgo")
    lib = subprocess.run(["go", "build", "./gen/upstream/src/..."], cwd=ROOT, capture_output=True, text=True)
    if lib.returncode:
        sys.exit(lib.stderr)
    phase("go build sources")
    # Compile each test package (in parallel, with every error: -e), into
    # the binary run.sh runs, with the same flags so run.sh reuses it.
    unplaced = []
    pkgs = [os.path.basename(p) for p in glob.glob(os.path.join(ROOT, "gen/upstream/*")) if os.path.isdir(p) and not p.endswith("/src")]
    os.makedirs(os.path.join(ROOT, OUT), exist_ok=True)
    # UPSTREAM_PKGS limits the packages compiled; UPSTREAM_BUILD_JOBS how many
    # compile at once (each compiles in parallel itself: -p UPSTREAM_GO_P), so
    # a full rebuild stays within memory.
    if os.environ.get("UPSTREAM_PKGS"):
        pkgs = [p for p in pkgs if p in os.environ["UPSTREAM_PKGS"].split(",")]
    tags = ["-tags", os.environ["GO_TAGS"]] if os.environ.get("GO_TAGS") else []
    gop = ["-p", os.environ["UPSTREAM_GO_P"]] if os.environ.get("UPSTREAM_GO_P") else []

    def compile_pkg(p):
        return subprocess.run(["go", "test", "-c", "-gcflags=-e"] + tags + gop + ["-o", os.path.join(OUT, p + ".test"), "./gen/upstream/" + p],
                              cwd=ROOT, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True).stdout
    import concurrent.futures
    with concurrent.futures.ThreadPoolExecutor(int(os.environ.get("UPSTREAM_BUILD_JOBS", "2"))) as ex:
        out = "".join(ex.map(compile_pkg, pkgs))
    phase("go test -c")
    for line in out.splitlines():
        m = re.match(r"(?:vet: )?gen/upstream/([\w-]+)/([\w.]+\.go):\d+:\d+: (.*)", line)
        if not m:
            continue
        pkg, gofile, err = m.groups()
        tdir = os.path.join(ROOT, ".work/pi-1.7.0/packages", pkg, "test")
        key = stem_key(gofile)
        hit = False
        for f in os.listdir(tdir):
            if f.endswith(".ts") and stem_key(f) == key:
                bad.setdefault((pkg, f), err)
                hit = True
        if not hit:
            # A module from outside test/: the file scriptgo generated it from.
            head = open(os.path.join(ROOT, "gen/upstream", pkg, gofile)).readline()
            src = re.search(r"from (\S+\.ts)\.", head)
            for rel in outside_modules(pkg):
                if src and os.path.basename(rel) == src.group(1):
                    for f in importers(pkg, rel):
                        bad.setdefault((pkg, f), f"{rel}: {err}")
                        hit = True
        if not hit and line not in unplaced:
            unplaced.append(line)
    bad = {k: v for k, v in bad.items() if k[1] not in excluded.get(k[0], {})}
    if not bad and unplaced:
        sys.exit("compile errors outside the test files:\n" + "\n".join(unplaced[:20]))
    if not bad:
        print("all remaining test files compile")
        break
    for (pkg, f), why in sorted(bad.items()):
        print(f"exclude {pkg}/test/{f}: {why}")
        excluded.setdefault(pkg, {})[f] = why
    json.dump(excluded, open(EXCL, "w"), indent="\t", sort_keys=True)
else:
    sys.exit("too many rounds")
