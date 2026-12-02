"""Run Pi's test files with `node --test` and write {file: {test: status}}
with the same test names as the Go runner ("suite > test").

usage: python3 test/upstream/node_results.py <pkg> <out.json> [files...]

Results already in out.json are kept (UPSTREAM_NODE=1 runs every file
again); the other files run in parallel (UPSTREAM_NODE_JOBS, default half the
CPUs), each in its own vitest or node process.
"""
import json, os, subprocess, sys, tempfile
from concurrent.futures import ThreadPoolExecutor
import xml.etree.ElementTree as ET

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
pkg, out_json = sys.argv[1], sys.argv[2]
pdir = os.path.join(ROOT, ".work/pi-1.7.0/packages", pkg)
files = sys.argv[3:] or sorted(f for f in os.listdir(os.path.join(pdir, "test")) if f.endswith(".test.ts"))

vitest = "vitest" in open(os.path.join(pdir, "package.json")).read()
old = {}
if os.path.exists(out_json) and not os.environ.get("UPSTREAM_NODE"):
    old = json.load(open(out_json))


def run(f):
    if vitest:
        with tempfile.TemporaryDirectory() as tmp:
            xml = os.path.join(tmp, "vitest.xml")
            p = subprocess.run([os.path.join(ROOT, ".work/pi-1.7.0/node_modules/.bin/vitest"), "run", "--reporter=junit",
                                "--outputFile=" + xml, "test/" + f], cwd=pdir, capture_output=True, text=True, timeout=900)
            out = open(xml).read() if os.path.exists(xml) else ""
    else:
        p = subprocess.run(["node", "--test", "--test-reporter=junit", "--test-concurrency=1", "test/" + f],
                           cwd=pdir, capture_output=True, text=True, timeout=600)
        out = p.stdout
    res = {}
    try:
        root = ET.fromstring(out)
    except ET.ParseError:
        return {"<load>": "fail"}

    def walk(el, path):
        for c in el:
            if c.tag == "testsuite":
                walk(c, path if vitest else path + [c.get("name")])
            elif c.tag == "testcase":
                name = " > ".join(path + [c.get("name")])
                if c.find("skipped") is not None:
                    res[name] = "skip"
                elif c.find("failure") is not None or c.find("error") is not None:
                    res[name] = "fail"
                else:
                    res[name] = "pass"
    walk(root, [])
    if p.returncode != 0 and not res:
        res["<load>"] = "fail"
    return res


todo = [f for f in files if f not in old]
jobs = int(os.environ.get("UPSTREAM_NODE_JOBS", max(1, (os.cpu_count() or 2) // 2)))
with ThreadPoolExecutor(jobs) as ex:
    ran = dict(zip(todo, ex.map(run, todo)))
results = {f: old[f] if f in old else ran[f] for f in files}
json.dump(results, open(out_json, "w"), indent="\t", sort_keys=True)
