package jiti

import (
	"fmt"
	"reflect"
	"strconv"
	"unsafe"

	"github.com/dop251/goja"
	"scriptgo/rt"
)

// ---- program values in JS ----------------------------------------------

func identityKey(v rt.Value) (any, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map:
		return v, true
	case reflect.Func:
		// Interface data word is the unique closure/function pointer.
		return (*[2]uintptr)(unsafe.Pointer(&v))[1], true
	}
	return nil, false
}

func (e *engine) toJS(v rt.Value) goja.Value {
	switch x := v.(type) {
	case nil, rt.UndefinedType:
		return goja.Undefined()
	case rt.NullType:
		return goja.Null()
	case bool, float64, string:
		return e.vm.ToValue(x)
	case int:
		return e.vm.ToValue(float64(x))
	case *jsObject:
		return x.o
	case *jsFunc:
		return x.o
	}
	key, keyed := identityKey(v)
	if keyed {
		if o := e.jsOf[key]; o != nil {
			return o
		}
	}
	var o *goja.Object
	switch {
	case rt.OnSettled(v, func(rt.Value, bool) {}):
		p, resolve, reject := e.vm.NewPromise()
		rt.OnSettled(v, func(res rt.Value, rejected bool) {
			if rejected {
				reject(e.toJS(res))
			} else {
				resolve(e.toJS(res))
			}
			e.flush()
		})
		o = e.vm.ToValue(p).(*goja.Object)
	case rt.IsError(v):
		o = e.errorObject(v)
	case rt.TypeOf(v) == "function":
		o = e.function(func(this goja.Value, args []rt.Value) rt.Value { return rt.CallDynamic(v, args...) }, "")
		if reflect.ValueOf(v).Kind() != reflect.Func {
			// A function object with members (a callable builder, a mock).
			o = e.functionObject(o, v)
		}
	case rt.IsArray(v):
		o = e.vm.NewDynamicArray(&rtArray{e: e, v: v})
	default:
		o = e.vm.NewDynamicObject(&rtObject{e: e, v: v})
		syncIt, asyncIt := rt.IsIterable(v), isHostAsyncIterable(v)
		switch {
		case syncIt && asyncIt:
			_ = o.SetPrototype(e.bothIterProto)
		case asyncIt:
			_ = o.SetPrototype(e.asyncIterProto)
		case syncIt:
			_ = o.SetPrototype(e.syncIterProto)
		}
	}
	if keyed {
		e.jsOf[key] = o
	}
	e.rtOf[o] = v
	return o
}

// flush runs the engine's pending jobs (promise reactions) after the
// program settled a promise the engine waits on.
func (e *engine) flush() { e.noop(goja.Undefined()) }

func (e *engine) errorObject(v rt.Value) *goja.Object {
	ctor := e.vm.Get("Error")
	if n := rt.ToString(rt.GetProp(v, "name")); n != "" {
		if c := e.vm.Get(n); c != nil && !goja.IsUndefined(c) {
			ctor = c
		}
	}
	o, err := e.vm.New(ctor, e.vm.ToValue(rt.ToString(rt.GetProp(v, "message"))))
	if err != nil {
		o = e.vm.NewObject()
	}
	for _, k := range []string{"name", "stack", "code", "cause"} {
		if x := rt.GetProp(v, k); !rt.IsNullish(x) {
			o.Set(k, e.toJS(x))
		}
	}
	return o
}

// function is a JS function calling call with the arguments as program
// values; a program exception becomes a JS one.
func (e *engine) function(call func(this goja.Value, args []rt.Value) rt.Value, name string) *goja.Object {
	native := func(c goja.FunctionCall) (ret goja.Value) {
		defer func() {
			if r := recover(); r != nil {
				if th, ok := rt.AsThrown(r); ok {
					panic(e.toJS(th.Value))
				}
				panic(r)
			}
		}()
		arr := c.Argument(2).(*goja.Object)
		n := int(arr.Get("length").ToInteger())
		args := make([]rt.Value, n)
		for i := range args {
			args[i] = e.toRT(arr.Get(fmt.Sprint(i)))
		}
		return e.toJS(call(c.Argument(0), args))
	}
	f, err := e.mkfn(goja.Undefined(), e.vm.ToValue(native), e.vm.ToValue(name))
	if err != nil {
		panic(err)
	}
	return f.(*goja.Object)
}

// functionObject is f with the members of the program function object v.
func (e *engine) functionObject(f *goja.Object, v rt.Value) *goja.Object {
	members := &rtObject{e: e, v: v}
	p := e.vm.NewProxy(f, &goja.ProxyTrapConfig{
		Get: func(target *goja.Object, key string, _ goja.Value) goja.Value {
			if members.Has(key) {
				return members.Get(key)
			}
			return target.Get(key)
		},
		Has: func(target *goja.Object, key string) bool {
			return members.Has(key) || target.Get(key) != nil
		},
		Set: func(_ *goja.Object, key string, val goja.Value, _ goja.Value) bool {
			return members.Set(key, val)
		},
	})
	return e.vm.ToValue(p).(*goja.Object)
}

// rtObject is a program object seen from JS.
type rtObject struct {
	e *engine
	v rt.Value
}

func isHostAsyncIterable(v rt.Value) bool {
	switch v.(type) {
	case *rt.AsyncGenerator[rt.Value],
		interface {
			AsyncIterator() *rt.AsyncGenerator[rt.Value]
		},
		interface {
			AsyncIterator() *rt.AsyncGenerator[string]
		},
		interface{ AsyncIteratorDyn() rt.DynIter }:
		return true
	}
	return false
}

func (o *rtObject) Get(key string) goja.Value {
	if key == "__esModule" {
		if _, ok := o.v.(*rt.Object); ok && o.e.isNamespace(o.v) {
			return o.e.vm.ToValue(true)
		}
		return nil
	}
	if b, ok := o.v.(*rt.Bytes); ok {
		switch key {
		case "buffer":
			return o.e.vm.ToValue(o.e.vm.NewArrayBuffer(b.Data))
		case "byteOffset":
			return o.e.vm.ToValue(0)
		case "byteLength", "length":
			return o.e.vm.ToValue(len(b.Data))
		}
		if i, err := strconv.Atoi(key); err == nil && i >= 0 && i < len(b.Data) {
			return o.e.vm.ToValue(int(b.Data[i]))
		}
	}
	if v := rt.GetProp(o.v, key); !rt.IsNullish(v) || rt.HasProp(o.v, key) {
		return o.e.toJS(v)
	}
	if rt.HasMethod(o.v, key) {
		// A method callable by name: called on the object.
		recv := o.v
		return o.e.function(func(_ goja.Value, args []rt.Value) rt.Value { return rt.CallMethod(recv, key, args...) }, key)
	}
	return nil
}

func (o *rtObject) Set(key string, val goja.Value) bool {
	rt.SetProp(o.v, key, o.e.toRT(val))
	return true
}

func (o *rtObject) Has(key string) bool {
	if rt.HasMethod(o.v, key) {
		return true
	}
	return rt.HasProp(o.v, key)
}

func (o *rtObject) Delete(key string) bool {
	rt.DeleteProp(o.v, key)
	return true
}

func (o *rtObject) Keys() []string { return rt.ObjectKeysAny(o.v) }

// rtArray is a program array seen from JS.
type rtArray struct {
	e *engine
	v rt.Value
}

func (a *rtArray) Len() int { return int(rt.ToNumber(rt.GetProp(a.v, "length"))) }
func (a *rtArray) Get(i int) goja.Value {
	return a.e.toJS(rt.GetIndex(a.v, float64(i)))
}
func (a *rtArray) Set(i int, val goja.Value) bool {
	rt.SetIndex(a.v, float64(i), a.e.toRT(val))
	return true
}
func (a *rtArray) SetLen(n int) bool {
	rt.SetProp(a.v, "length", float64(n))
	return true
}

// namespaces are the module namespace objects (virtual modules) handed to
// JS, which see them as ES modules.
var namespaces = map[*rt.Object]bool{}

func (e *engine) isNamespace(v rt.Value) bool {
	o, ok := v.(*rt.Object)
	return ok && namespaces[o]
}

// ---- JS values in the program --------------------------------------------

// jsFunc is a JS function in the program.
type jsFunc struct {
	e    *engine
	o    *goja.Object
	f    goja.Callable
	this goja.Value
}

func (f *jsFunc) Call(args ...rt.Value) rt.Value {
	in := make([]goja.Value, len(args))
	for i, a := range args {
		in[i] = f.e.toJS(a)
	}
	return f.e.toRT(f.e.callJS(f.f, f.this, in))
}

func (f *jsFunc) GetField(name string) (rt.Value, bool) {
	v := f.o.Get(name)
	if v == nil {
		return nil, false
	}
	return f.e.toRT(v), true
}

func (f *jsFunc) SetField(name string, v rt.Value) bool {
	f.o.Set(name, f.e.toJS(v))
	return true
}

// jsObject is a JS object that is not a plain object (a class instance) in
// the program: its members are read and its methods called in place.
type jsObject struct {
	e *engine
	o *goja.Object
}

func (o *jsObject) GetField(name string) (rt.Value, bool) {
	v := o.o.Get(name)
	if v == nil {
		return nil, false
	}
	return o.e.toRT(v), true
}

func (o *jsObject) SetField(name string, v rt.Value) bool {
	o.o.Set(name, o.e.toJS(v))
	return true
}

func (o *jsObject) HasMethod(name string) bool {
	_, ok := goja.AssertFunction(o.o.Get(name))
	return ok
}

func (o *jsObject) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	f, ok := goja.AssertFunction(o.o.Get(name))
	if !ok {
		return nil, false
	}
	in := make([]goja.Value, len(args))
	for i, a := range args {
		in[i] = o.e.toJS(a)
	}
	return o.e.toRT(o.e.callJS(f, o.o, in)), true
}

func (o *jsObject) InspectFields() (string, []string, []rt.Value) {
	name := "Object"
	if c := o.o.Get("constructor"); c != nil {
		if co, ok := c.(*goja.Object); ok {
			name = co.Get("name").String()
		}
	}
	keys := o.o.Keys()
	vals := make([]rt.Value, len(keys))
	for i, k := range keys {
		vals[i] = o.e.toRT(o.o.Get(k))
	}
	return name, keys, vals
}

func (e *engine) toRT(v goja.Value) rt.Value {
	if v == nil || goja.IsUndefined(v) {
		return rt.Undefined
	}
	if goja.IsNull(v) {
		return rt.Null
	}
	o, ok := v.(*goja.Object)
	if !ok {
		switch x := v.Export().(type) {
		case int64:
			return float64(x)
		case bool, float64, string:
			return x
		}
		return v.String()
	}
	if r, ok := e.rtOf[o]; ok {
		return r
	}
	var r rt.Value
	if f, ok := goja.AssertFunction(o); ok {
		r = &jsFunc{e: e, o: o, f: f, this: goja.Undefined()}
	} else if ab, ok := o.Export().(goja.ArrayBuffer); ok {
		return rt.BytesFromSlice(ab.Bytes(), false)
	} else if buf := o.Get("buffer"); buf != nil && !goja.IsUndefined(buf) {
		if ab, ok := buf.Export().(goja.ArrayBuffer); ok {
			raw := ab.Bytes()
			off := int(o.Get("byteOffset").ToInteger())
			length := int(o.Get("byteLength").ToInteger())
			if off >= 0 && length >= 0 && off+length <= len(raw) {
				return rt.BytesFromSlice(raw[off:off+length], false)
			}
			return rt.BytesFromSlice(raw, false)
		}
		r = &jsObject{e: e, o: o}
	} else if p, ok := o.Export().(*goja.Promise); ok {
		r = e.promise(o, p)
	} else if o.ClassName() == "Array" {
		n := int(o.Get("length").ToInteger())
		items := make([]rt.Value, n)
		arr := rt.NewArray(items...)
		e.rtOf[o] = arr
		for i := range items {
			arr.Items[i] = e.toRT(o.Get(fmt.Sprint(i)))
		}
		delete(e.rtOf, o)
		return arr
	} else if o.ClassName() == "Error" {
		err := rt.NewError(o.Get("message").String())
		if n := o.Get("name"); n != nil {
			err.Name = n.String()
		}
		if s := o.Get("stack"); s != nil && !goja.IsUndefined(s) {
			err.Stack = s.String()
		}
		r = err
	} else if proto := o.Prototype(); proto == nil || proto == e.objectProto() {
		// A plain object: copied, its methods called on it.
		obj := rt.NewObject()
		e.rtOf[o] = obj
		for _, k := range o.Keys() {
			x := o.Get(k)
			if fo, ok := x.(*goja.Object); ok {
				if f, ok := goja.AssertFunction(fo); ok && e.rtOf[fo] == nil {
					obj.Put(k, &jsFunc{e: e, o: fo, f: f, this: o})
					continue
				}
			}
			obj.Put(k, e.toRT(x))
		}
		delete(e.rtOf, o)
		return obj
	} else {
		r = &jsObject{e: e, o: o}
	}
	e.rtOf[o] = r
	return r
}

func (e *engine) objectProto() *goja.Object {
	if e.empty == nil {
		e.empty = e.vm.NewObject().Prototype()
	}
	return e.empty
}

// promise is a JS promise in the program.
func (e *engine) promise(o *goja.Object, p *goja.Promise) rt.Value {
	switch p.State() {
	case goja.PromiseStateFulfilled:
		out := rt.NewPromise[rt.Value]()
		out.Resolve(e.toRT(p.Result()))
		return out
	}
	out := rt.NewPromise[rt.Value]()
	ok := func(c goja.FunctionCall) goja.Value { out.Resolve(e.toRT(c.Argument(0))); return goja.Undefined() }
	fail := func(c goja.FunctionCall) goja.Value { out.Reject(e.toRT(c.Argument(0))); return goja.Undefined() }
	if _, err := e.then(goja.Undefined(), o, e.vm.ToValue(ok), e.vm.ToValue(fail)); err != nil {
		out.Reject(e.errorValue(err))
	}
	return out
}
