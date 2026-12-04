package jiti

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"unsafe"

	"github.com/dop251/goja"
	"scriptgo/rt"
	node_fetch "scriptgo/rt/node/fetch"
	_ "scriptgo/rt/node/net"
	node_process "scriptgo/rt/node/process"
	_ "scriptgo/rt/node/util"
)

// The goja backend runs extensions in-process on an embedded JS engine: each
// TypeScript or JavaScript file is transformed to CommonJS by the built-in
// lightweight TypeScript stripper (transpile.go) and evaluated in one goja
// runtime shared by every loader. Values cross between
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
		tryNative := true
		if !rt.IsNullish(j.Options) {
			virtual = rt.GetProp(j.Options, "virtualModules")
			if tn := rt.GetProp(j.Options, "tryNative"); tn == false {
				tryNative = false
			}
		}
		l := &loader{e: e, virtual: virtual, tryNative: tryNative, cache: map[string]*goja.Object{}}
		exports := l.require(filepath.Dir(base), specifier, false)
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
	// makeDynImport creates a per-module __pi_import(spec) wrapper around require.
	makeDynImport goja.Callable
	// Identity across the boundary: the JS proxy of each program object, and
	// the program value each JS object stands for.
	jsOf  map[any]*goja.Object
	rtOf  map[*goja.Object]rt.Value
	empty *goja.Object
	// global is globalThis as modules see it: the engine's built-ins, and
	// the program's globalThis for every other name (shared state).
	global *goja.Object
	// Prototypes providing [Symbol.iterator] / [Symbol.asyncIterator] on host objects.
	syncIterProto  *goja.Object
	asyncIterProto *goja.Object
	bothIterProto  *goja.Object
	// eventsMod is the cached pure-JS node:events module object.
	eventsMod *goja.Object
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
	e.mkfn = fn(`(function(){
		const HOST = Symbol("host");
		const hasOwn = Object.prototype.hasOwnProperty;
		const hostProto = new Proxy(Object.prototype, {
			get(t, k, r) {
				const h = r && r[HOST];
				if (h !== undefined && typeof k === "string" && k in h) return h[k];
				return Reflect.get(t, k, r);
			}
		});
		const wrapSub = (host, targetProto, baseProto) => {
			const own = Object.create(targetProto);
			return new Proxy(own, {
				get(t, k, r) {
					if (k === HOST) return host;
					if (hasOwn.call(t, k)) return t[k];
					for (let p = Object.getPrototypeOf(t); p && p !== baseProto && p !== Object.prototype; p = Object.getPrototypeOf(p)) {
						if (hasOwn.call(p, k)) {
							const d = Object.getOwnPropertyDescriptor(p, k);
							return d && d.get ? d.get.call(r) : p[k];
						}
					}
					if (typeof k === "string" && k in host) return host[k];
					return Reflect.get(t, k, r);
				},
				set(t, k, v) {
					if (hasOwn.call(t, k)) { t[k] = v; return true; }
					if (typeof k === "string" && k in host) { host[k] = v; return true; }
					t[k] = v;
					return true;
				},
				has(t, k) {
					return Reflect.has(t, k) || (typeof k === "string" && k in host);
				},
				ownKeys(t) {
					const keys = Reflect.ownKeys(t);
					for (const k of Object.keys(host)) if (!keys.includes(k)) keys.push(k);
					return keys;
				},
				getOwnPropertyDescriptor(t, k) {
					if (hasOwn.call(t, k)) return Reflect.getOwnPropertyDescriptor(t, k);
					if (typeof k === "string" && k in host) return { enumerable: true, configurable: true, writable: true, value: host[k] };
				}
			});
		};
		return function(call, name) {
			const f = function(...args) {
				const res = call(this, new.target !== undefined, args);
				if (new.target && new.target !== f && res && (typeof res === "object" || typeof res === "function")) {
					return wrapSub(res, new.target.prototype, f.prototype);
				}
				return res;
			};
			Object.setPrototypeOf(f.prototype, hostProto);
			Object.defineProperty(f, "name", { value: name });
			return f;
		};
	})()`)
	e.then = fn(`(function(p, ok, fail){ Promise.resolve(p).then(ok, fail); })`)
	e.noop = fn(`(function(){})`)
	e.makeDynImport = fn(`(function(req){
		return function(spec){
			return Promise.resolve().then(function(){
				const m = req(String(spec));
				if (m && typeof m === "object" && m.__esModule) return m;
				const ns = Object.create(null);
				if (m && (typeof m === "object" || typeof m === "function")) {
					for (const k in m) ns[k] = m[k];
				}
				ns.default = m;
				return ns;
			});
		};
	})`)
	g := vm.GlobalObject()
	_, _ = vm.RunString(`
		var __pi_importDefault = function(m) {
			if (m && (typeof m === "object" || typeof m === "function")) {
				if (m.__esModule) return m.default;
				if ("default" in m) return m.default;
			}
			return m;
		};
		var __pi_exportStar = function(from, to) {
			if (!from || (typeof from !== "object" && typeof from !== "function")) return;
			for (var k in from) {
				if (k !== "default" && k !== "__esModule" && !Object.prototype.hasOwnProperty.call(to, k)) {
					(function(key) {
						Object.defineProperty(to, key, { enumerable: true, configurable: true, get: function() { return from[key]; } });
					})(k);
				}
			}
		};
		if (typeof Symbol !== "undefined" && !Symbol.asyncIterator) {
			Object.defineProperty(Symbol, "asyncIterator", { value: Symbol.for("Symbol.asyncIterator") });
		}
		var __pi_asyncIter = function(x) {
			if (x == null) throw new TypeError("Object is not async iterable");
			var asyncSym = typeof Symbol !== "undefined" && (Symbol.asyncIterator || Symbol.for("Symbol.asyncIterator"));
			if (asyncSym && typeof x[asyncSym] === "function") return x[asyncSym]();
			if (typeof Symbol !== "undefined" && typeof x[Symbol.iterator] === "function") {
				var it = x[Symbol.iterator]();
				return {
					next: function(v) { return Promise.resolve(it.next(v)); },
					return: function(v) { return it.return ? Promise.resolve(it.return(v)) : Promise.resolve({ done: true, value: v }); },
					throw: function(e) { return it.throw ? Promise.resolve(it.throw(e)) : Promise.reject(e); }
				};
			}
			throw new TypeError("Object is not async iterable");
		};
		function __PiAwait(v) { this.v = v; }
		function __PiYield(v) { this.v = v; }
		function __PiYieldStar(v) { this.v = v; }
		var __pi_await = function(v) { return new __PiAwait(v); };
		var __pi_yield = function(v) { return new __PiYield(v); };
		var __pi_yieldStar = function(v) { return new __PiYieldStar(v); };
		var __pi_asyncGen = function(genFn, self) {
			var g = genFn.call(self);
			var asyncSym = typeof Symbol !== "undefined" && (Symbol.asyncIterator || Symbol.for("Symbol.asyncIterator"));
			var delegated = null;
			var queue = Promise.resolve();
			function step(method, arg) {
				var run = function() {
					return new Promise(function(resolve, reject) {
						function resume(m, a) {
							if (delegated) {
								var fn = m === "next" ? delegated.next : m === "throw" ? delegated.throw : delegated.return;
								if (!fn) {
									delegated = null;
									if (m === "throw" || m === "return") { resume(m, a); return; }
								}
								Promise.resolve().then(function() { return fn.call(delegated, a); }).then(function(res) {
									if (res && res.done) {
										delegated = null;
										if (m === "return") { resume("return", res.value); return; }
										resume("next", res.value);
									} else {
										resolve(res);
									}
								}, function(err) {
									delegated = null;
									resume("throw", err);
								});
								return;
							}
							var res;
							try { res = g[m](a); } catch (e) { reject(e); return; }
							if (res.done) {
								Promise.resolve(res.value).then(function(v) { resolve({ value: v, done: true }); }, reject);
								return;
							}
							var val = res.value;
							if (val instanceof __PiAwait) {
								Promise.resolve(val.v).then(function(v) { resume("next", v); }, function(err) { resume("throw", err); });
								return;
							}
							if (val instanceof __PiYield) {
								Promise.resolve(val.v).then(function(v) { resolve({ value: v, done: false }); }, function(err) { resume("throw", err); });
								return;
							}
							if (val instanceof __PiYieldStar) {
								try { delegated = __pi_asyncIter(val.v); } catch (e) { resume("throw", e); return; }
								resume("next", undefined);
								return;
							}
							resolve({ value: val, done: false });
						}
						resume(method, arg);
					});
				};
				var p = queue.then(run, run);
				queue = p.then(function() {}, function() {});
				return p;
			}
			var ag = {
				next: function(v) { return step("next", v); },
				throw: function(e) { return step("throw", e); },
				return: function(v) { return step("return", v); }
			};
			if (asyncSym) ag[asyncSym] = function() { return ag; };
			return ag;
		};
	`)
	g.Set("console", e.toJS(rt.ConsoleObject()))
	g.Set("process", e.toJS(node_process.Self()))
	mkTimeout := fn(`(function(id, unrefFn, refFn){
		let refed = true;
		const t = {
			_id: id,
			unref() { if (refed) { refed = false; unrefFn(id); } return this; },
			ref() { if (!refed) { refed = true; refFn(id); } return this; },
			hasRef() { return refed; },
			refresh() { return this; },
			valueOf() { return id; },
			[Symbol.toPrimitive]() { return id; },
		};
		return t;
	})`)
	unrefJS := vm.ToValue(func(id float64) { rt.UnrefTimer(id) })
	refJS := vm.ToValue(func(id float64) { rt.RefTimer(id) })
	timer := func(set func(func(), ...float64) float64) func(goja.FunctionCall) goja.Value {
		return func(c goja.FunctionCall) goja.Value {
			f, ok := goja.AssertFunction(c.Argument(0))
			if !ok {
				panic(vm.NewTypeError("callback is not a function"))
			}
			extra := append([]goja.Value(nil), c.Arguments[min(2, len(c.Arguments)):]...)
			id := set(func() { e.callJS(f, goja.Undefined(), extra) }, c.Argument(1).ToFloat())
			t, err := mkTimeout(goja.Undefined(), vm.ToValue(id), unrefJS, refJS)
			if err != nil {
				return vm.ToValue(id)
			}
			return t
		}
	}
	clearTimer := func(clr func(float64)) func(goja.FunctionCall) goja.Value {
		return func(c goja.FunctionCall) goja.Value {
			a := c.Argument(0)
			if a == nil || goja.IsUndefined(a) || goja.IsNull(a) {
				return goja.Undefined()
			}
			if o, ok := a.(*goja.Object); ok {
				if id := o.Get("_id"); id != nil && !goja.IsUndefined(id) {
					clr(id.ToFloat())
					return goja.Undefined()
				}
			}
			clr(a.ToFloat())
			return goja.Undefined()
		}
	}
	g.Set("setTimeout", timer(rt.SetTimeout))
	g.Set("setInterval", timer(rt.SetInterval))
	g.Set("setImmediate", timer(func(f func(), _ ...float64) float64 { return rt.SetImmediate(f) }))
	g.Set("clearTimeout", clearTimer(rt.ClearTimeout))
	g.Set("clearInterval", clearTimer(rt.ClearInterval))
	g.Set("clearImmediate", clearTimer(rt.ClearImmediate))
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
	if m, ok := rt.BuiltinModule("buffer"); ok {
		g.Set("Buffer", e.toJS(rt.GetProp(m, "Buffer")))
	}
	if m, ok := rt.BuiltinModule("crypto"); ok {
		g.Set("crypto", e.toJS(m))
	}
	if m, ok := rt.BuiltinModule("perf_hooks"); ok {
		g.Set("performance", e.toJS(rt.GetProp(m, "performance")))
	}
	g.Set("TextEncoder", e.toJS(rt.NewTextEncoder))
	g.Set("TextDecoder", e.toJS(rt.NewTextDecoder))
	g.Set("AbortController", e.toJS(rt.NewAbortController))
	abortSignal := e.toJS(rt.NewObject(
		"abort", rt.AbortSignalAbort,
		"timeout", rt.AbortSignalTimeout,
		"any", rt.AbortSignalAny,
	))
	g.Set("AbortSignal", abortSignal)
	g.Set("fetch", e.toJS(node_fetch.FetchAny))
	g.Set("Headers", e.toJS(node_fetch.NewHeaders))
	g.Set("Request", e.toJS(node_fetch.NewRequest))
	g.Set("Response", e.toJS(node_fetch.NewResponse))
	g.Set("ReadableStream", e.toJS(node_fetch.NewReadableStream))
	g.Set("FormData", e.toJS(node_fetch.NewFormData))
	g.Set("atob", e.toJS(rt.Atob))
	g.Set("btoa", e.toJS(rt.Btoa))
	g.Set("structuredClone", e.toJS(rt.StructuredClone[rt.Value]))
	// ES2024/2025 standard library polyfills + Web Blob / File / DOMException.
	if _, err := vm.RunString(`(function(){
		if (typeof Promise.withResolvers !== "function") {
			Promise.withResolvers = function() {
				let resolve, reject;
				const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
				return { promise, resolve, reject };
			};
		}
		if (typeof Object.groupBy !== "function") {
			Object.groupBy = function(items, cb) {
				const out = Object.create(null);
				let i = 0;
				for (const item of items) {
					const k = String(cb(item, i++));
					(out[k] || (out[k] = [])).push(item);
				}
				return out;
			};
		}
		if (typeof Map.groupBy !== "function") {
			Map.groupBy = function(items, cb) {
				const out = new Map();
				let i = 0;
				for (const item of items) {
					const k = cb(item, i++);
					let arr = out.get(k);
					if (!arr) { arr = []; out.set(k, arr); }
					arr.push(item);
				}
				return out;
			};
		}
		const sp = Set.prototype;
		if (typeof sp.union !== "function") {
			sp.union = function(other) { const r = new Set(this); for (const v of other) r.add(v); return r; };
			sp.intersection = function(other) { const r = new Set(); for (const v of this) if (other.has(v)) r.add(v); return r; };
			sp.difference = function(other) { const r = new Set(this); for (const v of other) r.delete(v); return r; };
			sp.symmetricDifference = function(other) { const r = new Set(this); for (const v of other) { if (r.has(v)) r.delete(v); else r.add(v); } return r; };
			sp.isSubsetOf = function(other) { for (const v of this) if (!other.has(v)) return false; return true; };
			sp.isSupersetOf = function(other) { for (const v of other) if (!this.has(v)) return false; return true; };
			sp.isDisjointFrom = function(other) { for (const v of this) if (other.has(v)) return false; return true; };
		}
		if (typeof globalThis.DOMException !== "function") {
			class DOMException extends Error {
				constructor(message = "", name = "Error") {
					super(String(message));
					this.name = String(name);
				}
			}
			globalThis.DOMException = DOMException;
		}
		if (typeof globalThis.Blob !== "function") {
			const toBytes = (part) => {
				if (part instanceof Blob) return part._bytes;
				if (part instanceof ArrayBuffer) return new Uint8Array(part);
				if (ArrayBuffer.isView(part)) return new Uint8Array(part.buffer, part.byteOffset, part.byteLength);
				const enc = new TextEncoder().encode(String(part));
				return new Uint8Array(enc.buffer, enc.byteOffset || 0, enc.byteLength);
			};
			class Blob {
				constructor(parts = [], options = {}) {
					const chunks = [];
					let total = 0;
					for (const p of parts) {
						const b = toBytes(p);
						chunks.push(b);
						total += b.length;
					}
					const out = new Uint8Array(total);
					let off = 0;
					for (const c of chunks) { out.set(c, off); off += c.length; }
					this._bytes = out;
					this.type = options && options.type ? String(options.type).toLowerCase() : "";
				}
				get size() { return this._bytes.length; }
				async arrayBuffer() { return this._bytes.slice().buffer; }
				async bytes() { return this._bytes.slice(); }
				async text() { return new TextDecoder().decode(this._bytes); }
				slice(start = 0, end = this._bytes.length, type = "") {
					const sub = this._bytes.slice(start, end);
					return new Blob([sub], { type });
				}
				stream() {
					const bytes = this._bytes.slice();
					return new ReadableStream({
						start(controller) { controller.enqueue(bytes); controller.close(); }
					});
				}
			}
			class File extends Blob {
				constructor(parts, name, options = {}) {
					super(parts, options);
					this.name = String(name);
					this.lastModified = options && options.lastModified !== undefined ? Number(options.lastModified) : Date.now();
				}
			}
			globalThis.Blob = Blob;
			globalThis.File = File;
		}
	})()`); err != nil {
		panic(err)
	}
	// Prototypes providing [Symbol.iterator]() and/or [Symbol.asyncIterator]() on host objects.
	makeIterProto := fn(`(function(makeSync, makeAsync){
		const proto = Object.create(Object.prototype);
		if (makeSync) proto[Symbol.iterator] = function(){ return makeSync(this); };
		if (makeAsync) {
			const sym = Symbol.asyncIterator || Symbol.for("Symbol.asyncIterator");
			proto[sym] = function(){ return makeAsync(this); };
		}
		return proto;
	})`)
	syncMaker := vm.ToValue(func(c goja.FunctionCall) goja.Value {
		o, _ := c.Argument(0).(*goja.Object)
		items := rt.IterValues(e.rtOf[o])
		idx := 0
		it := vm.NewObject()
		it.Set("next", func(goja.FunctionCall) goja.Value {
			res := vm.NewObject()
			if idx >= len(items) {
				res.Set("done", true)
				res.Set("value", goja.Undefined())
				return res
			}
			v := items[idx]
			idx++
			res.Set("done", false)
			res.Set("value", e.toJS(v))
			return res
		})
		return it
	})
	asyncMaker := vm.ToValue(func(c goja.FunctionCall) goja.Value {
		o, _ := c.Argument(0).(*goja.Object)
		v := e.rtOf[o]
		ag := rt.AsyncIterValues(v)
		it := vm.NewObject()
		it.Set("next", e.function(func(_ goja.Value, _ []rt.Value) rt.Value { return ag.Next() }, "next"))
		it.Set("return", e.function(func(_ goja.Value, _ []rt.Value) rt.Value { return ag.Close() }, "return"))
		return it
	})
	pSync, err := makeIterProto(goja.Undefined(), syncMaker, goja.Null())
	if err != nil {
		panic(err)
	}
	pAsync, err := makeIterProto(goja.Undefined(), goja.Null(), asyncMaker)
	if err != nil {
		panic(err)
	}
	pBoth, err := makeIterProto(goja.Undefined(), syncMaker, asyncMaker)
	if err != nil {
		panic(err)
	}
	e.syncIterProto = pSync.(*goja.Object)
	e.asyncIterProto = pAsync.(*goja.Object)
	e.bothIterProto = pBoth.(*goja.Object)
	e.eventsMod = e.buildEventsModule()
	e.global = e.sharedGlobal(g)
	return e
}

// buildEventsModule creates a pure-JS node:events module so `class X extends
// EventEmitter` works natively in goja.
func (e *engine) buildEventsModule() *goja.Object {
	var hostGetListeners goja.Value = goja.Undefined()
	if m, ok := rt.BuiltinModule("events"); ok {
		hostGetListeners = e.toJS(rt.GetProp(m, "getEventListeners"))
	}
	v, err := e.vm.RunString(`(function(hostGetListeners){
		class EventEmitter {
			constructor() { this._events = Object.create(null); this._maxListeners = EventEmitter.defaultMaxListeners; }
			setMaxListeners(n) { this._maxListeners = n; return this; }
			getMaxListeners() { return this._maxListeners; }
			on(ev, fn) {
				const list = this._events[ev] || (this._events[ev] = []);
				list.push(fn);
				return this;
			}
			addListener(ev, fn) { return this.on(ev, fn); }
			prependListener(ev, fn) {
				const list = this._events[ev] || (this._events[ev] = []);
				list.unshift(fn);
				return this;
			}
			once(ev, fn) {
				const wrap = (...args) => { this.off(ev, wrap); return fn.apply(this, args); };
				wrap.listener = fn;
				return this.on(ev, wrap);
			}
			prependOnceListener(ev, fn) {
				const wrap = (...args) => { this.off(ev, wrap); return fn.apply(this, args); };
				wrap.listener = fn;
				return this.prependListener(ev, wrap);
			}
			off(ev, fn) {
				const list = this._events[ev];
				if (!list) return this;
				const idx = list.findIndex((f) => f === fn || f.listener === fn);
				if (idx >= 0) list.splice(idx, 1);
				if (list.length === 0) delete this._events[ev];
				return this;
			}
			removeListener(ev, fn) { return this.off(ev, fn); }
			removeAllListeners(ev) {
				if (ev === undefined) this._events = Object.create(null);
				else delete this._events[ev];
				return this;
			}
			emit(ev, ...args) {
				const list = this._events[ev];
				if (!list || list.length === 0) {
					if (ev === "error") throw (args[0] instanceof Error ? args[0] : new Error("Unhandled error"));
					return false;
				}
				for (const fn of list.slice()) fn.apply(this, args);
				return true;
			}
			listenerCount(ev) { return (this._events[ev] || []).length; }
			listeners(ev) { return (this._events[ev] || []).map((f) => f.listener || f); }
			rawListeners(ev) { return (this._events[ev] || []).slice(); }
			eventNames() { return Object.keys(this._events); }
		}
		EventEmitter.defaultMaxListeners = 10;
		EventEmitter.EventEmitter = EventEmitter;
		EventEmitter.default = EventEmitter;
		function getEventListeners(target, name) {
			if (target && target._events) return target.listeners(name);
			if (typeof hostGetListeners === "function") return hostGetListeners(target, name);
			return [];
		}
		EventEmitter.getEventListeners = getEventListeners;
		return EventEmitter;
	})`)
	if err != nil {
		panic(err)
	}
	fn, _ := goja.AssertFunction(v)
	res, err := fn(goja.Undefined(), hostGetListeners)
	if err != nil {
		panic(err)
	}
	return res.(*goja.Object)
}

// sharedGlobal is a proxy of the engine's global object g whose names g
// does not have are the program's globalThis members.
func (e *engine) sharedGlobal(g *goja.Object) *goja.Object {
	own := func(key string) bool { return g.Get(key) != nil }
	p := e.vm.NewProxy(g, &goja.ProxyTrapConfig{
		Get: func(target *goja.Object, key string, _ goja.Value) goja.Value {
			if own(key) {
				return target.Get(key)
			}
			return e.toJS(rt.GetProp(rt.GlobalThis, key))
		},
		Has: func(target *goja.Object, key string) bool {
			return own(key) || rt.HasProp(rt.GlobalThis, key)
		},
		Set: func(target *goja.Object, key string, val goja.Value, _ goja.Value) bool {
			if own(key) {
				return target.Set(key, val) == nil
			}
			rt.SetProp(rt.GlobalThis, key, e.toRT(val))
			return true
		},
		DeleteProperty: func(target *goja.Object, key string) bool {
			if own(key) {
				return target.Delete(key) == nil
			}
			rt.DeleteProp(rt.GlobalThis, key)
			return true
		},
	})
	return e.vm.ToValue(p).(*goja.Object)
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

// ---- modules -------------------------------------------------------------

type loader struct {
	e         *engine
	virtual   rt.Value
	tryNative bool
	cache     map[string]*goja.Object
}

var sourceExts = []string{".ts", ".tsx", ".mts", ".cts", ".js", ".mjs", ".cjs", ".jsx", ".json"}

// require is CommonJS require(spec) from a module in dir.
// When nativeESM is true (a plain .js/.mjs module with tryNative enabled),
// a physical node_modules dependency under an ancestor "type":"module"
// package takes precedence over virtualModules (matching Node's jiti).
func (l *loader) require(dir, spec string, nativeESM bool) goja.Value {
	isBare := !filepath.IsAbs(spec) && !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") &&
		spec != "." && spec != ".." && !strings.HasPrefix(spec, "file://") && !strings.HasPrefix(spec, "node:")
	if nativeESM && l.tryNative && isBare {
		if f := resolveNativePackage(dir, spec); f != "" {
			return l.load(f)
		}
	}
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
	if name == "events" {
		return l.e.eventsMod
	}
	if name == "module" {
		return l.moduleBuiltin()
	}
	if name == "stream/web" {
		rs := l.e.toJS(node_fetch.NewReadableStream)
		obj := l.e.vm.NewObject()
		obj.Set("ReadableStream", rs)
		obj.Set("default", obj)
		return obj
	}
	if m, ok := rt.BuiltinModule(name); ok {
		return l.e.toJS(m)
	}
	file := l.resolve(dir, spec)
	if file == "" {
		panic(l.e.vm.NewGoError(fmt.Errorf("Cannot find module '%s' from '%s'", spec, dir)))
	}
	return l.load(file)
}

func (l *loader) resolve(dir, spec string) string {
	if strings.HasPrefix(spec, "file://") {
		if u, err := url.Parse(spec); err == nil {
			spec = u.Path
		}
	}
	if strings.HasPrefix(spec, "#") {
		return resolveImports(dir, spec)
	}
	if filepath.IsAbs(spec) || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") || spec == "." || spec == ".." {
		p := spec
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, spec)
		}
		return resolveFile(p)
	}
	return resolvePackage(dir, spec)
}

// moduleBuiltin returns the node:module builtin wired to this loader.
func (l *loader) moduleBuiltin() *goja.Object {
	vm := l.e.vm
	mod := vm.NewObject()
	createReq := func(c goja.FunctionCall) goja.Value {
		base := c.Argument(0).String()
		if strings.HasPrefix(base, "file://") {
			if u, err := url.Parse(base); err == nil {
				base = u.Path
			}
		}
		baseDir := filepath.Dir(base)
		req := vm.ToValue(func(rc goja.FunctionCall) goja.Value {
			return l.require(baseDir, rc.Argument(0).String(), false)
		}).(*goja.Object)
		req.Set("resolve", func(rc goja.FunctionCall) goja.Value {
			spec := rc.Argument(0).String()
			if f := l.resolve(baseDir, spec); f != "" {
				return vm.ToValue(f)
			}
			panic(vm.NewGoError(fmt.Errorf("Cannot find module '%s' from '%s'", spec, baseDir)))
		})
		req.Set("cache", vm.NewObject())
		return req
	}
	mod.Set("createRequire", createReq)
	mod.Set("isBuiltin", func(c goja.FunctionCall) goja.Value {
		name := strings.TrimPrefix(c.Argument(0).String(), "node:")
		if name == "process" || name == "events" || name == "module" || name == "stream/web" {
			return vm.ToValue(true)
		}
		_, ok := rt.BuiltinModule(name)
		return vm.ToValue(ok)
	})
	mod.Set("default", mod)
	return mod
}

// resolveNativePackage checks whether dir sits under a package.json with
// "type":"module" whose own node_modules provides spec.
func resolveNativePackage(dir, spec string) string {
	for d := dir; ; d = filepath.Dir(d) {
		data, err := os.ReadFile(filepath.Join(d, "package.json"))
		if err == nil {
			var pj struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &pj) == nil && pj.Type == "module" {
				pkg, sub := splitPackageSpec(spec)
				root := filepath.Join(d, "node_modules", pkg)
				if st, err := os.Stat(root); err == nil && st.IsDir() {
					if f := packageEntry(root, sub); f != "" {
						return f
					}
					if f := resolveFile(filepath.Join(root, sub)); f != "" {
						return f
					}
				}
			}
			return ""
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

func splitPackageSpec(spec string) (pkg, sub string) {
	pkg, sub = spec, "."
	parts := strings.SplitN(spec, "/", 3)
	if strings.HasPrefix(spec, "@") && len(parts) >= 2 {
		pkg = parts[0] + "/" + parts[1]
		if len(parts) == 3 {
			sub = "./" + parts[2]
		}
	} else if i := strings.IndexByte(spec, '/'); i >= 0 {
		pkg, sub = spec[:i], "./"+spec[i+1:]
	}
	return pkg, sub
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
	pkg, sub := splitPackageSpec(spec)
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
		if f := resolveSubpathTarget(pj.Exports, sub, true); f != "" {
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

// resolveImports resolves a package.json `#...` subpath import from the
// nearest ancestor package.json containing an "imports" map.
func resolveImports(dir, spec string) string {
	for d := dir; ; d = filepath.Dir(d) {
		data, err := os.ReadFile(filepath.Join(d, "package.json"))
		if err == nil {
			var pj struct {
				Imports map[string]any `json:"imports"`
			}
			if json.Unmarshal(data, &pj) == nil && len(pj.Imports) > 0 {
				if target := resolveSubpathTarget(pj.Imports, spec, false); target != "" {
					if strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") || filepath.IsAbs(target) {
						p := target
						if !filepath.IsAbs(p) {
							p = filepath.Join(d, target)
						}
						return resolveFile(p)
					}
					return resolvePackage(d, target)
				}
			}
			return ""
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

// resolveSubpathTarget resolves sub against a package.json "exports" or
// "imports" value, supporting exact matches and `*` subpath patterns.
func resolveSubpathTarget(table any, sub string, isExports bool) string {
	m, ok := table.(map[string]any)
	if !ok {
		if isExports && sub == "." {
			return exportTarget(table)
		}
		return ""
	}
	// If "exports" is a bare conditions object (no "." or "./" keys), it applies only to ".".
	if isExports {
		hasSubpathKey := false
		for k := range m {
			if k == "." || strings.HasPrefix(k, "./") {
				hasSubpathKey = true
				break
			}
		}
		if !hasSubpathKey {
			if sub == "." {
				return exportTarget(m)
			}
			return ""
		}
	}
	if exact, exists := m[sub]; exists {
		return exportTarget(exact)
	}
	// Wildcard pattern match (longest prefix, then longest suffix per Node spec).
	bestPrefix, bestSuffix := -1, -1
	var bestVal any
	var bestStar string
	for k, v := range m {
		starIdx := strings.IndexByte(k, '*')
		if starIdx < 0 {
			continue
		}
		prefix, suffix := k[:starIdx], k[starIdx+1:]
		if len(sub) < len(prefix)+len(suffix) {
			continue
		}
		if !strings.HasPrefix(sub, prefix) || !strings.HasSuffix(sub, suffix) {
			continue
		}
		if len(prefix) > bestPrefix || (len(prefix) == bestPrefix && len(suffix) > bestSuffix) {
			bestPrefix, bestSuffix = len(prefix), len(suffix)
			bestVal = v
			bestStar = sub[len(prefix) : len(sub)-len(suffix)]
		}
	}
	if bestVal == nil {
		return ""
	}
	t := exportTarget(bestVal)
	if t == "" {
		return ""
	}
	return strings.ReplaceAll(t, "*", bestStar)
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
	// Extra block lets ESM modules declare `const __dirname` / `const __filename`
	// without colliding with the CommonJS wrapper parameters.
	fn, err := vm.RunScript(file, "(function(exports, require, module, __filename, __dirname, __pi_globalThis, __pi_import){{"+code+"\n}})")
	if err != nil {
		panic(err)
	}
	f, _ := goja.AssertFunction(fn)
	dir := filepath.Dir(file)
	ext := filepath.Ext(file)
	nativeESM := ext == ".js" || ext == ".mjs"
	reqVal := vm.ToValue(func(c goja.FunctionCall) goja.Value { return l.require(dir, c.Argument(0).String(), nativeESM) })
	dynImp, err := l.e.makeDynImport(goja.Undefined(), reqVal)
	if err != nil {
		panic(err)
	}
	if _, err := f(goja.Undefined(), module.Get("exports"), reqVal, module, vm.ToValue(file), vm.ToValue(dir), l.e.global, dynImp); err != nil {
		panic(err)
	}
	return module.Get("exports")
}

// transform is a module's source as CommonJS goja runs.
func transform(file, src string) string {
	return transpile(file, src)
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
