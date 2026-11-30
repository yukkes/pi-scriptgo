package jiti_test

import (
	"os"
	"path/filepath"
	"testing"

	"pi-scriptgo/deps/jiti"
	"scriptgo/rt"
)

func TestJitiExtensionLoader(t *testing.T) {
	if jiti.EngineName == "node-bridge" {
		if _, err := os.Stat("/home/yuker/.local/node/node-v24.22.3-linux-x64/bin/node"); err == nil {
			t.Setenv("PI_NODE_BIN", "/home/yuker/.local/node/node-v24.22.3-linux-x64/bin/node")
		}
	}

	extFile := filepath.Join(t.TempDir(), "sample-ext.mjs")
	extSrc := `export default function(pi) {
	pi.registerFlag("demo-flag", { type: "boolean", description: "Demo flag from extension" });
	pi.registerCommand("demo-cmd", { description: "Demo command" });
}
`
	if err := os.WriteFile(extFile, []byte(extSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	var registeredFlag string
	var registeredCmd string
	api := rt.NewObject()
	api.Put("registerFlag", func(args ...rt.Value) rt.Value {
		if len(args) > 0 {
			registeredFlag = rt.ToString(args[0])
		}
		return rt.Undefined
	})
	api.Put("registerCommand", func(args ...rt.Value) rt.Value {
		if len(args) > 0 {
			registeredCmd = rt.ToString(args[0])
		}
		return rt.Undefined
	})

	rt.RunAsyncVoid(func() {
		loader := jiti.CreateJiti("file:///index.js")
		factory := rt.Await(loader.Import(extFile, rt.NewObject("default", true)))
		rt.CallDynamic(factory, api)
	})
	rt.Drain()

	if registeredFlag != "demo-flag" || registeredCmd != "demo-cmd" {
		t.Fatalf("jiti(%s) did not register expected flag/cmd: flag=%q cmd=%q", jiti.EngineName, registeredFlag, registeredCmd)
	}
}
