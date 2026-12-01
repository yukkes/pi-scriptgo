// Package semver binds the npm `semver` package to PiG's pure-Go internal/nodesemver.
package semver

import (
	"strings"

	"pi-scriptgo/deps/pig/nodesemver"
	"scriptgo/rt"
)

func strArg(v rt.Value) (string, bool) {
	if v == nil || v == rt.Undefined || v == rt.Null {
		return "", false
	}
	if s, ok := v.(string); ok {
		return s, true
	}
	if opt, ok := v.(rt.Opt[string]); ok {
		return opt.V, opt.Ok
	}
	return rt.ToString(v), true
}

func parseOrThrow(v rt.Value) *nodesemver.SemVer {
	s, ok := strArg(v)
	if !ok {
		rt.Throw(rt.NewTypeError("Invalid Version"))
	}
	sv, err := nodesemver.Parse(s)
	if err != nil {
		rt.Throw(rt.NewTypeError("Invalid Version: " + s))
	}
	return sv
}

// Valid implements `semver.valid(version, optionsOrLoose?)`.
func Valid(version rt.Value, _ ...rt.Value) rt.Value {
	s, ok := strArg(version)
	if !ok {
		return rt.Null
	}
	if _, err := nodesemver.Parse(s); err != nil {
		return rt.Null
	}
	clean := strings.TrimSpace(s)
	clean = strings.TrimPrefix(clean, "v")
	if idx := strings.IndexByte(clean, '+'); idx >= 0 {
		clean = clean[:idx]
	}
	return clean
}

// ValidRange implements `semver.validRange(range, optionsOrLoose?)`.
func ValidRange(rng rt.Value, _ ...rt.Value) rt.Value {
	s, ok := strArg(rng)
	if !ok {
		return rt.Null
	}
	res, valid := nodesemver.ValidRange(s)
	if !valid {
		return rt.Null
	}
	return res
}

// Compare implements `semver.compare(v1, v2, optionsOrLoose?)`.
func Compare(v1, v2 rt.Value, _ ...rt.Value) float64 {
	a := parseOrThrow(v1)
	b := parseOrThrow(v2)
	return float64(a.Compare(b))
}

// Rcompare implements `semver.rcompare(v1, v2, optionsOrLoose?)` (exported as a function value).
var Rcompare = func(v1, v2 rt.Value, _ ...rt.Value) float64 {
	return Compare(v2, v1)
}

// Gt implements `semver.gt(v1, v2, optionsOrLoose?)`.
func Gt(v1, v2 rt.Value, _ ...rt.Value) bool {
	return Compare(v1, v2) > 0
}

// Satisfies implements `semver.satisfies(version, range, optionsOrLoose?)`.
func Satisfies(version, rng rt.Value, _ ...rt.Value) bool {
	vs, ok1 := strArg(version)
	rs, ok2 := strArg(rng)
	if !ok1 || !ok2 {
		return false
	}
	return nodesemver.Satisfies(vs, rs)
}

// MaxSatisfying implements `semver.maxSatisfying(versions, range, optionsOrLoose?)`.
// MaxSatisfying is semver.maxSatisfying(versions, range): versions is any
// array of version strings.
func MaxSatisfying(versions rt.Value, rng rt.Value, _ ...rt.Value) rt.Value {
	rs, ok := strArg(rng)
	if !ok || rt.IsNullish(versions) {
		return rt.Null
	}
	var list []string
	for _, v := range rt.IterValues(versions) {
		list = append(list, rt.ToString(v))
	}
	res, found := nodesemver.MaxSatisfying(list, rs)
	if !found {
		return rt.Null
	}
	return res
}
