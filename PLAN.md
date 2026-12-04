# pi-scriptgo Plan

Automatically compile Pi Coding Agent (`@earendil-works/pi-coding-agent`) into a native Go binary using [`scriptgo`](https://github.com/yukkes/scriptgo) and Go libraries shared with [PiG](https://github.com/MichaelKinsy/PiG).

**Status**: Milestone 1 (`tui`) and Milestone 2 (full standalone `pi` binary, gates, cross-compilation, and automated upstream tracking CI) are **complete**. The exact same zero-patch pipeline builds and passes across Pi **1.5.0, 1.6.0, 1.7.0, and 1.8.0** (0 patches, 0 scan blockers, `18.2–18.7 MiB` `.text` vs PiG's `25.8 MB` baseline, `75–89 ms` `--version`, `63–66 MiB` idle TUI RSS, 77/77 extensions with no Node.js, 43/43 E2E scenarios, plus `darwin/arm64` and `windows/amd64` cross-builds).

## Principles

1. **Use `scriptgo` as a general-purpose compiler.** Keep Pi-specific logic out of `scriptgo`. All Pi-specific configuration, adapters, and build scripts live in this repository (see `scriptgo/PLAN.md`).
2. **Track upstream Pi mechanically.** Transpile upstream Pi release tags with **zero patches** to Pi TypeScript source.
3. **Reuse PiG's Go library stack for npm dependencies.** Bind external npm packages through `scriptgo.json` and thin Go adapters in `deps/` (§3).
4. **Stay within CI cost limits (§5).**

## 1. Facts About Upstream Pi

### 1.1 Source Characteristics (Pi 1.7.0)

- **Scale**: 8 workspace packages in the `coding-agent` dependency closure (`schema`, `telemetry`, `tui`, `mcp`, `codemode`, `ai`, `agent`, `coding-agent`), totaling 633 TypeScript files (~130K LOC across the 4 core packages).
- **Syntax stability**: Between 1.5.0 and 1.7.0, no new syntax families were introduced; releases typically modify 52–134 files (+1.3K–2.9K lines).
- **Type checker**: Pi uses TypeScript 7.0.2; `scriptgo` embeds the same `typescript-go` version.
- **Dynamic / loosely typed sites**:

  | Construct | Count |
  |---|---:|
  | Union types | 2,844 |
  | Computed indexing `obj[expr]` | 1,328 |
  | Object spread | 1,277 |
  | Type assertions `as` | 961 |
  | `unknown` | 739 |
  | Non-null assertions `!` | 302 |
  | `any` | 204 |
  | `delete` | 39 |

- **Unused / rare features**: No `eval`, `with`, or decorators; `Proxy` (2), `Reflect` (6), `WeakRef` (2), `Worker` (1).
- **Runtime JS extensions**: Loading dynamic user extensions (`jiti`, `module.registerHooks`) requires a JS runtime bridge.
- **Dependencies**: ~30 npm dependencies and ~25 Node built-in modules.

### 1.2 Baseline Comparison: `scriptc` vs PiG

| Metric | `pi-scriptc` (`scriptc` 0.4.17) | `PiG` v0.8.0 (manual Go port, MIT) |
|---|---|---|
| Patches to Pi source | 171 patches + 3 file overrides | Full manual rewrite |
| Binary size | 203 MB | 63 MB |
| Machine code (`.text`) | 161 MB | 25.8 MB |
| Function metadata (`.gopclntab`) | — | 18.1 MB |
| Read-only data (`.rodata`) | — | 10.1 MB |
| Type info (`.go.type`) | — | 5.3 MB |

## 2. Repository Structure

```
scripts/prepare-src.mjs     Fetch upstream Pi tag into .work/pi-<version> (zero patches)
scripts/scan.mjs            Run scriptgo scan across Pi packages
scripts/sync-pig.mjs        Mechanically sync pure-Go packages from pinned PiG commit
scripts/build-pi.sh         Build standalone pi binary with DCE-clean goja -modfile
scripts/check-gates.sh      Verify .text/binary size, --version latency, idle TUI RSS, and scan/bindgen
scripts/build-version.sh    End-to-end zero-patch build and verification for any Pi release tag
deps/                       Thin Go binding adapters, deps/pig/ synced files, LICENSE.PiG, SOURCE
.github/workflows/          CI and daily upstream Pi tracking / release automation
scriptgo.json               Workspace layout and npm-to-Go binding configuration
```

`scriptgo` is resolved via `$SCRIPTGO` or built from the sibling `../scriptgo` checkout.

## 3. External npm Dependencies

### 3.1 Sync & Provenance Rules

- **Location**: Because PiG's packages live under `internal/`, they cannot be imported across Go modules directly. `scripts/sync-pig.mjs` copies them mechanically into `deps/pig/` and rewrites internal import paths.
- **Provenance**: Synced files ship with `deps/LICENSE.PiG` (MIT) and `deps/SOURCE` recording the pinned PiG commit hash, source paths, and per-file SHA-256 digests.
- **No manual edits to synced files**: Files under `deps/pig/` are never edited by hand; all API adaptation happens in thin `deps/<pkg>/` adapters.
- **Parity testing**: Every adapter is verified against the real npm package under Node 24 for identical inputs.

### 3.2 Dependency Mapping

| npm Dependency | Go Implementation / Adapter | Category |
|---|---|---|
| `proper-lockfile` | `deps/proper-lockfile` (`github.com/gofrs/flock`) | A |
| `@silvia-odwyer/photon-node` | `deps/photon` (`golang.org/x/image` + stdlib codecs) | A |
| `quickjs-wasi` | `deps/quickjs-wasi` (`github.com/tetratelabs/wazero`) | A |
| `@aws-sdk/client-bedrock-runtime`, `@aws-sdk/credential-provider-node`, `@smithy/node-http-handler` | `deps/aws-bedrock`, `deps/aws-cred`, `deps/smithy-http` (`aws-sdk-go-v2` SigV4 + EventStream) | A |
| `undici`, `http-proxy-agent`, `https-proxy-agent` | `deps/undici`, `deps/http-proxy-agent`, `deps/https-proxy-agent` (`net/http`) | A |
| `yaml` | `deps/yaml` → `deps/pig/yaml12` | B |
| `minimatch`, `brace-expansion` | `deps/minimatch` → `deps/pig/minimatch` | B |
| `diff` | `deps/diff` → `deps/pig/jsdiff` | B |
| `semver` | `deps/semver` → `deps/pig/nodesemver` | B |
| `ignore` | `deps/ignore` → `deps/pig/ignorerules` | B |
| `cross-spawn` | `deps/cross-spawn` → `deps/pig/crossspawn` | B |
| `hosted-git-info` | `deps/hosted-git-info` (from PiG `coding/source/hostedgit.go`) | B |
| `lovely-mermaid`, `grok-mermaid` | `deps/lovely-mermaid` → `deps/pig/mermaid` | B |
| `marked`, `marked-cjk-friendly` | `deps/marked`, `deps/marked-cjk-friendly` (from PiG `tui/markdown_marked*`) | B |
| `highlight.js` | `deps/hljs` → `deps/pig/hljs` (PiG's Go port of highlight.js 10.7.3 + grammars from `scripts/gen-hljs-grammars.mjs`) | B |
| `get-east-asian-width` | `deps/get-east-asian-width` → `deps/pig/widthx` | B |
| `chalk` | `deps/chalk` (from PiG `coding/cli/chalk_color.go`) | B |
| `typebox`, `typebox/compile` | `deps/typebox` → `deps/pig/typebox` + `deps/pig/schema` | B |
| `partial-json` | `deps/partial-json` (from PiG `ai/streaming_json.go`) | B |
| `openai`, `@anthropic-ai/sdk`, `@google/genai` | `deps/openai`, `deps/anthropic`, `deps/google-genai` over shared `deps/llmsse` (`net/http` + W3C SSE parser, no official Go SDKs) | C |
| `jiti` | `deps/jiti` — in-process embedded `goja` engine with built-in TypeScript stripper & ESM/async-generator lowering | D |

## 4. Success Criteria and Stop Conditions

| Metric | Target | Achieved (Pi 1.5.0–1.8.0) | Stop Condition |
|---|---|---|---|
| Patches to Pi TS source | **0** | **0** across 1.5.0, 1.6.0, 1.7.0, 1.8.0 | Unavoidable Pi-specific patch remains |
| Supported versions | Pi `1.5.0`–`1.7.0` and future tags | **1.5.0, 1.6.0, 1.7.0, 1.8.0** verified | — |
| Machine code (`.text`) | **≤ 40 MB** (PiG baseline: 25.8 MB) | **18.2–18.7 MiB** (19.1–19.6 MB) | Projected > 80 MB |
| Binary size | **≤ 60 MB** | **40.2–41.3 MiB** stripped (`56.5–58.0 MiB` unstripped) | Projected > 100 MB |
| Idle TUI RSS (3 s) | **≤ 80 MB** | **63.3–65.5 MiB** | ≥ 115 MB (Bun baseline) |
| `--version` startup time | **≤ 200 ms** | **75–89 ms** median | > 500 ms |
| CI build | Standard GitHub Linux runner (4 vCPU, 16 GB), ≤ 60 min, deterministic | `.github/workflows/ci.yml` + `track-upstream.yml` (cross-compiles Linux/macOS/Windows) | Exceeds 16 GB RAM |

## 5. CI Design

### 5.1 Cost Guardrails

- **Custom lightweight workflows**: Do not copy heavy upstream CI workflows.
- **Linux-only daily runs**: Run daily upstream tracking exclusively on Linux runners; build macOS/Windows artifacts only on tagged releases.

### 5.2 Pipeline Flow

1. **Daily tag check**: Detect the latest upstream Pi tag; if no corresponding release exists yet, start a build.
2. **Fetch & hydrate**: Run `scripts/prepare-src.mjs <tag>` (verifying zero patch files exist) and hydrate upstream provider model JSON (`node catalog/generate.ts --strict --data-only`).
3. **Scan & check bindings**: Run `scriptgo scan` and `scriptgo bindgen --check`.
4. **Transpile & build**: Run `scriptgo build -c scriptgo.json -o .` and `scripts/build-pi.sh -trimpath` (builds with a local `-modfile` replacement of `goja/object_goreflect.go` that disables its unused `reflect.Method` calls so Go linker method DCE stays active).
5. **Verify**: Run parity tests, E2E suite, `.text` ≤ 40 MB gate, `--version` ≤ 200 ms, and RSS checks. On failure, open an issue listing any new unsupported syntax or changed dependency APIs.

## 6. Resolved Decisions

1. **Runtime extensions (`jiti`)**: In-process embedded goja engine (the Node subprocess bridge was removed once the engine passed the extension tests). `scripts/build-pi.sh` strips goja's unused `reflect.Value.Method` / `reflect.Type.Method` dispatch via a staged `-modfile` replacement to preserve Go linker method DCE (~3.7 MB `.text` savings without vendoring goja).
2. **LLM provider SDKs (`openai`, `@anthropic-ai/sdk`, `@google/genai`)**: Custom thin `net/http` + shared SSE parser (`deps/llmsse`), no official Go SDKs; AWS Bedrock uses minimal `aws-sdk-go-v2` subpackages.
3. **Repository visibility**: Public GitHub repositories (`yukkes/scriptgo` and `yukkes/pi-scriptgo`), all documentation, descriptions, and commit history in English.

## 7. Risks and Mitigations

| Risk | Impact | Mitigation |
|---|---|---|
| High `rt.Value` fallback rate | Larger binary and slower runtime | Measure static typing ratio with `scriptgo scan` and expand static struct/union lowering |
| Pi introduces unsupported TypeScript syntax | Zero-patch build breaks | Implement the general construct in `scriptgo` rather than patching Pi |
| PiG lags behind an upstream npm dependency version | Synced code diverges from Pi lockfile | Compare lockfile versions in CI; update the thin adapter or port the delta |
| PiG stops maintenance or changes license | Cannot sync newer versions | Existing synced code is pinned in `deps/pig/` under MIT and remains self-contained |
