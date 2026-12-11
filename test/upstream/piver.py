"""The Pi version the upstream test runner works on, and its checkout.

PI_VERSION selects it; by default it is the version scriptgo.json builds
(.work/pi-<version>/...), so the tests run against the sources the binary
is generated from. `python3 test/upstream/piver.py` prints it.
"""
import os, re

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
_DIR_RE = re.compile(r"\.work/pi-([0-9][^/\"]*)/")


def pi_version():
    v = os.environ.get("PI_VERSION")
    if v:
        return v
    m = _DIR_RE.search(open(os.path.join(ROOT, "scriptgo.json")).read())
    if not m:
        raise SystemExit("piver: no .work/pi-<version>/ path in scriptgo.json; set PI_VERSION")
    return m.group(1)


def retarget(text):
    """text with every .work/pi-<v>/ path pointing at pi_version()."""
    return _DIR_RE.sub(".work/pi-" + pi_version() + "/", text)


PI_DIR = os.path.join(ROOT, ".work", "pi-" + pi_version())
PI_PKGS = os.path.join(PI_DIR, "packages")

if __name__ == "__main__":
    print(pi_version())
