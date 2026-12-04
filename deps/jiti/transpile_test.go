package jiti

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"scriptgo/rt"
)

func compileCheck(t *testing.T, file, src string) string {
	t.Helper()
	out := transpile(file, src)
	wrapped := "(function(exports, require, module, __filename, __dirname, __pi_globalThis, __pi_import){{" + out + "\n}})"
	if _, err := goja.Compile(file, wrapped, false); err != nil {
		t.Fatalf("goja.Compile(%s) failed: %v\n--- transpiled ---\n%s", file, err, out)
	}
	return out
}

func TestTranspileConstructs(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "types-and-interfaces",
			src: `
import type { Foo } from "foo";
import { type Bar, baz as qux } from "bar";
export interface Config<T extends Record<string, unknown>> {
	name: string;
	items?: T[];
	cb: (x: number, ...rest: string[]) => Promise<void>;
}
export type Mode = | "a" | "b" | { kind: "c"; val: number };
declare const AMBIENT: number;
export function greet(name: string): string;
export function greet(name: string | number): string {
	return String(name);
}
`,
		},
		{
			name: "generics-arrows-and-assertions",
			src: `
const id = <T,>(x: T): T => x;
const asyncId = async <T extends object>(x: T): Promise<T> => ({ ...x });
const map = new Map<string, Array<number>>();
const cmp = 1 < 2 && 3 > 2;
const cast = (map as unknown as Record<string, number>)! satisfies Record<string, number>;
const check = (a: number, b?: string): { ok: boolean; label: string } => ({
	ok: a > 0 ? true : false,
	label: b ?? "none",
});
if (cmp) !check(1).ok;
const tpl = ` + "`val=${(123 as number).toFixed(1)}`" + `;
`,
		},
		{
			name: "class-modifiers-and-param-props",
			src: `
abstract class Base<T> {
	abstract run(): T;
	protected count = 0;
}
export class Worker extends Base<string> implements Disposable {
	private readonly tag?: string;
	declare extra: number;
	override count = 1;
	constructor(public readonly name: string, private age: number = 10) {
		super();
	}
	override run(): string {
		return this.name + ":" + this.age + ":" + this.count;
	}
	[Symbol.dispose](): void {}
}
`,
		},
		{
			name: "enum-and-for-await",
			src: `
export enum Color { Red, Green = 5, Blue, Label = "blue" }
export async function collect(xs: AsyncIterable<string>): Promise<string[]> {
	const out: string[] = [];
	for await (const x of xs) out.push(x);
	outer: for await (const [k, v] of xs as any) {
		if (!k) continue outer;
		if (v === "stop") break outer;
		out.push(String(k));
	}
	return out;
}
`,
		},
		{
			name: "esm-reexports-and-import-meta",
			src: `
import def, { a, default as d2, type Skip } from "./mod.ts";
import * as ns from "./ns.ts";
export { a, d2 as renamed, type Skip };
export { x, y as z } from "./other.ts";
export * from "./star.ts";
export * as starNs from "./star2.ts";
export const { p, q: r } = { p: 1, q: 2 };
export const [u, v] = [3, 4];
export default async function main() {
	const m = await import("./dyn.ts");
	return { url: import.meta.url, dir: import.meta.dirname, file: import.meta.filename, g: globalThis, m, def, ns };
}
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compileCheck(t, tc.name+".ts", tc.src)
		})
	}
}

// TestTranspileAllPiExampleExtensions verifies that every TypeScript source
// file in Pi's bundled examples/extensions directory transpiles cleanly and
// compiles under goja with zero syntax errors.
func TestTranspileAllPiExampleExtensions(t *testing.T) {
	ver := os.Getenv("PI_VERSION")
	if ver == "" {
		ver = "1.7.0"
	}
	extDir := filepath.Join("..", "..", ".work", "pi-"+ver, "packages", "coding-agent", "examples", "extensions")
	if _, err := os.Stat(extDir); err != nil {
		t.Skip("upstream pi examples/extensions not present")
	}
	count := 0
	err := filepath.Walk(extDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".ts" && ext != ".mts" && ext != ".cts" && ext != ".js" && ext != ".mjs" {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		count++
		rel, _ := filepath.Rel(extDir, path)
		out := transpile(path, string(raw))
		wrapped := "(function(exports, require, module, __filename, __dirname, __pi_globalThis, __pi_import){{" + out + "\n}})"
		if _, cerr := goja.Compile(rel, wrapped, false); cerr != nil {
			t.Errorf("goja.Compile(%s) failed: %v", rel, cerr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count < 70 {
		t.Fatalf("expected >= 70 extension source files, got %d", count)
	}
	t.Logf("successfully transpiled and goja-compiled %d Pi extension files", count)
}

// TestTranspileRuntimeSemantics executes transpiled TypeScript modules in goja
// to verify runtime semantics of enums, constructor parameter properties,
// curried typed arrows, live ESM re-exports, and for-await cleanup on break.
func TestTranspileRuntimeSemantics(t *testing.T) {
	dir := t.TempDir()
	libPath := filepath.Join(dir, "lib.ts")
	libSrc := `
export enum Status { Init, Running = 10, Done, Label = "ok" }
export let counter = 1;
export function inc(): number { counter += 1; return counter; }
export class Person {
	constructor(public readonly name: string, private age: number = 20) {}
	describe(): string { return this.name + ":" + this.age; }
}
export default function tag(s: string): string { return "[" + s + "]"; }
`
	reexpPath := filepath.Join(dir, "reexp.ts")
	reexpSrc := `
export * from "./lib.ts";
export { default as wrap } from "./lib.ts";
`
	mainPath := filepath.Join(dir, "main.ts")
	mainSrc := `
import * as lib from "./reexp.ts";
import { Status, inc, Person, wrap } from "./reexp.ts";
const curried = (a: number) => (b: number): number => a + b;
export default async function run() {
	const before = lib.counter;
	inc();
	const after = lib.counter;
	const p = new Person("Ada", 36);
	let closed = false;
	const asyncSrc = {
		[Symbol.asyncIterator]() {
			let i = 0;
			return {
				async next() { return i < 5 ? { value: i++, done: false } : { value: undefined, done: true }; },
				async return() { closed = true; return { value: undefined, done: true }; },
			};
		},
	};
	const seen: number[] = [];
	for await (const n of asyncSrc as AsyncIterable<number>) {
		seen.push(n);
		if (n === 2) break;
	}
	return {
		enumVals: [Status.Init, Status.Running, Status.Done, Status[10], Status.Label].join(","),
		liveBinding: before + "->" + after,
		person: p.describe(),
		wrapped: wrap("hi"),
		curried: curried(10)(32),
		seen: seen.join(","),
		closed,
	};
}
`
	for p, s := range map[string]string{libPath: libSrc, reexpPath: reexpSrc, mainPath: mainSrc} {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out rt.Value
	rt.RunAsyncVoid(func() {
		loader := CreateJiti("file:///index.js")
		fn := rt.Await(loader.Import(mainPath, rt.NewObject("default", true)))
		out = rt.AwaitValue(rt.CallDynamic(fn))
	})
	rt.Drain()
	check := func(k string, want any) {
		t.Helper()
		if got := rt.GetProp(out, k); got != want {
			t.Errorf("%s = %#v, want %#v", k, got, want)
		}
	}
	check("enumVals", "0,10,11,Running,ok")
	check("liveBinding", "1->2")
	check("person", "Ada:36")
	check("wrapped", "[hi]")
	check("curried", 42.0)
	check("seen", "0,1,2")
	check("closed", true)
}

func TestTranspileAsyncGenerators(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "ag.ts")
	src := `
async function* genNums(n: number): AsyncGenerator<number> {
	for (let i = 0; i < n; i++) {
		const doubled = (await Promise.resolve(i)) * 2;
		yield doubled;
	}
}
class Pager {
	prefix: string;
	constructor(prefix: string) { this.prefix = prefix; }
	async *pages(): AsyncGenerator<string> {
		for await (const n of genNums(3)) {
			yield this.prefix + ":" + n;
		}
	}
	async *[Symbol.asyncIterator](): AsyncGenerator<string> {
		yield* this.pages();
	}
}
export default async function run() {
	const out: string[] = [];
	for await (const s of new Pager("p")) out.push(s);
	return out.join(",");
}
`
	if err := os.WriteFile(mainPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	var out rt.Value
	rt.RunAsyncVoid(func() {
		loader := CreateJiti("file:///index.js")
		fn := rt.Await(loader.Import(mainPath, rt.NewObject("default", true)))
		out = rt.AwaitValue(rt.CallDynamic(fn))
	})
	rt.Drain()
	if got := rt.ToString(out); got != "p:0,p:2,p:4" {
		t.Fatalf("async generator result = %q, want p:0,p:2,p:4", got)
	}
}
