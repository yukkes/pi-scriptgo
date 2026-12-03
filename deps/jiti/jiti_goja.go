//go:build goja

package jiti

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/dop251/goja"
	"github.com/evanw/esbuild/pkg/api"
	node_process "scriptgo/rt/node/process"
	"scriptgo/rt"
)

// EngineName identifies the active jiti backend.
const EngineName = "goja"

// The goja backend runs extensions in-process on an embedded JS engine: each
// TypeScript or JavaScript file is transformed to CommonJS by esbuild and
// evaluated in one goja runtime shared by every loader. Values cross between
// the engine and the converted program through proxies (objects, arrays,
// functions, promises), so an extension calls the program's API objects and
// the program calls the extension's functions and objects in place.
//
// The program runs JS on one thread at a time (rt's execution token), so the
// runtime is never entered concurrently; a call from the engine into the
// program that comes back into the engine is a nested call.

func (j *Jiti) importModule(specifier string, wantDefault bool) *rt.Promise[rt.Value] {
	p := rt.NewPromise[rt.Value]()
	v, err := func() (v rt.Value, err error) {
		e := theEngine()
		defer func() {
			if r := recover(); r != nil {
				err = e.errorOf(r)
			}
		}()
		base := j.BaseURL
		if u, err := url.Parse(base); err == nil && u.Scheme == "file" {
			base = u.Path
		}
		var virtual rt.Value = rt.Undefined
		if !rt.IsNullish(j.Options) {
			virtual = rt.GetProp(j.Options, "virtualModules")
		}
		l := &loader{e: e, virtual: virtual, cache: map[string]*goja.Object{}}
		exports := l.require(filepath.Dir(base), specifier)
		if wantDefault {
			if o, ok := exports.(*goja.Object); ok {
				if d := o.Get("default"); d != nil && !goja.IsUndefined(d) {
					exports = d
				}
			}
		}
		return e.toRT(exports), nil
	}()
	if err != nil {
		p.Reject(err.(*rt.Thrown).Value)
	} else {
		p.Resolve(v)
	}
	return p
}

type engine struct {
	vm *goja.Runtime
	// mkfn makes a JS function (callable and constructible) from a native
	// call(this, isNew, args).
	mkfn goja.Callable
	// then attaches settle callbacks to a JS promise.
	then goja.Callable
	noop goja.Callable
	// Identity across the boundary: the JS proxy of each program object, and
	// the program value each JS object stands for.
	jsOf  map[any]*goja.Object
	rtOf  map[*goja.Object]rt.Value
	empty *goja.Object
}

var engineInst *engine

func theEngine() *engine {
	if engineInst == nil {
		engineInst = newEngine()
	}
	return engineInst
}

func newEngine() *engine {
	vm := goja.New()
	e := &engine{vm: vm, jsOf: map[any]*goja.Object{}, rtOf: map[*goja.Object]rt.Value{}}
	fn := func(src string) goja.Callable {
		v, err := vm.RunString(src)
		if err != nil {
			panic(err)
		}
		f, _ := goja.AssertFunction(v)
		return f
	}
	e.mkfn = fn(`(function(call, name){ const f = function(...args){ return call(this, new.target !== undefined, args); }; Object.defineProperty(f, "name", {value: name}); return f; })`)
	e.then = fn(`(function(p, ok, fail){ Promise.resolve(p).then(ok, fail); })`)
	e.noop = fn(`(function(){})`)
	g := vm.GlobalObject()
	g.Set("console", e.toJS(rt.ConsoleObject()))
	g.Set("process", e.toJS(node_process.Self()))
	timer := func(set func(func(), ...float64) float64) func(goja.FunctionCall) goja.Value {
		return func(c goja.FunctionCall) goja.Value {
			f, ok := goja.AssertFunction(c.Argument(0))
			if !ok {
				panic(vm.NewTypeError("callback is not a function"))
			}
			extra := append([]goja.Value(nil), c.Arguments[min(2, len(c.Arguments)):]...)
			return vm.ToValue(set(func() { e.callJS(f, goja.Undefined(), extra) }, c.Argument(1).ToFloat()))
		}
	}
	g.Set("setTimeout", timer(rt.SetTimeout))
	g.Set("setInterval", timer(rt.SetInterval))
	g.Set("setImmediate", timer(func(f func(), _ ...float64) float64 { return rt.SetImmediate(f) }))
	g.Set("clearTimeout", func(id float64) { rt.ClearTimeout(id) })
	g.Set("clearInterval", func(id float64) { rt.ClearInterval(id) })
	g.Set("clearImmediate", func(id float64) { rt.ClearImmediate(id) })
	g.Set("queueMicrotask", func(c goja.FunctionCall) goja.Value {
		f, _ := goja.AssertFunction(c.Argument(0))
		rt.QueueMicrotask(func() { e.callJS(f, goja.Undefined(), nil) })
		return goja.Undefined()
	})
	for _, name := range []string{"URL", "URLSearchParams"} {
		if m, ok := rt.BuiltinModule("url"); ok {
			g.Set(name, e.toJS(rt.GetProp(m, name)))
		}
	}
	return e
}

// callJS calls f from the program (a timer, a promise settling): any
// exception is the program's, and pending JS jobs run when it returns.
func (e *engine) callJS(f goja.Callable, this goja.Value, args []goja.Value) goja.Value {
	v, err := f(this, args...)
	if err != nil {
		rt.Throw(e.errorValue(err))
	}
	return v
}

// errorOf is what a recovered panic throws in the program.
func (e *engine) errorOf(r any) error {
	if th, ok := rt.AsThrown(r); ok {
		return th
	}
	if err, ok := r.(error); ok {
		return &rt.Thrown{Value: e.errorValue(err)}
	}
	panic(r)
}

// errorValue is the program value of a JS exception (or a Go error).
func (e *engine) errorValue(err error) rt.Value {
	if ex, ok := err.(*goja.Exception); ok {
		return e.toRT(ex.Value())
	}
	if ce, ok := err.(*goja.CompilerSyntaxError); ok {
		return rt.NewSyntaxError(ce.Error())
	}
	return rt.ErrorFromGo(err)
}

// ---- program values in JS ----------------------------------------------

func identityKey(v rt.Value) (any, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map:
		return v, true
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

func (o *rtObject) Get(key string) goja.Value {
	if key == "__esModule" {
		if _, ok := o.v.(*rt.Object); ok && o.e.isNamespace(o.v) {
			return o.e.vm.ToValue(true)
		}
		return goja.Undefined()
	}
	if v := rt.GetProp(o.v, key); !rt.IsNullish(v) || rt.HasProp(o.v, key) {
		return o.e.toJS(v)
	}
	if m, ok := o.v.(rt.Methods); ok && m.HasMethod(key) {
		// A method only callable by name: called on the object.
		recv := o.v
		return o.e.function(func(_ goja.Value, args []rt.Value) rt.Value { return rt.CallMethod(recv, key, args...) }, key)
	}
	return goja.Undefined()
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

// ---- modules -------------------------------------------------------------

type loader struct {
	e       *engine
	virtual rt.Value
	cache   map[string]*goja.Object
}

var sourceExts = []string{".ts", ".tsx", ".mts", ".cts", ".js", ".mjs", ".cjs", ".jsx", ".json"}

// require is CommonJS require(spec) from a module in dir.
func (l *loader) require(dir, spec string) goja.Value {
	if !rt.IsNullish(l.virtual) && rt.HasProp(l.virtual, spec) {
		ns := rt.GetProp(l.virtual, spec)
		if o, ok := ns.(*rt.Object); ok {
			namespaces[o] = true
		}
		return l.e.toJS(ns)
	}
	name := strings.TrimPrefix(spec, "node:")
	if name == "process" {
		return l.e.toJS(node_process.Self())
	}
	if m, ok := rt.BuiltinModule(name); ok {
		return l.e.toJS(m)
	}
	var file string
	if strings.HasPrefix(spec, "file://") {
		if u, err := url.Parse(spec); err == nil {
			spec = u.Path
		}
	}
	if filepath.IsAbs(spec) || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") || spec == "." || spec == ".." {
		p := spec
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, spec)
		}
		file = resolveFile(p)
	} else {
		file = resolvePackage(dir, spec)
	}
	if file == "" {
		panic(l.e.vm.NewGoError(fmt.Errorf("Cannot find module '%s' from '%s'", spec, dir)))
	}
	return l.load(file)
}

func resolveFile(p string) string {
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	// TypeScript sources imported with a .js extension.
	if ext := filepath.Ext(p); ext == ".js" || ext == ".mjs" || ext == ".cjs" {
		base := strings.TrimSuffix(p, ext)
		for _, x := range []string{".ts", ".tsx", ".mts", ".cts"} {
			if st, err := os.Stat(base + x); err == nil && !st.IsDir() {
				return base + x
			}
		}
	}
	for _, x := range sourceExts {
		if st, err := os.Stat(p + x); err == nil && !st.IsDir() {
			return p + x
		}
	}
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		if main := packageEntry(p, "."); main != "" {
			return main
		}
		for _, x := range sourceExts {
			if st, err := os.Stat(filepath.Join(p, "index"+x)); err == nil && !st.IsDir() {
				return filepath.Join(p, "index"+x)
			}
		}
	}
	return ""
}

// resolvePackage finds a bare specifier in the node_modules folders above dir.
func resolvePackage(dir, spec string) string {
	pkg, sub := spec, "."
	parts := strings.SplitN(spec, "/", 3)
	if strings.HasPrefix(spec, "@") && len(parts) >= 2 {
		pkg = parts[0] + "/" + parts[1]
		if len(parts) == 3 {
			sub = "./" + parts[2]
		}
	} else if i := strings.IndexByte(spec, '/'); i >= 0 {
		pkg, sub = spec[:i], "./"+spec[i+1:]
	}
	for d := dir; ; d = filepath.Dir(d) {
		root := filepath.Join(d, "node_modules", pkg)
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			if f := packageEntry(root, sub); f != "" {
				return f
			}
			if f := resolveFile(filepath.Join(root, sub)); f != "" {
				return f
			}
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

// packageEntry is the file package.json at root names for the subpath sub.
func packageEntry(root, sub string) string {
	data, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return ""
	}
	var pj struct {
		Main    string `json:"main"`
		Module  string `json:"module"`
		Exports any    `json:"exports"`
	}
	if json.Unmarshal(data, &pj) != nil {
		return ""
	}
	if pj.Exports != nil {
		target := pj.Exports
		if m, ok := target.(map[string]any); ok {
			if _, dotted := m["."]; dotted || sub != "." {
				target = m[sub]
			}
		} else if sub != "." {
			target = nil
		}
		if f := exportTarget(target); f != "" {
			return resolveFile(filepath.Join(root, f))
		}
	}
	if sub != "." {
		return ""
	}
	for _, m := range []string{pj.Module, pj.Main} {
		if m != "" {
			if f := resolveFile(filepath.Join(root, m)); f != "" {
				return f
			}
		}
	}
	return ""
}

func exportTarget(t any) string {
	switch x := t.(type) {
	case string:
		return x
	case map[string]any:
		for _, cond := range []string{"node", "import", "require", "default"} {
			if f := exportTarget(x[cond]); f != "" {
				return f
			}
		}
	case []any:
		for _, y := range x {
			if f := exportTarget(y); f != "" {
				return f
			}
		}
	}
	return ""
}

// load evaluates a module file (once per loader) and returns its exports.
func (l *loader) load(file string) goja.Value {
	if m := l.cache[file]; m != nil {
		return m.Get("exports")
	}
	src, err := os.ReadFile(file)
	if err != nil {
		panic(l.e.vm.NewGoError(err))
	}
	vm := l.e.vm
	module := vm.NewObject()
	module.Set("exports", vm.NewObject())
	l.cache[file] = module
	if filepath.Ext(file) == ".json" {
		v, err := vm.RunString("(" + string(src) + ")")
		if err != nil {
			panic(err)
		}
		module.Set("exports", v)
		return v
	}
	code := transform(file, string(src))
	fn, err := vm.RunScript(file, "(function(exports, require, module, __filename, __dirname){"+code+"\n})")
	if err != nil {
		panic(err)
	}
	f, _ := goja.AssertFunction(fn)
	dir := filepath.Dir(file)
	req := func(c goja.FunctionCall) goja.Value { return l.require(dir, c.Argument(0).String()) }
	if _, err := f(goja.Undefined(), module.Get("exports"), vm.ToValue(req), module, vm.ToValue(file), vm.ToValue(dir)); err != nil {
		panic(err)
	}
	return module.Get("exports")
}

// transform is a module's source as CommonJS goja runs.
func transform(file, src string) string {
	loader := api.LoaderJS
	switch filepath.Ext(file) {
	case ".ts", ".mts", ".cts":
		loader = api.LoaderTS
	case ".tsx":
		loader = api.LoaderTSX
	case ".jsx":
		loader = api.LoaderJSX
	}
	fileURL := (&url.URL{Scheme: "file", Path: file}).String()
	r := api.Transform(src, api.TransformOptions{
		Loader:     loader,
		Format:     api.FormatCommonJS,
		Target:     api.ES2020,
		Sourcefile: file,
		Define: map[string]string{
			"import.meta.url":      jsonString(fileURL),
			"import.meta.filename": jsonString(file),
			"import.meta.dirname":  jsonString(filepath.Dir(file)),
		},
	})
	if len(r.Errors) > 0 {
		msgs := api.FormatMessages(r.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage})
		rt.Throw(rt.NewSyntaxError(strings.Join(msgs, "\n")))
	}
	return string(r.Code)
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
