// Package jiti binds `jiti` and `jiti/static` (`createJiti`) to an extension loader.
//
// By default (without `-tags goja`), extensions are loaded via a Node.js subprocess
// bridge (matching PiG's extension host model) so external JS/TS extensions have full
// Node/npm compatibility with zero runtime overhead when no extensions are loaded.
//
// Building with `-tags goja` swaps in an embedded github.com/dop251/goja JS engine
// for standalone single-binary execution with no external Node.js binary required.
package jiti

import (
	"pi-scriptgo/deps/jsconv"
	"scriptgo/rt"
)

// Jiti represents the loader instance returned by `createJiti(baseURL, options?)`.
type Jiti struct {
	BaseURL string
	Options rt.Value
}

// CreateJiti implements `createJiti(baseURL, options?)`.
func CreateJiti(baseURL rt.Value, opts ...rt.Value) *Jiti {
	var o rt.Value = rt.Undefined
	if len(opts) > 0 {
		o = opts[0]
	}
	return &Jiti{
		BaseURL: rt.ToString(baseURL),
		Options: o,
	}
}

// Import implements `jiti.import(specifier, options?)`.
func (j *Jiti) Import(specifier string, opts ...rt.Value) *rt.Promise[rt.Value] {
	wantDefault := false
	if len(opts) > 0 {
		wantDefault = jsconv.BoolProp(opts[0], "default", false)
	}
	return rt.Async(func() (rt.Value, error) {
		return loadModule(j.BaseURL, specifier, wantDefault)
	})
}

func (j *Jiti) GetField(name string) (rt.Value, bool) {
	if name == "import" {
		return func(args ...rt.Value) rt.Value {
			spec := ""
			if len(args) > 0 {
				spec = rt.ToString(args[0])
			}
			return j.Import(spec, args[1:]...)
		}, true
	}
	return nil, false
}
func (j *Jiti) SetField(string, rt.Value) bool { return false }
func (j *Jiti) HasMethod(name string) bool     { return name == "import" }
func (j *Jiti) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if name == "import" {
		spec := ""
		if len(args) > 0 {
			spec = rt.ToString(args[0])
		}
		return j.Import(spec, args[1:]...), true
	}
	return nil, false
}
