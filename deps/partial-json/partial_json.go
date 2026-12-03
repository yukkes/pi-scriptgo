// Package partialjson binds the npm `partial-json` package to PiG's pure-Go partialJSONParser.
package partialjson

import (
	"strconv"
	"strings"

	"pi-scriptgo/deps/jsconv"
	"scriptgo/rt"
)

func unsortedKeyOrder(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	return append([]string(nil), keys...)
}

func (o schemaObjectOrder) dropSubtree(prefix string) schemaObjectOrder {
	if o == nil {
		return nil
	}
	dropped := schemaObjectOrder{}
	for k, v := range o {
		if k == prefix || strings.HasPrefix(k, prefix+"/") {
			dropped[k] = v
			delete(o, k)
		}
	}
	return dropped
}

func toRTOrdered(v any, order schemaObjectOrder, path string) rt.Value {
	switch x := v.(type) {
	case map[string]any:
		obj := rt.NewObject()
		if keys, ok := order[path]; ok {
			seen := make(map[string]bool, len(keys))
			for _, k := range keys {
				if val, exists := x[k]; exists {
					obj.Put(k, toRTOrdered(val, order, schemaPath(path, k)))
					seen[k] = true
				}
			}
			for k, val := range x {
				if !seen[k] {
					obj.Put(k, toRTOrdered(val, order, schemaPath(path, k)))
				}
			}
		} else {
			for k, val := range x {
				obj.Put(k, toRTOrdered(val, order, schemaPath(path, k)))
			}
		}
		return obj
	case []any:
		elems := make([]rt.Value, len(x))
		for i, item := range x {
			elems[i] = toRTOrdered(item, order, schemaPath(path, strconv.Itoa(i)))
		}
		return rt.FromSlice(elems)
	default:
		return jsconv.ToRT(v)
	}
}

// Parse implements `partial-json`'s `parse(jsonString, allowPartial?)`.
func Parse(jsonString string, _ ...rt.Value) rt.Value {
	p := partialJSONParser{input: jsonString}
	val, ok := p.parseAny("")
	if !ok {
		rt.Throw(rt.NewSyntaxError("Unexpected end of partial JSON input"))
	}
	// As npm partial-json: -0, Infinity and NaN stay as they are (PiG's
	// nonFiniteToNull exists for Go's encoding/json; rt values keep them and
	// JSON.stringify writes them as Node does).
	return toRTOrdered(val, p.order, "")
}
