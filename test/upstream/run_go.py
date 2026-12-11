"""Run a suite's Go test binary once per test file, in parallel.

usage: python3 test/upstream/run_go.py <pkg> <out-dir> <file>...

vitest runs each test file in a fresh module graph; one Go process for the
whole suite would share module state between files (a language list loaded
by one file, a theme set by another). Each file therefore gets its own
process. The per-file results are merged into <out>/go_<pkg>.json and the
outputs, in file order, into <out>/go_<pkg>.txt.

UPSTREAM_JOBS sets the parallelism (default: half the CPUs), UPSTREAM_FILE_TIMEOUT
the seconds one file may take (default 300).
"""

import concurrent.futures, json, os, re, resource, shutil, subprocess, sys, tempfile

from piver import PI_PKGS

pkg, out, files = sys.argv[1], os.path.abspath(sys.argv[2]), sys.argv[3:]
# Tests run where vitest runs them: the package's directory in the Pi
# checkout (process.cwd()/src, fixtures, ...).
cwd = os.path.relpath(os.path.join(PI_PKGS, pkg))
skip_file = os.path.abspath(os.path.join("test", "upstream", "skip.json"))
binary = os.path.join(out, f"{pkg}.test")
tmp = os.path.join(out, f"go_{pkg}.d")
os.makedirs(tmp, exist_ok=True)
skip = set(os.environ.get("UPSTREAM_SKIP", "").split())
jobs = int(os.environ.get("UPSTREAM_JOBS", max(1, (os.cpu_count() or 2) // 2)))
timeout = int(os.environ.get("UPSTREAM_FILE_TIMEOUT", "300"))


def limit():
    # The address-space cap the whole-suite run had, per process.
    resource.setrlimit(resource.RLIMIT_AS, (8_000_000 * 1024, 8_000_000 * 1024))


def run(name):
    res, log = os.path.join(tmp, name + ".json"), os.path.join(tmp, name + ".txt")
    for p in (res, log):
        if os.path.exists(p):
            os.remove(p)
    home_dir = tempfile.mkdtemp(prefix="pi-upstream-home-")
    env = dict(os.environ, HOME=home_dir, UPSTREAM_RESULTS=res, UPSTREAM_SKIP_FILE=skip_file, GOMEMLIMIT="2GiB")
    pattern = f"^TestUpstream$/^{re.escape(name)}$"
    try:
        with open(log, "w") as f:
            try:
                subprocess.run([binary, "-test.run", pattern], cwd=cwd, env=env, stdout=f, stderr=subprocess.STDOUT,
                               timeout=timeout, preexec_fn=limit)
            except subprocess.TimeoutExpired:
                f.write(f"\nupstream: {name} timed out after {timeout}s\n")
    finally:
        shutil.rmtree(home_dir, ignore_errors=True)
    return name


names = [n for n in files if n not in skip]
with concurrent.futures.ThreadPoolExecutor(jobs) as pool:
    list(pool.map(run, names))

merged, text = {}, []
for name in names:
    try:
        merged.update(json.load(open(os.path.join(tmp, name + ".json"))))
    except (OSError, ValueError):
        pass  # crashed or timed out: its tests count as not passing
    text.append(open(os.path.join(tmp, name + ".txt"), errors="replace").read())
json.dump(merged, open(os.path.join(out, f"go_{pkg}.json"), "w"), indent="\t")
open(os.path.join(out, f"go_{pkg}.txt"), "w").write("".join(text))
