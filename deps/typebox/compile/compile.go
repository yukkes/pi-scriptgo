// Package compile binds `typebox/compile` to PiG's pure-Go internal/typebox validator.
package compile

import (
	"pi-scriptgo/deps/jsconv"
	pigtb "pi-scriptgo/deps/pig/typebox"
	"scriptgo/rt"
)

// Validator implements the compiled TypeBox validator returned by `Compile(schema)`.
type Validator struct {
	schema any
}

// Compile implements `typebox/compile`'s `Compile(schema)`.
func Compile(schema rt.Value, _ ...rt.Value) *Validator {
	return &Validator{schema: jsconv.FromRT(schema)}
}

// Check implements `validator.Check(value)`.
func (v *Validator) Check(value rt.Value) bool {
	if v == nil {
		return false
	}
	return pigtb.Check(v.schema, jsconv.FromRTValue(value))
}

// Errors implements `validator.Errors(value)`.
func (v *Validator) Errors(value rt.Value) *rt.Array[rt.Value] {
	if v == nil {
		return rt.NewArray[rt.Value]()
	}
	errs := pigtb.Errors(v.schema, jsconv.FromRTValue(value))
	elems := make([]rt.Value, len(errs))
	for i, e := range errs {
		obj := rt.NewObject()
		obj.Put("keyword", e.Keyword)
		obj.Put("schemaPath", e.SchemaPath)
		obj.Put("instancePath", e.InstancePath)
		obj.Put("message", e.Message)
		obj.Put("params", jsconv.ToRT(e.ParamsObject()))
		elems[i] = obj
	}
	return rt.FromSlice(elems)
}

// Clean implements `validator.Clean(value)`.
func (v *Validator) Clean(value rt.Value) rt.Value {
	if v == nil {
		return value
	}
	return jsconv.ToRT(pigtb.Clean(v.schema, jsconv.FromRT(value)))
}

// Default implements `validator.Default(value)`.
func (v *Validator) Default(value rt.Value) rt.Value {
	if v == nil {
		return value
	}
	return jsconv.ToRT(pigtb.Default(v.schema, jsconv.FromRT(value)))
}

// GetField supports dynamic property access on *Validator.
func (v *Validator) GetField(name string) (rt.Value, bool) {
	switch name {
	case "Check":
		return func(val rt.Value) rt.Value { return v.Check(val) }, true
	case "Errors":
		return func(val rt.Value) rt.Value { return v.Errors(val) }, true
	case "Clean":
		return func(val rt.Value) rt.Value { return v.Clean(val) }, true
	case "Default":
		return func(val rt.Value) rt.Value { return v.Default(val) }, true
	}
	return nil, false
}

// SetField satisfies rt.Fields.
func (v *Validator) SetField(string, rt.Value) bool { return false }

// HasMethod satisfies rt.Methods.
func (v *Validator) HasMethod(name string) bool {
	return name == "Check" || name == "Errors" || name == "Clean" || name == "Default"
}

// CallMethod supports dynamic method calls on *Validator.
func (v *Validator) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	var arg rt.Value = rt.Undefined
	if len(args) > 0 {
		arg = args[0]
	}
	switch name {
	case "Check":
		return v.Check(arg), true
	case "Errors":
		return v.Errors(arg), true
	case "Clean":
		return v.Clean(arg), true
	case "Default":
		return v.Default(arg), true
	}
	return nil, false
}

// Check is typebox/value's Check(schema, value).
func Check(schema, value rt.Value) bool {
	return pigtb.Check(jsconv.FromRTValue(schema), jsconv.FromRTValue(value))
}

// ValueModule is typebox/value's Value namespace.
type ValueModule struct{}

// Value is typebox/value's Value.
var Value = &ValueModule{}

func (*ValueModule) Check(schema, value rt.Value) bool { return Check(schema, value) }

// Equal is Value.Equal: arrays element by element, objects by their own
// property names (an array's length included, so {} is not []), anything
// else by ===.
func (*ValueModule) Equal(a, b rt.Value) bool { return deepEqual(a, b) }

func deepEqual(a, b rt.Value) bool {
	if rt.IsArray(a) {
		if !rt.IsArray(b) {
			return false
		}
		n := int(rt.ToNumber(rt.GetProp(a, "length")))
		if n != int(rt.ToNumber(rt.GetProp(b, "length"))) {
			return false
		}
		for i := 0; i < n; i++ {
			if !deepEqual(rt.GetIndex(a, float64(i)), rt.GetIndex(b, float64(i))) {
				return false
			}
		}
		return true
	}
	if rt.TypeOf(a) == "object" && a != rt.Null {
		if rt.TypeOf(b) != "object" || b == rt.Null || rt.IsArray(b) {
			return false
		}
		ka, kb := rt.ObjectKeysAny(a), rt.ObjectKeysAny(b)
		if len(ka) != len(kb) {
			return false
		}
		for _, k := range ka {
			if !deepEqual(rt.GetProp(a, k), rt.GetProp(b, k)) {
				return false
			}
		}
		return true
	}
	return rt.StrictEquals(a, b)
}

func (m *ValueModule) GetField(name string) (rt.Value, bool) {
	switch name {
	case "Check":
		return m.Check, true
	case "Equal":
		return m.Equal, true
	}
	return nil, false
}
func (m *ValueModule) SetField(string, rt.Value) bool { return false }
func (m *ValueModule) HasMethod(name string) bool     { _, ok := m.GetField(name); return ok }
func (m *ValueModule) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	arg := func(i int) rt.Value {
		if i < len(args) {
			return args[i]
		}
		return rt.Undefined
	}
	switch name {
	case "Check":
		return m.Check(arg(0), arg(1)), true
	case "Equal":
		return m.Equal(arg(0), arg(1)), true
	}
	return nil, false
}
