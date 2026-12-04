package jiti

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/dop251/goja"
	"scriptgo/rt"
	node_fetch "scriptgo/rt/node/fetch"
	node_process "scriptgo/rt/node/process"
)

// ---- modules -------------------------------------------------------------

type loader struct {
	e         *engine
	virtual   rt.Value
	tryNative bool
	cache     map[string]*goja.Object
}

var sourceExts = []string{".ts", ".tsx", ".mts", ".cts", ".js", ".mjs", ".cjs", ".jsx", ".json"}

// require is CommonJS require(spec) from a module in dir.
// When nativeESM is true (a plain .js/.mjs module with tryNative enabled),
// a physical node_modules dependency under an ancestor "type":"module"
// package takes precedence over virtualModules (matching Node's jiti).
func (l *loader) require(dir, spec string, nativeESM bool) goja.Value {
	isBare := !filepath.IsAbs(spec) && !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") &&
		spec != "." && spec != ".." && !strings.HasPrefix(spec, "file://") && !strings.HasPrefix(spec, "node:")
	if nativeESM && l.tryNative && isBare {
		if f := resolveNativePackage(dir, spec); f != "" {
			return l.load(f)
		}
	}
	if !rt.IsNullish(l.virtual) && rt.HasProp(l.virtual, spec) {
		ns := rt.GetProp(l.virtual, spec)
		if o, ok := ns.(*rt.Object); ok {
			namespaces[o] = true
		}
		return l.e.toJS(ns)
	}
	name := strings.TrimPrefix(spec, "node:")
	if name == "process" {
		return l.e.toJS(node_process.Self())
	}
	if name == "events" {
		return l.e.eventsMod
	}
	if name == "module" {
		return l.moduleBuiltin()
	}
	if name == "stream/web" {
		rs := l.e.toJS(node_fetch.NewReadableStream)
		obj := l.e.vm.NewObject()
		obj.Set("ReadableStream", rs)
		obj.Set("default", obj)
		return obj
	}
	if m, ok := rt.BuiltinModule(name); ok {
		return l.e.toJS(m)
	}
	file := l.resolve(dir, spec)
	if file == "" {
		panic(l.e.vm.NewGoError(fmt.Errorf("Cannot find module '%s' from '%s'", spec, dir)))
	}
	return l.load(file)
}

func (l *loader) resolve(dir, spec string) string {
	if strings.HasPrefix(spec, "file://") {
		if u, err := url.Parse(spec); err == nil {
			spec = u.Path
		}
	}
	if strings.HasPrefix(spec, "#") {
		return resolveImports(dir, spec)
	}
	if filepath.IsAbs(spec) || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") || spec == "." || spec == ".." {
		p := spec
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, spec)
		}
		return resolveFile(p)
	}
	return resolvePackage(dir, spec)
}

// moduleBuiltin returns the node:module builtin wired to this loader.
func (l *loader) moduleBuiltin() *goja.Object {
	vm := l.e.vm
	mod := vm.NewObject()
	createReq := func(c goja.FunctionCall) goja.Value {
		base := c.Argument(0).String()
		if strings.HasPrefix(base, "file://") {
			if u, err := url.Parse(base); err == nil {
				base = u.Path
			}
		}
		baseDir := filepath.Dir(base)
		req := vm.ToValue(func(rc goja.FunctionCall) goja.Value {
			return l.require(baseDir, rc.Argument(0).String(), false)
		}).(*goja.Object)
		req.Set("resolve", func(rc goja.FunctionCall) goja.Value {
			spec := rc.Argument(0).String()
			if f := l.resolve(baseDir, spec); f != "" {
				return vm.ToValue(f)
			}
			panic(vm.NewGoError(fmt.Errorf("Cannot find module '%s' from '%s'", spec, baseDir)))
		})
		req.Set("cache", vm.NewObject())
		return req
	}
	mod.Set("createRequire", createReq)
	mod.Set("isBuiltin", func(c goja.FunctionCall) goja.Value {
		name := strings.TrimPrefix(c.Argument(0).String(), "node:")
		if name == "process" || name == "events" || name == "module" || name == "stream/web" {
			return vm.ToValue(true)
		}
		_, ok := rt.BuiltinModule(name)
		return vm.ToValue(ok)
	})
	mod.Set("default", mod)
	return mod
}

// resolveNativePackage checks whether dir sits under a package.json with
// "type":"module" whose own node_modules provides spec.
func resolveNativePackage(dir, spec string) string {
	for d := dir; ; d = filepath.Dir(d) {
		data, err := os.ReadFile(filepath.Join(d, "package.json"))
		if err == nil {
			var pj struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &pj) == nil && pj.Type == "module" {
				pkg, sub := splitPackageSpec(spec)
				root := filepath.Join(d, "node_modules", pkg)
				if st, err := os.Stat(root); err == nil && st.IsDir() {
					if f := packageEntry(root, sub); f != "" {
						return f
					}
					if f := resolveFile(filepath.Join(root, sub)); f != "" {
						return f
					}
				}
			}
			return ""
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

func splitPackageSpec(spec string) (pkg, sub string) {
	pkg, sub = spec, "."
	parts := strings.SplitN(spec, "/", 3)
	if strings.HasPrefix(spec, "@") && len(parts) >= 2 {
		pkg = parts[0] + "/" + parts[1]
		if len(parts) == 3 {
			sub = "./" + parts[2]
		}
	} else if i := strings.IndexByte(spec, '/'); i >= 0 {
		pkg, sub = spec[:i], "./"+spec[i+1:]
	}
	return pkg, sub
}

func resolveFile(p string) string {
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	// TypeScript sources imported with a .js extension.
	if ext := filepath.Ext(p); ext == ".js" || ext == ".mjs" || ext == ".cjs" {
		base := strings.TrimSuffix(p, ext)
		for _, x := range []string{".ts", ".tsx", ".mts", ".cts"} {
			if st, err := os.Stat(base + x); err == nil && !st.IsDir() {
				return base + x
			}
		}
	}
	for _, x := range sourceExts {
		if st, err := os.Stat(p + x); err == nil && !st.IsDir() {
			return p + x
		}
	}
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		if main := packageEntry(p, "."); main != "" {
			return main
		}
		for _, x := range sourceExts {
			if st, err := os.Stat(filepath.Join(p, "index"+x)); err == nil && !st.IsDir() {
				return filepath.Join(p, "index"+x)
			}
		}
	}
	return ""
}

// resolvePackage finds a bare specifier in the node_modules folders above dir.
func resolvePackage(dir, spec string) string {
	pkg, sub := splitPackageSpec(spec)
	for d := dir; ; d = filepath.Dir(d) {
		root := filepath.Join(d, "node_modules", pkg)
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			if f := packageEntry(root, sub); f != "" {
				return f
			}
			if f := resolveFile(filepath.Join(root, sub)); f != "" {
				return f
			}
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

// packageEntry is the file package.json at root names for the subpath sub.
func packageEntry(root, sub string) string {
	data, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return ""
	}
	var pj struct {
		Main    string `json:"main"`
		Module  string `json:"module"`
		Exports any    `json:"exports"`
	}
	if json.Unmarshal(data, &pj) != nil {
		return ""
	}
	if pj.Exports != nil {
		if f := resolveSubpathTarget(pj.Exports, sub, true); f != "" {
			return resolveFile(filepath.Join(root, f))
		}
	}
	if sub != "." {
		return ""
	}
	for _, m := range []string{pj.Module, pj.Main} {
		if m != "" {
			if f := resolveFile(filepath.Join(root, m)); f != "" {
				return f
			}
		}
	}
	return ""
}

// resolveImports resolves a package.json `#...` subpath import from the
// nearest ancestor package.json containing an "imports" map.
func resolveImports(dir, spec string) string {
	for d := dir; ; d = filepath.Dir(d) {
		data, err := os.ReadFile(filepath.Join(d, "package.json"))
		if err == nil {
			var pj struct {
				Imports map[string]any `json:"imports"`
			}
			if json.Unmarshal(data, &pj) == nil && len(pj.Imports) > 0 {
				if target := resolveSubpathTarget(pj.Imports, spec, false); target != "" {
					if strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") || filepath.IsAbs(target) {
						p := target
						if !filepath.IsAbs(p) {
							p = filepath.Join(d, target)
						}
						return resolveFile(p)
					}
					return resolvePackage(d, target)
				}
			}
			return ""
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

// resolveSubpathTarget resolves sub against a package.json "exports" or
// "imports" value, supporting exact matches and `*` subpath patterns.
func resolveSubpathTarget(table any, sub string, isExports bool) string {
	m, ok := table.(map[string]any)
	if !ok {
		if isExports && sub == "." {
			return exportTarget(table)
		}
		return ""
	}
	// If "exports" is a bare conditions object (no "." or "./" keys), it applies only to ".".
	if isExports {
		hasSubpathKey := false
		for k := range m {
			if k == "." || strings.HasPrefix(k, "./") {
				hasSubpathKey = true
				break
			}
		}
		if !hasSubpathKey {
			if sub == "." {
				return exportTarget(m)
			}
			return ""
		}
	}
	if exact, exists := m[sub]; exists {
		return exportTarget(exact)
	}
	// Wildcard pattern match (longest prefix, then longest suffix per Node spec).
	bestPrefix, bestSuffix := -1, -1
	var bestVal any
	var bestStar string
	for k, v := range m {
		starIdx := strings.IndexByte(k, '*')
		if starIdx < 0 {
			continue
		}
		prefix, suffix := k[:starIdx], k[starIdx+1:]
		if len(sub) < len(prefix)+len(suffix) {
			continue
		}
		if !strings.HasPrefix(sub, prefix) || !strings.HasSuffix(sub, suffix) {
			continue
		}
		if len(prefix) > bestPrefix || (len(prefix) == bestPrefix && len(suffix) > bestSuffix) {
			bestPrefix, bestSuffix = len(prefix), len(suffix)
			bestVal = v
			bestStar = sub[len(prefix) : len(sub)-len(suffix)]
		}
	}
	if bestVal == nil {
		return ""
	}
	t := exportTarget(bestVal)
	if t == "" {
		return ""
	}
	return strings.ReplaceAll(t, "*", bestStar)
}

func exportTarget(t any) string {
	switch x := t.(type) {
	case string:
		return x
	case map[string]any:
		for _, cond := range []string{"node", "import", "require", "default"} {
			if f := exportTarget(x[cond]); f != "" {
				return f
			}
		}
	case []any:
		for _, y := range x {
			if f := exportTarget(y); f != "" {
				return f
			}
		}
	}
	return ""
}

// load evaluates a module file (once per loader) and returns its exports.
func (l *loader) load(file string) goja.Value {
	if m := l.cache[file]; m != nil {
		return m.Get("exports")
	}
	src, err := os.ReadFile(file)
	if err != nil {
		panic(l.e.vm.NewGoError(err))
	}
	vm := l.e.vm
	module := vm.NewObject()
	module.Set("exports", vm.NewObject())
	l.cache[file] = module
	if filepath.Ext(file) == ".json" {
		v, err := vm.RunString("(" + string(src) + ")")
		if err != nil {
			panic(err)
		}
		module.Set("exports", v)
		return v
	}
	code := transform(file, string(src))
	// Extra block lets ESM modules declare `const __dirname` / `const __filename`
	// without colliding with the CommonJS wrapper parameters.
	fn, err := vm.RunScript(file, "(function(exports, require, module, __filename, __dirname, __pi_globalThis, __pi_import){{"+code+"\n}})")
	if err != nil {
		panic(err)
	}
	f, _ := goja.AssertFunction(fn)
	dir := filepath.Dir(file)
	ext := filepath.Ext(file)
	nativeESM := ext == ".js" || ext == ".mjs"
	reqVal := vm.ToValue(func(c goja.FunctionCall) goja.Value { return l.require(dir, c.Argument(0).String(), nativeESM) })
	dynImp, err := l.e.makeDynImport(goja.Undefined(), reqVal)
	if err != nil {
		panic(err)
	}
	if _, err := f(goja.Undefined(), module.Get("exports"), reqVal, module, vm.ToValue(file), vm.ToValue(dir), l.e.global, dynImp); err != nil {
		panic(err)
	}
	return module.Get("exports")
}

// transform is a module's source as CommonJS goja runs.
func transform(file, src string) string {
	return transpile(file, src)
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
