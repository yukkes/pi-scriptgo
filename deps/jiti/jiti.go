// Package jiti binds `jiti` and `jiti/static` (`createJiti`) to an extension
// loader that runs extensions in-process on an embedded JS engine (goja, with
// a built-in lightweight TypeScript stripper): no Node.js binary is needed (engine.go).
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
	return j.importModule(specifier, wantDefault)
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
