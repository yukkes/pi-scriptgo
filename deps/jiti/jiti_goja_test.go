//go:build goja

package jiti_test

import (
	"os"
	"path/filepath"
	"testing"

	"pi-scriptgo/deps/jiti"
	"pi-scriptgo/deps/typebox"
	"scriptgo/rt"
)

// A TypeScript extension importing a virtual module and calling into it,
// with async handlers awaiting program promises.
func TestGojaVirtualModules(t *testing.T) {
	ext := filepath.Join(t.TempDir(), "ext.ts")
	src := `import { Type } from "typebox";
interface Opts { n: number }
export default function (pi: any) {
	const schema = Type.Object({ path: Type.String() });
	pi.registerTool({ name: "t", parameters: schema, async execute(args: Opts) { const v = await pi.later(args.n); return { action: "transform", text: "T:" + v }; } });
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
	if s := rt.ToString(rt.GetProp(got, "text")); s != "T:42" {
		t.Errorf("execute result text = %q (%s)", s, rt.Inspect(got))
	}
}
