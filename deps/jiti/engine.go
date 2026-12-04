package jiti

import (
	"net/url"
	"path/filepath"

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
