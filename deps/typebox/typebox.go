// Package typebox binds the npm `typebox` schema builder to JSON Schema objects
// compatible with PiG's internal/typebox validator.
package typebox

import (
	"strings"

	"scriptgo/rt"
)

const optionalMarker = "~optional"

func copyOptions(dst *rt.Object, opts ...rt.Value) {
	if len(opts) == 0 || opts[0] == nil || opts[0] == rt.Undefined || opts[0] == rt.Null {
		return
	}
	o := opts[0]
	for _, k := range rt.ObjectKeysAny(o) {
		v := rt.GetProp(o, k)
		if v == rt.Undefined {
			continue
		}
		dst.Put(k, v)
	}
}

func cloneObject(src rt.Value) *rt.Object {
	out := rt.NewObject()
	if src == nil || src == rt.Undefined || src == rt.Null {
		return out
	}
	for _, k := range rt.ObjectKeysAny(src) {
		v := rt.GetProp(src, k)
		if v == rt.Undefined {
			continue
		}
		out.Put(k, v)
	}
	return out
}

func toArray(v rt.Value) *rt.Array[rt.Value] {
	if v == nil || v == rt.Undefined || v == rt.Null {
		return rt.NewArray[rt.Value]()
	}
	if a, ok := v.(*rt.Array[rt.Value]); ok {
		return a
	}
	n := int(rt.ToNumber(rt.GetProp(v, "length")))
	elems := make([]rt.Value, n)
	for i := 0; i < n; i++ {
		elems[i] = rt.GetIndex(v, float64(i))
	}
	return rt.FromSlice(elems)
}

// TypeBuilder exposes TypeBox's `Type.*` schema constructors.
type TypeBuilder struct{}

// Type is the exported `Type` singleton from `typebox`.
var Type = &TypeBuilder{}

func (b *TypeBuilder) String(opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("type", "string")
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Number(opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("type", "number")
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Integer(opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("type", "integer")
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Boolean(opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("type", "boolean")
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) BigInt(opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("type", "bigint")
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Null(opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("type", "null")
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Unknown(opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Any(opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Literal(val rt.Value, opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	switch val.(type) {
	case string:
		o.Put("type", "string")
	case float64:
		o.Put("type", "number")
	case bool:
		o.Put("type", "boolean")
	case *rt.BigInt:
		o.Put("type", "bigint")
	}
	o.Put("const", val)
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Enum(vals rt.Value, opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	if rt.IsArray(vals) {
		o.Put("enum", toArray(vals))
	} else {
		keys := rt.ObjectKeysAny(vals)
		elems := make([]rt.Value, len(keys))
		for i, k := range keys {
			elems[i] = rt.GetProp(vals, k)
		}
		o.Put("enum", rt.FromSlice(elems))
	}
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Optional(schema rt.Value) *rt.Object {
	o := cloneObject(schema)
	o.DefineHidden(optionalMarker, true) // non-enumerable, as in typebox
	return o
}

func (b *TypeBuilder) Readonly(schema rt.Value) *rt.Object {
	return cloneObject(schema)
}

func (b *TypeBuilder) Unsafe(schema rt.Value) *rt.Object {
	return cloneObject(schema)
}

func (b *TypeBuilder) Array(items rt.Value, opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("type", "array")
	o.Put("items", items)
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Tuple(items rt.Value, opts ...rt.Value) *rt.Object {
	arr := toArray(items)
	o := rt.NewObject()
	o.Put("type", "array")
	o.Put("prefixItems", arr)
	o.Put("minItems", float64(len(arr.Items)))
	o.Put("maxItems", float64(len(arr.Items)))
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Union(schemas rt.Value, opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("anyOf", toArray(schemas))
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Intersect(schemas rt.Value, opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("allOf", toArray(schemas))
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Object(props rt.Value, opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("type", "object")
	cleanProps := rt.NewObject()
	var required []string
	if props != nil && props != rt.Undefined && props != rt.Null {
		for _, k := range rt.ObjectKeysAny(props) {
			propSchema := rt.GetProp(props, k)
			if propSchema == rt.Undefined {
				continue
			}
			isOpt := rt.Truthy(rt.GetProp(propSchema, optionalMarker))
			cleanProps.Put(k, propSchema)
			if !isOpt {
				required = append(required, k)
			}
		}
	}
	// typebox 1.x: { type, required?, properties }
	if len(required) > 0 {
		o.Put("required", rt.FromSlice(required))
	}
	o.Put("properties", cleanProps)
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Record(keySchema rt.Value, valueSchema rt.Value, opts ...rt.Value) *rt.Object {
	// Literal keys (a literal, or a union of them) are required properties.
	if keys, ok := literalKeys(keySchema); ok {
		o := rt.NewObject()
		o.Put("type", "object")
		req := make([]rt.Value, len(keys))
		props := rt.NewObject()
		for i, k := range keys {
			req[i] = k
			props.Put(k, valueSchema)
		}
		o.Put("required", rt.FromSlice(req))
		o.Put("properties", props)
		copyOptions(o, opts...)
		return o
	}
	pattern := "^.*$"
	if keySchema != nil && keySchema != rt.Undefined && keySchema != rt.Null {
		if pat := rt.GetProp(keySchema, "pattern"); pat != nil && pat != rt.Undefined && pat != rt.Null {
			pattern = rt.ToString(pat)
		} else if typ := rt.GetProp(keySchema, "type"); rt.ToString(typ) == "number" || rt.ToString(typ) == "integer" {
			pattern = "^(0|[1-9][0-9]*)$"
		}
	}
	o := rt.NewObject()
	o.Put("type", "object")
	pp := rt.NewObject()
	pp.Put(pattern, valueSchema)
	o.Put("patternProperties", pp)
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) Ref(id string, opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("$ref", id)
	copyOptions(o, opts...)
	return o
}

// Cyclic(defs, target) is {$defs, $ref: target}, each definition carrying
// its name as $id, so Type.Ref(name) inside resolves to it.
func (b *TypeBuilder) Cyclic(defs rt.Value, target string, opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	d := rt.NewObject()
	for _, k := range rt.ObjectKeysAny(defs) {
		def := cloneObject(rt.GetProp(defs, k))
		def.Put("$id", k)
		d.Put(k, def)
	}
	o.Put("$defs", d)
	o.Put("$ref", target)
	copyOptions(o, opts...)
	return o
}

// literalKeys is the keys a Record key schema names when it is a string
// literal or a union of them.
func literalKeys(s rt.Value) ([]string, bool) {
	if s == nil || s == rt.Undefined || s == rt.Null {
		return nil, false
	}
	if c := rt.GetProp(s, "const"); c != nil && c != rt.Undefined {
		if str, ok := c.(string); ok {
			return []string{str}, true
		}
		return nil, false
	}
	if any := rt.GetProp(s, "anyOf"); rt.IsArray(any) {
		var out []string
		for _, br := range toArray(any).Items {
			ks, ok := literalKeys(br)
			if !ok {
				return nil, false
			}
			out = append(out, ks...)
		}
		return out, len(out) > 0
	}
	return nil, false
}

// GetField supports dynamic property access on *TypeBuilder.
func (b *TypeBuilder) Undefined(opts ...rt.Value) *rt.Object { return typed("undefined", opts) }
func (b *TypeBuilder) Symbol(opts ...rt.Value) *rt.Object    { return typed("symbol", opts) }
func (b *TypeBuilder) Void(opts ...rt.Value) *rt.Object      { return typed("void", opts) }

// Never is {not: {}}: no value matches.
func (b *TypeBuilder) Never(opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("not", rt.NewObject())
	copyOptions(o, opts...)
	return o
}

// Function is {type: "function", parameters, returnType}.
func (b *TypeBuilder) Function(params, ret rt.Value, opts ...rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("type", "function")
	o.Put("parameters", toArray(params))
	o.Put("returnType", ret)
	copyOptions(o, opts...)
	return o
}

// Refine is the schema itself: refinements run only in TypeBox's own
// validator (they are not part of the JSON schema).
func (b *TypeBuilder) Refine(schema rt.Value, _ ...rt.Value) *rt.Object { return cloneObject(schema) }

// Codec(T).Decode(fn).Encode(fn) is T: the transforms are not part of the
// JSON schema.
func (b *TypeBuilder) Codec(schema rt.Value) *rt.Object {
	var encode rt.Value = func(_ ...rt.Value) rt.Value { return cloneObject(schema) }
	var decode rt.Value = func(_ ...rt.Value) rt.Value { return rt.NewObject("Encode", encode) }
	return rt.NewObject("Decode", decode)
}

// TemplateLiteral("id-${number}") is a string with the pattern TypeBox
// derives: the literal text as written, each ${kind} as that kind's
// pattern.
func (b *TypeBuilder) TemplateLiteral(tmpl rt.Value, opts ...rt.Value) *rt.Object {
	kinds := map[string]string{
		"string":  ".*",
		"number":  "-?(?:0|[1-9][0-9]*)(?:\\.[0-9]+)?",
		"integer": "-?(?:0|[1-9][0-9]*)",
		"bigint":  "-?(?:0|[1-9][0-9]*)n",
		"boolean": "(false|true)",
	}
	src := rt.ToString(tmpl)
	var pat strings.Builder
	pat.WriteString("^")
	for {
		i := strings.Index(src, "${")
		if i < 0 {
			break
		}
		j := strings.Index(src[i:], "}")
		if j < 0 {
			break
		}
		pat.WriteString(src[:i])
		if k, ok := kinds[src[i+2:i+j]]; ok {
			pat.WriteString(k)
		} else {
			pat.WriteString(src[i : i+j+1])
		}
		src = src[i+j+1:]
	}
	pat.WriteString(src)
	pat.WriteString("$")
	o := rt.NewObject()
	o.Put("type", "string")
	o.Put("pattern", pat.String())
	copyOptions(o, opts...)
	return o
}

func typed(t string, opts []rt.Value) *rt.Object {
	o := rt.NewObject()
	o.Put("type", t)
	copyOptions(o, opts...)
	return o
}

func (b *TypeBuilder) GetField(name string) (rt.Value, bool) {
	switch name {
	case "Undefined":
		return b.Undefined, true
	case "Symbol":
		return b.Symbol, true
	case "Void":
		return b.Void, true
	case "Never":
		return b.Never, true
	case "Function":
		return b.Function, true
	case "Refine":
		return b.Refine, true
	case "Codec":
		return b.Codec, true
	case "TemplateLiteral":
		return b.TemplateLiteral, true
	case "String":
		return b.String, true
	case "Number":
		return b.Number, true
	case "Integer":
		return b.Integer, true
	case "Boolean":
		return b.Boolean, true
	case "BigInt":
		return b.BigInt, true
	case "Null":
		return b.Null, true
	case "Unknown":
		return b.Unknown, true
	case "Any":
		return b.Any, true
	case "Literal":
		return b.Literal, true
	case "Enum":
		return b.Enum, true
	case "Optional":
		return b.Optional, true
	case "Readonly":
		return b.Readonly, true
	case "Unsafe":
		return b.Unsafe, true
	case "Array":
		return b.Array, true
	case "Tuple":
		return b.Tuple, true
	case "Union":
		return b.Union, true
	case "Intersect":
		return b.Intersect, true
	case "Object":
		return b.Object, true
	case "Record":
		return b.Record, true
	case "Ref":
		return b.Ref, true
	case "Cyclic":
		return b.Cyclic, true
	}
	return nil, false
}

// SetField satisfies rt.Fields.
func (b *TypeBuilder) SetField(string, rt.Value) bool { return false }

// HasMethod satisfies rt.Methods.
func (b *TypeBuilder) HasMethod(name string) bool {
	if typeBuilderMethods[name] {
		return true
	}
	_, ok := b.GetField(name)
	return ok
}

// typeBuilderMethods are the builders CallMethod implements.
var typeBuilderMethods = map[string]bool{"Any": true, "Array": true, "BigInt": true, "Boolean": true, "Codec": true, "Cyclic": true, "Enum": true, "Function": true, "Integer": true, "Intersect": true, "Literal": true, "Never": true, "Null": true, "Number": true, "Object": true, "Optional": true, "Readonly": true, "Record": true, "Ref": true, "Refine": true, "String": true, "Symbol": true, "TemplateLiteral": true, "Tuple": true, "Undefined": true, "Union": true, "Unknown": true, "Unsafe": true, "Void": true}

// CallMethod supports dynamic method calls on *TypeBuilder.
func (b *TypeBuilder) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	arg := func(i int) rt.Value {
		if i < len(args) {
			return args[i]
		}
		return rt.Undefined
	}
	rest := func(i int) []rt.Value {
		if i < len(args) {
			return args[i:]
		}
		return nil
	}
	switch name {
	case "Undefined":
		return b.Undefined(args...), true
	case "Symbol":
		return b.Symbol(args...), true
	case "Void":
		return b.Void(args...), true
	case "Never":
		return b.Never(args...), true
	case "Function":
		return b.Function(arg(0), arg(1), rest(2)...), true
	case "Refine":
		return b.Refine(arg(0), rest(1)...), true
	case "Codec":
		return b.Codec(arg(0)), true
	case "TemplateLiteral":
		return b.TemplateLiteral(arg(0), rest(1)...), true
	case "String":
		return b.String(args...), true
	case "Number":
		return b.Number(args...), true
	case "Integer":
		return b.Integer(args...), true
	case "Boolean":
		return b.Boolean(args...), true
	case "BigInt":
		return b.BigInt(args...), true
	case "Null":
		return b.Null(args...), true
	case "Unknown":
		return b.Unknown(args...), true
	case "Any":
		return b.Any(args...), true
	case "Literal":
		return b.Literal(arg(0), rest(1)...), true
	case "Enum":
		return b.Enum(arg(0), rest(1)...), true
	case "Optional":
		return b.Optional(arg(0)), true
	case "Readonly":
		return b.Readonly(arg(0)), true
	case "Unsafe":
		return b.Unsafe(arg(0)), true
	case "Array":
		return b.Array(arg(0), rest(1)...), true
	case "Tuple":
		return b.Tuple(arg(0), rest(1)...), true
	case "Union":
		return b.Union(arg(0), rest(1)...), true
	case "Intersect":
		return b.Intersect(arg(0), rest(1)...), true
	case "Object":
		return b.Object(arg(0), rest(1)...), true
	case "Record":
		return b.Record(arg(0), arg(1), rest(2)...), true
	case "Ref":
		return b.Ref(rt.ToString(arg(0)), rest(1)...), true
	case "Cyclic":
		return b.Cyclic(arg(0), rt.ToString(arg(1)), rest(2)...), true
	}
	return nil, false
}
