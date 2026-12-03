package jiti_test

import (
	"os"
	"path/filepath"
	"testing"

	"pi-scriptgo/deps/jiti"
	"pi-scriptgo/deps/typebox"
	"scriptgo/rt"
	_ "scriptgo/rt/node/buffer"
	_ "scriptgo/rt/node/crypto"
)

// A TypeScript extension importing a virtual module and calling into it,
// with async handlers awaiting program promises.
func TestGojaVirtualModules(t *testing.T) {
	ext := filepath.Join(t.TempDir(), "ext.ts")
	src := `import { Type } from "typebox";
interface Opts { n: number }
export default function (pi: any) {
	const schema = Type.Object({ path: Type.String() });
	pi.registerTool({ name: "t", parameters: schema, async execute(args: Opts) { const v = await pi.later(args.n); (globalThis as any).shared = v; globalThis.setTimeout(() => {}, 0); return { action: "transform", text: "T:" + v }; } });
}
`
	if err := os.WriteFile(ext, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	var tool rt.Value
	api := rt.NewObject(
		"registerTool", func(args ...rt.Value) rt.Value { tool = args[0]; return rt.Undefined },
		"later", func(args ...rt.Value) rt.Value {
			p := rt.NewPromise[rt.Value]()
			rt.SetTimeout(func() { p.Resolve(rt.ToNumber(args[0]) * 2) }, 1)
			return p
		},
	)
	var got rt.Value
	rt.RunAsyncVoid(func() {
		loader := jiti.CreateJiti("file:///index.js", rt.NewObject("virtualModules", rt.NewObject("typebox", typebox.Module())))
		factory := rt.Await(loader.Import(ext, rt.NewObject("default", true)))
		rt.CallDynamic(factory, api)
		got = rt.AwaitValue(rt.CallMethod(tool, "execute", rt.NewObject("n", 21.0)))
	})
	rt.Drain()
	if tool == nil {
		t.Fatal("tool not registered")
	}
	if s := rt.ToString(rt.GetProp(rt.GetProp(tool, "parameters"), "type")); s != "object" {
		t.Errorf("parameters.type = %s", s)
	}
	if v := rt.GetProp(rt.GlobalThis, "shared"); v != 42.0 {
		t.Errorf("globalThis.shared = %v", rt.Inspect(v))
	}
	if s := rt.ToString(rt.GetProp(got, "text")); s != "T:42" {
		t.Errorf("execute result text = %q (%s)", s, rt.Inspect(got))
	}
}

type fakeEditor struct {
	prefix string
	text   string
}

func (f *fakeEditor) GetField(name string) (rt.Value, bool) {
	switch name {
	case "prefix":
		return f.prefix, true
	case "text":
		return f.text, true
	}
	return nil, false
}

func (f *fakeEditor) SetField(name string, v rt.Value) bool {
	switch name {
	case "prefix":
		f.prefix = rt.ToString(v)
		return true
	case "text":
		f.text = rt.ToString(v)
		return true
	}
	return false
}

func (f *fakeEditor) HasMethod(name string) bool {
	return name == "render" || name == "getText"
}

func (f *fakeEditor) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "render":
		w := int(rt.ToNumber(args[0]))
		return rt.NewArray(f.prefix + ":" + f.text + ":" + string(rune('0'+w))), true
	case "getText":
		return f.text, true
	}
	return nil, false
}

func TestGojaSubclassEventsModuleAsyncIterGlobals(t *testing.T) {
	dir := t.TempDir()
	helperPath := filepath.Join(dir, "helper.cjs")
	if err := os.WriteFile(helperPath, []byte(`module.exports = { answer: 7 };`), 0o644); err != nil {
		t.Fatal(err)
	}
	extPath := filepath.Join(dir, "ext.ts")
	src := `import { EventEmitter } from "node:events";
import { createRequire } from "node:module";
import { HostEditor } from "host-ui";

class CustomSub extends HostEditor {
	private tag = "SUB";
	render(w: number): string[] {
		return super.render(w).map((l: string) => l + "|" + this.tag + "|" + this.getText());
	}
}

class MyBus extends EventEmitter {
	ping(v: string) { this.emit("ping", v); }
}

export default function (api: any) {
	const req = createRequire(import.meta.url);
	const h = req("./helper.cjs");
	const bus = new MyBus();
	let seen = "";
	bus.on("ping", (v: string) => { seen = v; });
	bus.ping("ok:" + h.answer);

	const ed = new CustomSub("P", "hello");
	ed.text = "world";

	api.register({
		seen,
		ed,
		isInstance: ed instanceof HostEditor && ed instanceof CustomSub,
		async collect(stream: AsyncIterable<string>) {
			const out: string[] = [];
			for await (const item of stream) out.push(item);
			const buf = Buffer.from(out.join(","), "utf8");
			const b64 = buf.toString("base64");
			const ac = new AbortController();
			ac.abort();
			const rnd = new Uint8Array(8);
			crypto.getRandomValues(rnd);
			const hash = await crypto.subtle.digest("SHA-256", new TextEncoder().encode("abc"));
			return {
				items: out,
				b64,
				decoded: atob(b64),
				aborted: ac.signal.aborted,
				hashLen: new Uint8Array(hash).length,
				cloned: structuredClone({ a: 1 }).a,
			};
		},
	});
}
`
	if err := os.WriteFile(extPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	var reg rt.Value
	api := rt.NewObject("register", func(args ...rt.Value) rt.Value { reg = args[0]; return rt.Undefined })
	hostUI := rt.NewObject("HostEditor", func(args ...rt.Value) rt.Value {
		return &fakeEditor{prefix: rt.ToString(args[0]), text: rt.ToString(args[1])}
	})
	var collected rt.Value
	var rendered rt.Value
	rt.RunAsyncVoid(func() {
		loader := jiti.CreateJiti("file:///index.js", rt.NewObject("virtualModules", rt.NewObject("host-ui", hostUI)))
		factory := rt.Await(loader.Import(extPath, rt.NewObject("default", true)))
		rt.CallDynamic(factory, api)
		ed := rt.GetProp(reg, "ed")
		rendered, _ = rt.CallMethod(ed, "render", 5.0).(rt.Value), true
		stream := rt.NewAsyncGenerator(func(yield func(rt.Value)) {
			yield("a")
			yield("b")
		})
		collected = rt.AwaitValue(rt.CallMethod(reg, "collect", stream))
	})
	rt.Drain()
	if got := rt.ToString(rt.GetProp(reg, "seen")); got != "ok:7" {
		t.Errorf("seen = %q, want ok:7", got)
	}
	if !rt.Truthy(rt.GetProp(reg, "isInstance")) {
		t.Errorf("isInstance = false, want true")
	}
	if got := rt.ToString(rt.GetIndex(rendered, 0.0)); got != "P:world:5|SUB|world" {
		t.Errorf("rendered[0] = %q, want P:world:5|SUB|world", got)
	}
	if got := rt.ToString(rt.GetProp(collected, "decoded")); got != "a,b" {
		t.Errorf("decoded = %q, want a,b", got)
	}
	if !rt.Truthy(rt.GetProp(collected, "aborted")) {
		t.Errorf("aborted = false")
	}
	if got := rt.ToNumber(rt.GetProp(collected, "hashLen")); got != 32 {
		t.Errorf("hashLen = %v, want 32", got)
	}
	if got := rt.ToNumber(rt.GetProp(collected, "cloned")); got != 1 {
		t.Errorf("cloned = %v, want 1", got)
	}
}

func TestGojaDynamicImportExportsWildcardsTimersIterablesNet(t *testing.T) {
	dir := t.TempDir()
	// Create a package with wildcard "exports" and local "#..." "imports".
	pkgDir := filepath.Join(dir, "node_modules", "acme-kit", "dist")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "node_modules", "acme-kit", "package.json"), []byte(`{
		"name": "acme-kit",
		"exports": {
			"./*": { "import": "./dist/*.js", "default": "./dist/*.js" }
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "math.js"), []byte(`export const double = (n) => n * 2;`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Root package.json with "#internal/*" imports map.
	if err := os.MkdirAll(filepath.Join(dir, "src", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
		"name": "ext-pkg",
		"imports": {
			"#lib/*": "./src/lib/*.ts"
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "lib", "greet.ts"), []byte(`export function greet(x: string): string { return "hi:" + x; }`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "lazy.ts"), []byte(`export const lazyVal = 99; export default "LAZY";`), 0o644); err != nil {
		t.Fatal(err)
	}

	extPath := filepath.Join(dir, "src", "ext.ts")
	src := `import { double } from "acme-kit/math";
import { greet } from "#lib/greet";
import * as net from "node:net";
import { ReadableStream as WebRS } from "node:stream/web";

class Importer {
	import(x: string) { return "method:" + x; }
}

export default function (api: any) {
	api.register({
		async run(hostSet: any, hostHeaders: any) {
			// Dynamic import + ensure non-dynamic import tokens are untouched.
			const imp = new Importer();
			const methodRes = imp.import("ok");
			const literalStr = "import('./nope')";
			const tplStr = ` + "`" + `prefix ${1 + 2} import("./nope")` + "`" + `;
			const lazy = await import("./lazy.ts");
			let rejected = false;
			try { await import("./does-not-exist.ts"); } catch { rejected = true; }

			// Timers with unref/ref/clearTimeout(obj) and primitive coercion.
			const t = setTimeout(() => {}, 60_000);
			const wasRef = t.hasRef();
			t.unref();
			const afterUnref = t.hasRef();
			const idNum = Number(t);
			clearTimeout(t);
			clearTimeout(undefined);

			// Host sync iterables.
			const setItems = [...hostSet];
			const hdrEntries: string[] = [];
			for (const [k, v] of hostHeaders) hdrEntries.push(k + "=" + v);

			// ES2024/2025 polyfills.
			const { promise, resolve } = Promise.withResolvers<number>();
			resolve(123);
			const prVal = await promise;
			const grouped = Object.groupBy(["a", "bb", "c"], (s: string) => s.length);
			const mGrouped = Map.groupBy([1, 2, 3, 4], (n: number) => n % 2);
			const unionSize = new Set([1, 2]).union(new Set([2, 3])).size;

			// Web Blob, File, FormData, ReadableStream, DOMException.
			const blob = new Blob(["hello ", "blob"], { type: "text/plain" });
			const blobText = await blob.text();
			const file = new File(["abc"], "f.txt", { type: "text/plain" });
			const fd = new FormData();
			fd.append("k", "v1");
			fd.append("k", "v2");
			const fdEntries = [...fd].map((p: any) => p[0] + ":" + p[1]).join(",");
			const rs = new WebRS({ start(c: any) { c.enqueue("chunk"); c.close(); } });
			const rd = rs.getReader();
			const chunk = new TextDecoder().decode((await rd.read()).value);
			const domErr = new DOMException("bad", "AbortError");

			// node:net IP helpers + loopback TCP echo.
			const ipChecks = [net.isIP("127.0.0.1"), net.isIP("::1"), net.isIP("bad"), net.isIPv4("10.0.0.1"), net.isIPv6("::1")];
			const echo = await new Promise<string>((res, rej) => {
				const srv = net.createServer((sock: any) => {
					sock.on("data", (d: any) => { sock.end("echo:" + d.toString()); });
				});
				srv.on("error", rej);
				srv.listen(0, "127.0.0.1", () => {
					const port = srv.address().port;
					const cli = net.createConnection(port, "127.0.0.1");
					cli.on("error", rej);
					let buf = "";
					cli.on("data", (d: any) => { buf += d.toString(); });
					cli.on("end", () => { srv.close(() => res(buf)); });
					cli.on("connect", () => { cli.end("ping"); });
				});
			});

			return {
				doubled: double(21),
				greeted: greet("world"),
				methodRes,
				literalStr,
				tplStr,
				lazyVal: lazy.lazyVal,
				lazyDef: lazy.default,
				rejected,
				wasRef,
				afterUnref,
				idPositive: idNum > 0,
				setItems: setItems.join(","),
				hdrEntries: hdrEntries.join(";"),
				prVal,
				groupedLen1: grouped["1"].length,
				mGroupedOdd: mGrouped.get(1).length,
				unionSize,
				blobText,
				fileName: file.name,
				fdEntries,
				chunk,
				domErrName: domErr.name,
				ipChecks: ipChecks.join(","),
				echo,
			};
		},
	});
}
`
	if err := os.WriteFile(extPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	var reg rt.Value
	api := rt.NewObject("register", func(args ...rt.Value) rt.Value { reg = args[0]; return rt.Undefined })
	hostSet := rt.NewSet("x", "y")
	var out rt.Value
	rt.RunAsyncVoid(func() {
		loader := jiti.CreateJiti("file:///index.js", rt.NewObject())
		factory := rt.Await(loader.Import(extPath, rt.NewObject("default", true)))
		rt.CallDynamic(factory, api)
		hdrs := rt.NewMap[string, string]()
		hdrs.Set("a", "1")
		hdrs.Set("b", "2")
		out = rt.AwaitValue(rt.CallMethod(reg, "run", hostSet, hdrs))
	})
	rt.Drain()

	check := func(k string, want any) {
		t.Helper()
		got := rt.GetProp(out, k)
		if got != want {
			t.Errorf("%s = %#v, want %#v", k, got, want)
		}
	}
	check("doubled", 42.0)
	check("greeted", "hi:world")
	check("methodRes", "method:ok")
	check("literalStr", "import('./nope')")
	check("tplStr", `prefix 3 import("./nope")`)
	check("lazyVal", 99.0)
	check("lazyDef", "LAZY")
	check("rejected", true)
	check("wasRef", true)
	check("afterUnref", false)
	check("idPositive", true)
	check("setItems", "x,y")
	check("hdrEntries", "a=1;b=2")
	check("prVal", 123.0)
	check("groupedLen1", 2.0)
	check("mGroupedOdd", 2.0)
	check("unionSize", 3.0)
	check("blobText", "hello blob")
	check("fileName", "f.txt")
	check("fdEntries", "k:v1,k:v2")
	check("chunk", "chunk")
	check("domErrName", "AbortError")
	check("ipChecks", "4,6,0,true,true")
	check("echo", "echo:ping")
}
