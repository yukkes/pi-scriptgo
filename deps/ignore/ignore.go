// Package ignore binds the npm `ignore` package to PiG's pure-Go internal/ignorerules.
package ignore

import (
	"strings"

	"pi-scriptgo/deps/pig/ignorerules"
	"scriptgo/rt"
)

// Ignore implements the `ignore` package's Ignore instance.
type Ignore struct {
	rules []ignorerules.Rule
}

// Default implements `ignore(options?)`.
func Default(_ ...rt.Value) *Ignore {
	return &Ignore{}
}

// Add implements `ig.add(patterns)` accepting either a string or an array of strings.
func (ig *Ignore) Add(patterns rt.Value) *Ignore {
	if patterns == nil || patterns == rt.Undefined || patterns == rt.Null {
		return ig
	}
	var lines []string
	switch v := patterns.(type) {
	case string:
		lines = strings.Split(strings.ReplaceAll(v, "\r\n", "\n"), "\n")
	case *rt.Array[string]:
		for _, s := range v.Items {
			lines = append(lines, strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")...)
		}
	case *rt.Array[rt.Value]:
		for _, el := range v.Items {
			lines = append(lines, strings.Split(strings.ReplaceAll(rt.ToString(el), "\r\n", "\n"), "\n")...)
		}
	default:
		if rt.IsArray(patterns) {
			n := int(rt.ToNumber(rt.GetProp(patterns, "length")))
			for i := 0; i < n; i++ {
				s := rt.ToString(rt.GetIndex(patterns, float64(i)))
				lines = append(lines, strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")...)
			}
		} else {
			lines = strings.Split(strings.ReplaceAll(rt.ToString(patterns), "\r\n", "\n"), "\n")
		}
	}
	ig.rules = ignorerules.AppendPatterns(ig.rules, lines)
	return ig
}

// Ignores implements `ig.ignores(pathname)`.
func (ig *Ignore) Ignores(pathname string) bool {
	isDir := strings.HasSuffix(pathname, "/")
	clean := strings.TrimSuffix(pathname, "/")
	if clean == "" {
		return false
	}
	return ignorerules.Ignored(clean, isDir, "", ig.rules)
}

// Filter implements `ig.filter(pathnames)`.
func (ig *Ignore) Filter(pathnames *rt.Array[string]) *rt.Array[string] {
	out := rt.NewArray[string]()
	if pathnames == nil {
		return out
	}
	for _, p := range pathnames.Items {
		if !ig.Ignores(p) {
			out.Push(p)
		}
	}
	return out
}

// GetField supports dynamic property access on *Ignore.
func (ig *Ignore) GetField(name string) (rt.Value, bool) {
	switch name {
	case "add":
		return func(p rt.Value) rt.Value { return ig.Add(p) }, true
	case "ignores":
		return func(p rt.Value) rt.Value { return ig.Ignores(rt.ToString(p)) }, true
	case "filter":
		return func(p rt.Value) rt.Value { return ig.Filter(rt.AsArray[string](p, rt.ToString)) }, true
	}
	return nil, false
}

// SetField satisfies rt.Fields.
func (ig *Ignore) SetField(string, rt.Value) bool { return false }

// HasMethod satisfies rt.Methods.
func (ig *Ignore) HasMethod(name string) bool {
	return name == "add" || name == "ignores" || name == "filter"
}

// CallMethod supports dynamic method dispatch on *Ignore.
func (ig *Ignore) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "add":
		if len(args) > 0 {
			return ig.Add(args[0]), true
		}
		return ig, true
	case "ignores":
		if len(args) > 0 {
			return ig.Ignores(rt.ToString(args[0])), true
		}
		return false, true
	case "filter":
		if len(args) > 0 {
			return ig.Filter(rt.AsArray[string](args[0], rt.ToString)), true
		}
		return rt.NewArray[string](), true
	}
	return nil, false
}
