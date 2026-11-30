//go:build goja

package jiti

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dop251/goja"
	"pi-scriptgo/deps/jsconv"
	"scriptgo/rt"
)

// EngineName identifies the active jiti backend.
const EngineName = "goja"

// loadModule evaluates a JS extension in-process using the embedded goja engine
// (no external Node.js binary required).
func loadModule(_ string, specifier string, wantDefault bool) (rt.Value, error) {
	absPath := specifier
	if !filepath.IsAbs(absPath) {
		if p, err := filepath.Abs(specifier); err == nil {
			absPath = p
		}
	}
	srcBytes, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("goja jiti cannot read %q: %w", specifier, err)
	}
	src := normalizeCommonJS(string(srcBytes))

	vm := goja.New()
	moduleObj := vm.NewObject()
	exportsObj := vm.NewObject()
	_ = moduleObj.Set("exports", exportsObj)
	_ = vm.Set("module", moduleObj)
	_ = vm.Set("exports", exportsObj)
	_ = vm.Set("console", map[string]any{
		"log":   func(...any) {},
		"warn":  func(...any) {},
		"error": func(...any) {},
	})

	wrapped := "(function(module, exports){\n" + src + "\n})(module, exports);"
	if _, err := vm.RunString(wrapped); err != nil {
		return nil, fmt.Errorf("goja eval failed for %s: %w", absPath, err)
	}

	exported := moduleObj.Get("exports")
	defVal := exported
	if obj, ok := exported.(*goja.Object); ok {
		if d := obj.Get("default"); d != nil && !goja.IsUndefined(d) {
			defVal = d
		}
	}

	wrapCallable := func(fn goja.Callable) rt.Value {
		return func(args ...rt.Value) rt.Value {
			var api rt.Value = rt.Undefined
			if len(args) > 0 {
				api = args[0]
			}
			gojaAPI := vm.NewObject()
			_ = gojaAPI.Set("registerFlag", func(call goja.FunctionCall) goja.Value {
				if len(call.Arguments) >= 2 && api != nil && api != rt.Undefined && api != rt.Null {
					rt.CallMethod(api, "registerFlag", call.Argument(0).String(), jsconv.ToRT(call.Argument(1).Export()))
				}
				return goja.Undefined()
			})
			_ = gojaAPI.Set("registerCommand", func(call goja.FunctionCall) goja.Value {
				if len(call.Arguments) >= 2 && api != nil && api != rt.Undefined && api != rt.Null {
					rt.CallMethod(api, "registerCommand", call.Argument(0).String(), jsconv.ToRT(call.Argument(1).Export()))
				}
				return goja.Undefined()
			})
			if _, err := fn(goja.Undefined(), gojaAPI); err != nil {
				rt.Throw(rt.NewError("goja extension error: " + err.Error()))
			}
			return rt.Undefined
		}
	}

	if fn, ok := goja.AssertFunction(defVal); ok {
		factory := wrapCallable(fn)
		if wantDefault {
			return factory, nil
		}
		ns := rt.NewObject()
		ns.Put("default", factory)
		return ns, nil
	}

	if wantDefault {
		return jsconv.ToRT(defVal.Export()), nil
	}
	ns := rt.NewObject()
	ns.Put("default", jsconv.ToRT(defVal.Export()))
	return ns, nil
}

// normalizeCommonJS rewrites basic `export default` syntax to `module.exports.default =`
// so simple ESM extensions execute cleanly inside goja.
func normalizeCommonJS(src string) string {
	return strings.Replace(src, "export default ", "module.exports.default = ", 1)
}
