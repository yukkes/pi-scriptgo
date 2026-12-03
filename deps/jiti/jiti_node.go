//go:build !goja

package jiti

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"pi-scriptgo/deps/jsconv"
	"scriptgo/rt"
)

// EngineName identifies the active jiti backend.
const EngineName = "node-bridge"

func findNodeBinary() (string, error) {
	if env := os.Getenv("PI_NODE_BIN"); env != "" {
		return env, nil
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("node binary not found in PATH (set PI_NODE_BIN or build with -tags goja)")
}

func (j *Jiti) importModule(specifier string, wantDefault bool) *rt.Promise[rt.Value] {
	return rt.Async(func() (rt.Value, error) {
		return loadModule(j.BaseURL, specifier, wantDefault)
	})
}

// loadModule invokes a lightweight Node.js bridge subprocess to inspect and execute
// a JS/TS extension module and return a callable ExtensionFactory or module namespace.
func loadModule(baseURL, specifier string, wantDefault bool) (rt.Value, error) {
	absPath := specifier
	if !filepath.IsAbs(absPath) {
		if p, err := filepath.Abs(specifier); err == nil {
			absPath = p
		}
	}
	if _, err := os.Stat(absPath); err != nil {
		return nil, fmt.Errorf("cannot resolve extension module %q: %w", specifier, err)
	}
	nodeBin, err := findNodeBinary()
	if err != nil {
		return nil, err
	}

	// Probe module exports via Node ESM dynamic import (Node 22.18+/24+ strips TS types natively).
	probeScript := `
		import { pathToFileURL } from "node:url";
		const target = process.argv[1];
		const mod = await import(pathToFileURL(target).href);
		const def = mod.default;
		const summary = {
			hasDefault: def !== undefined,
			defaultType: typeof def,
			keys: Object.keys(mod),
		};
		if (typeof def !== "function" && def !== undefined) {
			try { summary.defaultValue = def; } catch {}
		}
		process.stdout.write(JSON.stringify(summary));
	`
	cmd := exec.Command(nodeBin, "--input-type=module", "-e", probeScript, absPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("node extension loader failed for %s: %v (%s)", absPath, err, strings.TrimSpace(stderr.String()))
	}

	var summary struct {
		HasDefault   bool     `json:"hasDefault"`
		DefaultType  string   `json:"defaultType"`
		Keys         []string `json:"keys"`
		DefaultValue any      `json:"defaultValue"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
		return nil, fmt.Errorf("invalid probe output from node extension bridge: %w", err)
	}

	// Build a callable factory that forwards ExtensionAPI registration commands over NDJSON.
	makeFactory := func() rt.Value {
		return func(args ...rt.Value) rt.Value {
			var api rt.Value = rt.Undefined
			if len(args) > 0 {
				api = args[0]
			}
			bridgeScript := `
				import { pathToFileURL } from "node:url";
				const target = process.argv[1];
				const mod = await import(pathToFileURL(target).href);
				const factory = mod.default;
				if (typeof factory !== "function") process.exit(0);
				const actions = [];
				const proxyApi = {
					registerCommand(name, def) { actions.push({ op: "registerCommand", name, description: def?.description ?? "" }); },
					registerFlag(name, def) { actions.push({ op: "registerFlag", name, def }); },
					registerTool(def) { actions.push({ op: "registerTool", def: { name: def?.name, label: def?.label, description: def?.description, parameters: def?.parameters } }); },
					on(event) { actions.push({ op: "on", event }); },
				};
				await factory(proxyApi);
				process.stdout.write(JSON.stringify(actions));
			`
			c := exec.Command(nodeBin, "--input-type=module", "-e", bridgeScript, absPath)
			var out, errBuf bytes.Buffer
			c.Stdout = &out
			c.Stderr = &errBuf
			if err := c.Run(); err != nil {
				rt.Throw(rt.NewError(fmt.Sprintf("extension bridge error (%s): %v: %s", absPath, err, strings.TrimSpace(errBuf.String()))))
			}
			var actions []map[string]any
			if json.Unmarshal(out.Bytes(), &actions) == nil && api != nil && api != rt.Undefined && api != rt.Null {
				for _, act := range actions {
					op, _ := act["op"].(string)
					switch op {
					case "registerFlag":
						if name, ok := act["name"].(string); ok {
							rt.CallMethod(api, "registerFlag", name, jsconv.ToRT(act["def"]))
						}
					case "registerCommand":
						if name, ok := act["name"].(string); ok {
							desc, _ := act["description"].(string)
							cmdObj := rt.NewObject("description", desc, "handler", func(_ ...rt.Value) rt.Value { return rt.Undefined })
							rt.CallMethod(api, "registerCommand", name, cmdObj)
						}
					}
				}
			}
			return rt.Undefined
		}
	}

	if wantDefault {
		if summary.DefaultType == "function" {
			return makeFactory(), nil
		}
		if summary.HasDefault {
			return jsconv.ToRT(summary.DefaultValue), nil
		}
		return rt.Undefined, nil
	}

	ns := rt.NewObject()
	if summary.DefaultType == "function" {
		ns.Put("default", makeFactory())
	} else if summary.HasDefault {
		ns.Put("default", jsconv.ToRT(summary.DefaultValue))
	}
	return ns, nil
}
