// Package yaml binds the npm `yaml` package to PiG's pure-Go internal/yaml12 parser.
package yaml

import (
	"pi-scriptgo/deps/jsconv"
	"pi-scriptgo/deps/pig/yaml12"
	"scriptgo/rt"
)

// Parse implements `yaml.parse(src, options?)`.
func Parse(src string, _ ...rt.Value) rt.Value {
	val, err := yaml12.ParseOrdered(src)
	if err != nil {
		rt.Throw(rt.NewError(err.Error()))
	}
	return convertYAML(val)
}

func convertYAML(v any) rt.Value {
	switch x := v.(type) {
	case nil:
		return rt.Null
	case yaml12.Object:
		obj := rt.NewObject()
		for _, k := range x.Keys {
			obj.Put(k, convertYAML(x.Values[k]))
		}
		return obj
	case *yaml12.Object:
		if x == nil {
			return rt.Null
		}
		obj := rt.NewObject()
		for _, k := range x.Keys {
			obj.Put(k, convertYAML(x.Values[k]))
		}
		return obj
	case []any:
		elems := make([]rt.Value, len(x))
		for i, item := range x {
			elems[i] = convertYAML(item)
		}
		return rt.FromSlice(elems)
	case map[string]any:
		obj := rt.NewObject()
		for k, val := range x {
			obj.Put(k, convertYAML(val))
		}
		return obj
	case yaml12.Date:
		return rt.NewDate(x.MS)
	case yaml12.Set:
		s := rt.NewSet[rt.Value]()
		for _, item := range x.Values {
			s.Add(convertYAML(item))
		}
		return s
	case yaml12.Map:
		m := rt.NewMap[rt.Value, rt.Value]()
		for i := 0; i < len(x.Keys) && i < len(x.Values); i++ {
			m.Set(convertYAML(x.Keys[i]), convertYAML(x.Values[i]))
		}
		return m
	case yaml12.Symbol:
		return rt.SymbolFor(string(x))
	default:
		return jsconv.ToRT(v)
	}
}
