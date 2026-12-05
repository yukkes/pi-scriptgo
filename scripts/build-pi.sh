#!/bin/bash
# Build the pi binary with a local -modfile replacement of github.com/dop251/goja
# that disables its unused reflect.Value.Method / reflect.Type.Method dispatch
# (object_goreflect.go).
#
# deps/jiti bridges every host object through goja.DynamicObject (rtObject),
# never through goja's struct-method reflection. Removing those two reflect
# calls restores the Go linker's method dead-code elimination across the whole
# binary (~3.7 MB .text reduction) without vendoring goja in git.
#
# Usage:
#   scripts/build-pi.sh [extra go build flags...]
#   OUT=/path/to/pi scripts/build-pi.sh
#   scripts/build-pi.sh --modfile-only   # prints the generated -modfile path
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

GOJA_INFO=$(go list -m -f '{{.Version}} {{.Dir}}' github.com/dop251/goja)
GOJA_VER=${GOJA_INFO%% *}
GOJA_DIR=${GOJA_INFO#* }
if [ -z "$GOJA_DIR" ] || [ ! -f "$GOJA_DIR/object_goreflect.go" ]; then
	go mod download github.com/dop251/goja
	GOJA_INFO=$(go list -m -f '{{.Version}} {{.Dir}}' github.com/dop251/goja)
	GOJA_VER=${GOJA_INFO%% *}
	GOJA_DIR=${GOJA_INFO#* }
fi

STAGE="$ROOT/.work/goja-nodce"
GOJA_COPY="$STAGE/pkg"
STAMP="$STAGE/.version"
MODFILE="$STAGE/go.mod"

if [ ! -f "$STAMP" ] || [ "$(cat "$STAMP")" != "$GOJA_VER" ] || [ ! -f "$GOJA_COPY/object_goreflect.go" ]; then
	rm -rf "$GOJA_COPY"
	mkdir -p "$STAGE"
	cp -R "$GOJA_DIR" "$GOJA_COPY"
	chmod -R u+w "$GOJA_COPY"
	python3 - "$GOJA_COPY/object_goreflect.go" <<'PY'
import re, sys

path = sys.argv[1]
src = open(path, "r", encoding="utf-8").read()

def replace_func(code: str, sig_prefix: str, replacement: str) -> str:
    start = code.find(sig_prefix)
    if start < 0:
        raise SystemExit(f"goja-nodce: could not find {sig_prefix!r} in {path}")
    end = code.find("\nfunc ", start + len(sig_prefix))
    if end < 0:
        raise SystemExit(f"goja-nodce: could not find end of {sig_prefix!r} in {path}")
    return code[:start] + replacement + "\n" + code[end:]

patched = replace_func(
    src,
    "func (o *objectGoReflect) _getMethod(jsName string) reflect.Value {",
    "func (o *objectGoReflect) _getMethod(jsName string) reflect.Value { return reflect.Value{} }",
)
patched = replace_func(
    patched,
    "func (r *Runtime) buildMethodsInfo(t reflect.Type)",
    "func (r *Runtime) buildMethodsInfo(t reflect.Type) *reflectMethodsInfo { return &emptyMethodsInfo }",
)

if re.search(r"\.(Method|MethodByName)\s*\(", patched):
    raise SystemExit(f"goja-nodce: reflect.Method/MethodByName still present in {path}")

with open(path, "w", encoding="utf-8") as f:
    f.write(patched)
PY
	printf '%s\n' "$GOJA_VER" > "$STAMP"
fi

# Generate a companion go.mod + go.sum in .work/goja-nodce with relative
# replace paths rewritten to absolute paths plus the DCE-clean goja replace.
python3 - "$ROOT" "$STAGE" "$GOJA_COPY" <<'PY'
import os, re, shutil, sys

root, stage, goja_copy = sys.argv[1], sys.argv[2], sys.argv[3]
src_mod = open(os.path.join(root, "go.mod"), "r", encoding="utf-8").read()

def abs_replace(m: re.Match) -> str:
    prefix, target = m.group(1), m.group(2)
    if target.startswith(".") or target.startswith("/"):
        target = os.path.normpath(os.path.join(root, target))
    return f"{prefix}{target}"

out_mod = re.sub(r"(?m)^(replace\s+\S+\s*=>\s*)(\S+)$", abs_replace, src_mod)
out_mod = out_mod.rstrip() + f"\nreplace github.com/dop251/goja => {goja_copy}\n"

mod_path = os.path.join(stage, "go.mod")
if not os.path.exists(mod_path) or open(mod_path, "r", encoding="utf-8").read() != out_mod:
    with open(mod_path, "w", encoding="utf-8") as f:
        f.write(out_mod)

src_sum = os.path.join(root, "go.sum")
dst_sum = os.path.join(stage, "go.sum")
if os.path.exists(src_sum):
    if not os.path.exists(dst_sum) or open(dst_sum, "rb").read() != open(src_sum, "rb").read():
        shutil.copyfile(src_sum, dst_sum)
PY

if [ "${1:-}" = "--modfile-only" ]; then
	echo "$MODFILE"
	exit 0
fi

OUT="${OUT:-$ROOT/.work/bin/pi}"
mkdir -p "$(dirname "$OUT")"
exec go build -modfile="$MODFILE" -p "${GO_BUILD_P:-8}" -o "$OUT" "$@" ./gen/codingagent
