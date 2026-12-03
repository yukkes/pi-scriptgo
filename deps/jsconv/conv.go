// Package jsconv converts between plain Go values (map[string]any, []any,
// primitives) and scriptgo/rt dynamic values (*rt.Object, *rt.Array[rt.Value],
// rt.Null, rt.Undefined, float64, string, bool).
package jsconv

import (
	"math"
	"math/big"

	"pi-scriptgo/deps/pig/chord/chordjson"
	"scriptgo/rt"
)

// ToRT converts a Go value produced by PiG's pure-Go parsers into a scriptgo rt.Value.
func ToRT(v any) rt.Value {
	switch x := v.(type) {
	case nil:
		return rt.Null
	case bool:
		return x
	case string:
		return x
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case int32:
		return float64(x)
	case uint:
		return float64(x)
	case uint64:
		return float64(x)
	case *big.Int:
		if x == nil {
			return rt.Null
		}
		return &rt.BigInt{V: new(big.Int).Set(x)}
	case []any:
		elems := make([]rt.Value, len(x))
		for i, item := range x {
			elems[i] = ToRT(item)
		}
		return rt.FromSlice(elems)
	case []string:
		return rt.FromSlice(append([]string(nil), x...))
	case map[string]any:
		obj := rt.NewObject()
		for k, val := range x {
			obj.Put(k, ToRT(val))
		}
		return obj
	case *chordjson.Object:
		if x == nil {
			return rt.Null
		}
		obj := rt.NewObject()
		for _, k := range x.Keys() {
			if val, ok := x.Get(k); ok {
				obj.Put(k, ToRT(val))
			}
		}
		return obj
	default:
		return v
	}
}

// FromRT converts a scriptgo rt.Value (including *rt.Object, *rt.Array, *rt.Record,
// structs with GetField/Keys, or primitives) into plain Go values suitable for
// JSON-oriented Go packages (NaN/Infinity become nil).
func FromRT(v rt.Value) any {
	return fromRT(v, false)
}

// FromRTValue converts a scriptgo rt.Value into plain Go values while preserving
// non-finite float64 values (NaN, ±Infinity) as float64 rather than nil.
func FromRTValue(v rt.Value) any {
	return fromRT(v, true)
}

func fromRT(v rt.Value, keepNonFinite bool) any {
	if v == nil || v == rt.Undefined || v == rt.Null {
		return nil
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x
	case float64:
		if !keepNonFinite && (math.IsNaN(x) || math.IsInf(x, 0)) {
			return nil
		}
		return x
	case int:
		return float64(x)
	case *rt.BigInt:
		if x == nil {
			return nil
		}
		return x.V
	case *rt.Object:
		if x == nil {
			return nil
		}
		keys := x.Keys().Items
		m := make(map[string]any, len(keys))
		for _, k := range keys {
			val := x.Get(k)
			if val == rt.Undefined {
				continue
			}
			m[k] = fromRT(val, keepNonFinite)
		}
		return m
	case *rt.Array[rt.Value]:
		if x == nil {
			return nil
		}
		out := make([]any, len(x.Items))
		for i, el := range x.Items {
			out[i] = fromRT(el, keepNonFinite)
		}
		return out
	case *rt.Array[string]:
		if x == nil {
			return nil
		}
		out := make([]any, len(x.Items))
		for i, el := range x.Items {
			out[i] = el
		}
		return out
	case *rt.Array[float64]:
		if x == nil {
			return nil
		}
		out := make([]any, len(x.Items))
		for i, el := range x.Items {
			if !keepNonFinite && (math.IsNaN(el) || math.IsInf(el, 0)) {
				out[i] = nil
			} else {
				out[i] = el
			}
		}
		return out
	case *rt.Array[bool]:
		if x == nil {
			return nil
		}
		out := make([]any, len(x.Items))
		for i, el := range x.Items {
			out[i] = el
		}
		return out
	case *rt.Record[rt.Value]:
		if x == nil {
			return nil
		}
		keys := x.Keys().Items
		m := make(map[string]any, len(keys))
		for _, k := range keys {
			val := x.Get(k)
			if val == rt.Undefined {
				continue
			}
			m[k] = fromRT(val, keepNonFinite)
		}
		return m
	case *rt.Record[string]:
		if x == nil {
			return nil
		}
		keys := x.Keys().Items
		m := make(map[string]any, len(keys))
		for _, k := range keys {
			m[k] = x.Get(k)
		}
		return m
	default:
		if rt.IsArray(v) {
			n := int(rt.ToNumber(rt.GetProp(v, "length")))
			out := make([]any, n)
			for i := 0; i < n; i++ {
				out[i] = fromRT(rt.GetIndex(v, float64(i)), keepNonFinite)
			}
			return out
		}
		keys := rt.ObjectKeysAny(v)
		if len(keys) > 0 {
			m := make(map[string]any, len(keys))
			for _, k := range keys {
				val := rt.GetProp(v, k)
				if val == rt.Undefined {
					continue
				}
				m[k] = fromRT(val, keepNonFinite)
			}
			return m
		}
		return v
	}
}

// StringOpt extracts a string from rt.Value or rt.Opt[string].
func StringOpt(v rt.Value) (string, bool) {
	if v == nil || v == rt.Undefined || v == rt.Null {
		return "", false
	}
	if opt, ok := v.(rt.Opt[string]); ok {
		return opt.V, opt.Ok
	}
	if s, ok := v.(string); ok {
		return s, true
	}
	return rt.ToString(v), true
}

// BoolProp reads an optional boolean property from a dynamic options object.
func BoolProp(opts rt.Value, key string, def bool) bool {
	if opts == nil || opts == rt.Undefined || opts == rt.Null {
		return def
	}
	v := rt.GetProp(opts, key)
	if v == nil || v == rt.Undefined || v == rt.Null {
		return def
	}
	if opt, ok := v.(rt.Opt[bool]); ok {
		if !opt.Ok {
			return def
		}
		return opt.V
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return rt.Truthy(v)
}

// IntProp reads an optional integer property from a dynamic options object.
func IntProp(opts rt.Value, key string, def int) int {
	if opts == nil || opts == rt.Undefined || opts == rt.Null {
		return def
	}
	v := rt.GetProp(opts, key)
	if v == nil || v == rt.Undefined || v == rt.Null {
		return def
	}
	if opt, ok := v.(rt.Opt[float64]); ok {
		if !opt.Ok {
			return def
		}
		return int(opt.V)
	}
	return int(rt.ToNumber(v))
}

// StringProp reads an optional string property from a dynamic options object.
func StringProp(opts rt.Value, key string, def string) string {
	if opts == nil || opts == rt.Undefined || opts == rt.Null {
		return def
	}
	v := rt.GetProp(opts, key)
	if v == nil || v == rt.Undefined || v == rt.Null {
		return def
	}
	if opt, ok := v.(rt.Opt[string]); ok {
		if !opt.Ok {
			return def
		}
		return opt.V
	}
	if s, ok := v.(string); ok {
		return s
	}
	return rt.ToString(v)
}
