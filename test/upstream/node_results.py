"""Run Pi's test files with `node --test` and write {file: {test: status}}
with the same test names as the Go runner ("suite > test").

usage: python3 test/upstream/node_results.py <pkg> <out.json> [files...]
"""
import json, os, subprocess, sys
import xml.etree.ElementTree as ET

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
pkg, out_json = sys.argv[1], sys.argv[2]
pdir = os.path.join(ROOT, ".work/pi-1.7.0/packages", pkg)
files = sys.argv[3:] or sorted(f for f in os.listdir(os.path.join(pdir, "test")) if f.endswith(".test.ts"))

vitest = "vitest" in open(os.path.join(pdir, "package.json")).read()
results = {}
for f in files:
    if vitest:
        xml = os.path.join(ROOT, ".work/upstream/vitest.xml")
        if os.path.exists(xml):
            os.remove(xml)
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
        res["<load>"] = "fail"
        results[f] = res
        continue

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
    results[f] = res
json.dump(results, open(out_json, "w"), indent="\t", sort_keys=True)
