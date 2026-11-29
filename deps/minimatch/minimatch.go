// Package minimatch binds the npm `minimatch` package to PiG's pure-Go internal/minimatch.
package minimatch

import (
	"pi-scriptgo/deps/jsconv"
	pigmm "pi-scriptgo/deps/pig/minimatch"
	"scriptgo/rt"
)

// Matcher wraps *pigmm.Minimatch for `new Minimatch(pattern, options?)`.
type Matcher struct {
	inner *pigmm.Minimatch
}

func parseOptions(opts rt.Value) pigmm.Options {
	if opts == nil || opts == rt.Undefined || opts == rt.Null {
		return pigmm.Options{}
	}
	return pigmm.Options{
		NoCase:   jsconv.BoolProp(opts, "nocase", false),
		NoExt:    jsconv.BoolProp(opts, "noext", false),
		Dot:      jsconv.BoolProp(opts, "dot", false),
		NoNegate: jsconv.BoolProp(opts, "nonegate", false),
		Platform: jsconv.StringProp(opts, "platform", ""),
	}
}

// NewMinimatch implements `new Minimatch(pattern, options?)`.
func NewMinimatch(pattern string, options ...rt.Value) *Matcher {
	var opt rt.Value
	if len(options) > 0 {
		opt = options[0]
	}
	m, err := pigmm.New(pattern, parseOptions(opt))
	if err != nil {
		rt.Throw(rt.NewTypeError(err.Error()))
	}
	return &Matcher{inner: m}
}

// Match implements `matcher.match(f)`.
func (m *Matcher) Match(f string) bool {
	if m == nil || m.inner == nil {
		return false
	}
	return m.inner.Match(f)
}

// Minimatch implements `minimatch(p, pattern, options?)`.
func Minimatch(p string, pattern string, options ...rt.Value) bool {
	var opt rt.Value
	if len(options) > 0 {
		opt = options[0]
	}
	return pigmm.Match(p, pattern, parseOptions(opt))
}

// GetField supports dynamic property access on *Matcher.
func (m *Matcher) GetField(name string) (rt.Value, bool) {
	if name == "match" {
		return func(f rt.Value) rt.Value { return m.Match(rt.ToString(f)) }, true
	}
	return nil, false
}

// SetField satisfies rt.Fields.
func (m *Matcher) SetField(string, rt.Value) bool { return false }

// HasMethod satisfies rt.Methods.
func (m *Matcher) HasMethod(name string) bool { return name == "match" }

// CallMethod supports dynamic method calls on *Matcher.
func (m *Matcher) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if name == "match" && len(args) > 0 {
		return m.Match(rt.ToString(args[0])), true
	}
	return nil, false
}
