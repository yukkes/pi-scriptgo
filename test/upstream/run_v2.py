#!/usr/bin/env python3
"""Run Pi upstream test files on scriptgo2 (one package at a time).
Usage: python3 test/upstream/run_v2.py <pkg> [file_filter]
Results also go to .work/v2/upstream/<pkg>.json (file -> status, message, counts);
the filter @failed reruns the files that did not pass there.
"""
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

def run_one(pkg, fname):
    ts_path = os.path.join(PI_PKGS, pkg, "test", fname)
    stem = fname.removesuffix(".test.ts")
    out_dir = os.path.join(OUT_BASE, pkg, stem)
    os.makedirs(out_dir, exist_ok=True)
    # 1. Generate Go with scriptgo2
    try:
        r = subprocess.run([SCRIPTGO2, "build", ts_path, "-o", out_dir],
                           cwd=ROOT, capture_output=True, text=True, timeout=180)
    except subprocess.TimeoutExpired:
        return (fname, "timeout", "scriptgo2 build timed out after 180s", 0, 0, 0)
    if r.returncode != 0:
        err = (r.stderr + r.stdout).strip().splitlines()
        return (fname, "gen_fail", err[0] if err else f"exit {r.returncode}", 0, 0, 0)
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
    # 2. Compile test binary
    bin_path = os.path.join(out_dir, "test.bin")
    env_build = dict(os.environ, GOMEMLIMIT="2GiB", GOMAXPROCS="2")
    try:
        r = subprocess.run(["go", "test", "-c", "-o", bin_path, "."],
                           cwd=out_dir, env=env_build, capture_output=True, text=True, timeout=180)
    except subprocess.TimeoutExpired:
        return (fname, "timeout", "go test -c timed out after 180s", 0, 0, 0)
    if r.returncode != 0:
        err = [l for l in (r.stderr + r.stdout).splitlines() if ".go:" in l]
        return (fname, "compile_fail", err[0] if err else (r.stderr + r.stdout).strip()[:200], 0, 0, 0)
    # 3. Run test binary in package dir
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
    jobs = int(os.environ.get("JOBS", "4"))
    t0 = time.time()
    counts = {"pass": 0, "gen_fail": 0, "compile_fail": 0, "test_fail": 0, "run_fail": 0, "timeout": 0}
    tot_p = tot_f = tot_s = 0
    results = {}
    with concurrent.futures.ThreadPoolExecutor(jobs) as pool:
        futs = [pool.submit(run_one, pkg, f) for f in files]
        for fut in futs:
            fname, status, msg, p, f, s = fut.result()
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
    if not filt:
        json.dump(results, open(os.path.join(OUT_BASE, pkg + ".json"), "w"), indent=1, sort_keys=True)

if __name__ == "__main__":
    main()
