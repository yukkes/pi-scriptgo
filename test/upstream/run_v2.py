#!/usr/bin/env python3
"""Run Pi upstream test files on scriptgo2 (one package at a time).
Usage: python3 test/upstream/run_v2.py <pkg> [file_filter]
Results also go to .work/v2/upstream/<pkg>.json (file -> status, message, counts);
the filter @failed reruns the files that did not pass there (a filtered run
updates the entries of the files it ran).
Files run in batches (BATCH, default 16): one program per batch, generated
and compiled once, loading one test file per run. JOBS (default 2) batches
build at once; each takes about 3GB.
"""
from pathlib import Path
import concurrent.futures, json, os, re, shutil, subprocess, sys, tempfile, time

ROOT = "/home/yuker/work/pi-scriptgo"
PI_PKGS = os.path.join(ROOT, ".work/pi-1.8.0/packages")
SCRIPTGO2 = "/home/yuker/work/scriptgo2/.work/bin/scriptgo2"
SKIP_FILE = os.path.join(ROOT, "test/upstream/skip.json")
OUT_BASE = os.path.join(ROOT, ".work/v2/upstream")

RUNNER_GO = '''package main

import (
	encjson "encoding/json"
	"fmt"
	"os"
	"testing"

	"scriptgo/rt"
	tr "scriptgo/rt/node/testrunner"

	_ "scriptgo/rt/node/crypto"
	_ "scriptgo/rt/node/fs"
	_ "scriptgo/rt/node/fspromises"
	_ "scriptgo/rt/node/os"
	_ "scriptgo/rt/node/path"
	_ "scriptgo/rt/node/url"
)

func TestUpstream(t *testing.T) {
	if os.Getenv("UPSTREAM_RUNNER") != "" {
		os.Exit(2)
	}
	os.Setenv("UPSTREAM_RUNNER", "1")
	tr.Reset()
	if sf := os.Getenv("UPSTREAM_SKIP_FILE"); sf != "" {
		if b, err := os.ReadFile(sf); err == nil {
			var m map[string]map[string]map[string]string
			if encjson.Unmarshal(b, &m) == nil {
				tr.Exclude = m[os.Getenv("UPSTREAM_PKG")][os.Getenv("UPSTREAM_FILE")]
			}
		}
	}
	var results []tr.Result
	var initErr rt.Value
	ran := false
	rt.RunAsyncVoid(func() {
		func() {
			defer func() {
				if r := recover(); r != nil {
					if th, ok := r.(*rt.Thrown); ok {
						initErr = th.Value
					} else {
						initErr = rt.NewError(fmt.Sprintf("Go panic: %v", r))
					}
				}
			}()
			rt.Try(initMod, func(e rt.Value) { initErr = e }, nil)
		}()
		if initErr == nil {
			results = tr.Run()
			ran = true
		}
	})
	rt.DrainUntil(func() bool { return ran || initErr != nil })
	if !ran && initErr == nil {
		t.Fatalf("did not finish (unsettled promise)")
	}
	if initErr != nil {
		t.Fatalf("load failed: %s", rt.ToString(initErr))
	}
	pass, fail, skip := 0, 0, 0
	for _, r := range results {
		if r.Skipped {
			skip++
		} else if r.Err != nil {
			fail++
			t.Errorf("FAIL %s: %s", r.Name, rt.ToString(r.Err))
		} else {
			pass++
		}
	}
	fmt.Printf("SUMMARY pass=%d fail=%d skip=%d\\n", pass, fail, skip)
}
'''

def build(pkg, ts_path, out_dir):
    """Generate Go for ts_path with scriptgo2 and compile the test binary.
    Returns (status, message); status is "" on success."""
    os.makedirs(out_dir, exist_ok=True)
    try:
        r = subprocess.run([SCRIPTGO2, "build", ts_path, "-o", out_dir], env=dict(os.environ, GOMEMLIMIT="3GiB"),
                           cwd=ROOT, capture_output=True, text=True, timeout=300)
    except subprocess.TimeoutExpired:
        return ("timeout", "scriptgo2 build timed out")
    if r.returncode != 0:
        err = (r.stderr + r.stdout).strip().splitlines()
        return ("gen_fail", err[0] if err else f"exit {r.returncode}")
    # Extract the body of rt.Run(func() { ... }) in func main() into func runEntry()
    main_path = os.path.join(out_dir, "main.go")
    main_go = open(main_path).read()
    m = re.search(r"func main\(\) \{\n\trt\.Run\(func\(\) \{\n(.*?)\n\t\}\)\n\}", main_go, re.S)
    if m:
        entry_body = m.group(1)
        main_go = main_go[:m.start()] + "func runEntry() {\n" + entry_body + "\n}\n\nfunc main() {\n\trt.Run(runEntry)\n}" + main_go[m.end():]
        open(main_path, "w").write(main_go)
        runner = RUNNER_GO.replace("initMod", "runEntry")
    else:
        runner = RUNNER_GO
    open(os.path.join(out_dir, "runner_test.go"), "w").write(runner)
    bin_path = os.path.join(out_dir, "test.bin")
    env_build = dict(os.environ, GOMEMLIMIT="2GiB", GOMAXPROCS="2")
    try:
        r = subprocess.run(["go", "test", "-c", "-o", bin_path, "."],
                           cwd=out_dir, env=env_build, capture_output=True, text=True, timeout=600)
    except subprocess.TimeoutExpired:
        return ("timeout", "go test -c timed out")
    if r.returncode != 0:
        err = [l for l in (r.stderr + r.stdout).splitlines() if ".go:" in l]
        return ("compile_fail", err[0] if err else (r.stderr + r.stdout).strip()[:200])
    return ("", "")

def run_bin(pkg, fname, bin_path):
    home_dir = tempfile.mkdtemp(prefix="pi-v2-test-")
    pkg_dir = os.path.join(PI_PKGS, pkg)
    env_run = dict(os.environ, HOME=home_dir, UPSTREAM_SKIP_FILE=SKIP_FILE,
                   UPSTREAM_PKG=pkg, UPSTREAM_FILE=fname, GOMEMLIMIT="2GiB")
    try:
        r = subprocess.run([bin_path, "-test.v"], cwd=pkg_dir, env=env_run,
                           capture_output=True, text=True, timeout=60)
        out = r.stdout + r.stderr
    except subprocess.TimeoutExpired:
        return (fname, "timeout", "timed out after 60s", 0, 0, 0)
    finally:
        shutil.rmtree(home_dir, ignore_errors=True)
    sm = re.search(r"SUMMARY pass=(\d+) fail=(\d+) skip=(\d+)", out)
    if sm:
        p, f, s = int(sm.group(1)), int(sm.group(2)), int(sm.group(3))
        if f == 0 and r.returncode == 0:
            return (fname, "pass", "", p, f, s)
        fails = [l.strip() for l in out.splitlines() if "FAIL " in l or "load failed" in l or "panic:" in l]
        return (fname, "test_fail", "; ".join(fails[:2]), p, f, s)
    lines = [l.strip() for l in out.splitlines() if l.strip()]
    return (fname, "run_fail", lines[-1] if lines else f"exit {r.returncode}", 0, 0, 0)

def project_overrides(package):
    """Use explicit test inclusions in Pi subprojects with their own paths."""
    def read(path):
        return json.loads(re.sub(r"(?m)^[ \t]*//.*$", "", path.read_text()))

    def paths(config, directory):
        return {name: [str((directory / file).resolve()) for file in files]
                for name, files in config.get("compilerOptions", {}).get("paths", {}).items()}

    result = {}
    for path in package.glob("*/tsconfig.json"):
        config = read(path)
        tests = [(path.parent / name).resolve() for name in config.get("include", [])
                 if name.endswith(".test.ts") and "*" not in name]
        tests = [test for test in tests if test.parent == package / "test"]
        if not tests:
            continue
        base = (path.parent / config["extends"]).resolve()
        inherited = paths(read(base), base.parent)
        changes = {k: v for k, v in paths(config, path.parent).items() if inherited.get(k) != v}
        if changes:
            for test in tests:
                result[test.name] = changes
    return result


def build_project(pkg, entry, out_dir, overrides):
    # Keep the wrapper under the source tree for @types/node discovery.
    with tempfile.TemporaryDirectory(dir=Path(PI_PKGS).parent) as tmp:
        config = json.loads((Path(ROOT) / "scriptgo.json").read_text())
        options = config.setdefault("compilerOptions", {})
        paths = {}
        for ws in config["workspace"]:
            directory = Path(ROOT) / ws["dir"]
            ws["dir"] = os.path.relpath(directory, tmp)
            name = ws["name"]
            paths[name] = [str(directory / "index.ts")]
            paths[name + "/*"] = [str(directory / "*")]
            for sub in ws.get("subpaths", []):
                paths[name + "/" + sub] = [str(directory / sub / "index.ts")]
        options["paths"] = {**paths, **overrides}
        (Path(tmp) / "scriptgo.json").write_text(json.dumps(config))
        wrapper = Path(tmp) / "entry.ts"
        wrapper.write_text("import " + json.dumps(os.path.relpath(entry, tmp)) + ";")
        return build(pkg, str(wrapper), out_dir)


def run_one(pkg, fname):
    ts_path = os.path.join(PI_PKGS, pkg, "test", fname)
    out_dir = os.path.join(OUT_BASE, pkg, fname.removesuffix(".test.ts"))
    overrides = project_overrides(Path(PI_PKGS) / pkg).get(fname)
    if overrides:
        status, msg = build_project(pkg, ts_path, out_dir, overrides)
    else:
        status, msg = build(pkg, ts_path, out_dir)
    if status:
        return [(fname, status, msg, 0, 0, 0)]
    return [run_bin(pkg, fname, os.path.join(out_dir, "test.bin"))]

BATCH_LOADER = """// Generated by run_v2.py: loads the test file UPSTREAM_FILE names.
async function loadTestFile(specifier: string): Promise<unknown> {
	return import(specifier);
}
switch (process.env.UPSTREAM_FILE) {
%s
}
"""

def run_batch(pkg, idx, fnames):
    """One program for several test files: generated and compiled once, each
    file loaded on its own run (a computed import). A batch that does not
    build drops the test file the error names, or else splits in two."""
    if len(fnames) == 1:
        return run_one(pkg, fnames[0])
    tdir = os.path.join(PI_PKGS, pkg, "test")
    entry = os.path.join(tdir, f"__batch{idx}.ts")
    cases = "\n".join(f'\tcase "{f}":\n\t\tawait loadTestFile("./{f}");\n\t\tbreak;' for f in fnames)
    open(entry, "w").write(BATCH_LOADER % cases)
    out_dir = os.path.join(OUT_BASE, pkg, f"__batch{idx}")
    try:
        status, msg = build(pkg, entry, out_dir)
    finally:
        os.remove(entry)
    if not status:
        return [run_bin(pkg, f, os.path.join(out_dir, "test.bin")) for f in fnames]
    print(f"  batch {idx} ({len(fnames)} files) {status}: {msg[:160]}", flush=True)
    bad = [f for f in fnames if os.path.join(tdir, f) + ":" in msg]
    if bad:
        rest = [f for f in fnames if f not in bad]
        return [(f, status, msg, 0, 0, 0) for f in bad] + (run_batch(pkg, idx, rest) if rest else [])
    half = len(fnames) // 2
    return run_batch(pkg, f"{idx}a", fnames[:half]) + run_batch(pkg, f"{idx}b", fnames[half:])

NEEDS = re.compile(r'from "(@xterm/headless|(\./|\.\./\.\./tui/test/)virtual-terminal\.ts|node:vm|node:v8|node:net|node:child_process)"')
VI_MOCK = re.compile(r"\bvi\.(mock|doMock)\(")

def main():
    pkg = sys.argv[1]
    filt = sys.argv[2] if len(sys.argv) > 2 else ""
    tdir = os.path.join(PI_PKGS, pkg, "test")
    if filt == "@failed":
        # The files that did not pass in the last full run (<pkg>.json).
        prev = json.load(open(os.path.join(OUT_BASE, pkg + ".json")))
        all_files = sorted(f for f, r in prev.items() if r["status"] != "pass")
    else:
        all_files = sorted(f for f in os.listdir(tdir) if f.endswith(".test.ts") and (not filt or filt in f))
    files = []
    skipped_v1 = 0
    for f in all_files:
        txt = open(os.path.join(tdir, f), errors="replace").read()
        if not filt and (NEEDS.search(txt) or VI_MOCK.search(txt)):
            skipped_v1 += 1
            continue
        files.append(f)
    jobs = int(os.environ.get("JOBS", "2"))
    t0 = time.time()
    counts = {"pass": 0, "gen_fail": 0, "compile_fail": 0, "test_fail": 0, "run_fail": 0, "timeout": 0}
    tot_p = tot_f = tot_s = 0
    results = {}
    batch = int(os.environ.get("BATCH", "16"))
    # Files that did not build last time are batched apart from the rest, so
    # a build failure they still have does not split the others' batches
    # (a failure naming its file drops just that file).
    prev_path = os.path.join(OUT_BASE, pkg + ".json")
    prev = json.load(open(prev_path)) if os.path.exists(prev_path) else {}
    projects = project_overrides(Path(PI_PKGS) / pkg)
    separate = [[f] for f in files if f in projects]
    regular = [f for f in files if f not in projects]
    unbuilt = [f for f in regular if prev.get(f, {}).get("status") in ("gen_fail", "compile_fail")]
    rest = [f for f in regular if f not in unbuilt]
    groups = separate + [g[i:i + batch] for g in (unbuilt, rest) for i in range(0, len(g), batch)]
    with concurrent.futures.ThreadPoolExecutor(jobs) as pool:
        futs = [pool.submit(run_batch, pkg, i, g) for i, g in enumerate(groups)]
        for fut in (r for fu in futs for r in fu.result()):
            fname, status, msg, p, f, s = fut
            results[fname] = {"status": status, "message": msg, "pass": p, "fail": f, "skip": s}
            counts[status] += 1
            tot_p += p; tot_f += f; tot_s += s
            if status == "pass":
                print(f"OK   {fname} ({p} pass, {s} skip)", flush=True)
            else:
                print(f"FAIL {fname} [{status}] ({p}p/{f}f/{s}s): {msg[:180]}", flush=True)
    print(f"\n=== {pkg}: {len(files)} files in {time.time()-t0:.1f}s ===", flush=True)
    print(f"Files: {counts}", flush=True)
    print(f"Tests: {tot_p} pass, {tot_f} fail, {tot_s} skip", flush=True)
    # A full run replaces the record; a filtered run updates the files it ran,
    # so @failed always starts from each file's latest result.
    record = results if not filt else {**prev, **results}
    json.dump(record, open(prev_path, "w"), indent=1, sort_keys=True)

if __name__ == "__main__":
    main()
