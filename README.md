# pi-scriptgo

[![CI](https://github.com/yukkes/pi-scriptgo/actions/workflows/ci.yml/badge.svg)](https://github.com/yukkes/pi-scriptgo/actions/workflows/ci.yml)
[![Track Upstream](https://github.com/yukkes/pi-scriptgo/actions/workflows/track-upstream.yml/badge.svg)](https://github.com/yukkes/pi-scriptgo/actions/workflows/track-upstream.yml)
[![Pages](https://github.com/yukkes/pi-scriptgo/actions/workflows/pages.yml/badge.svg)](https://yukkes.github.io/pi-scriptgo/)
[![Docs EN/JA](https://img.shields.io/badge/docs-EN%20%2F%20JA-2563eb?logo=githubpages&logoColor=white)](https://yukkes.github.io/pi-scriptgo/)
[![Release](https://img.shields.io/github/v/release/yukkes/pi-scriptgo)](https://github.com/yukkes/pi-scriptgo/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/yukkes/pi-scriptgo)](go.mod)

**English** | [日本語](README_ja.md)

**Run Pi Coding Agent as a single native Go binary — no Node.js required, zero patches to upstream**

`pi-scriptgo` is an automated Go port of [Pi Coding Agent](https://github.com/earendil-works/pi) (`@earendil-works/pi-coding-agent`).
Instead of rewriting Pi by hand or maintaining a patched fork, it transpiles upstream Pi TypeScript releases untouched using [`scriptgo`](https://github.com/yukkes/scriptgo) and binds external npm packages to native Go libraries shared with [PiG](https://github.com/MichaelKinsy/PiG) (MIT).
Download a single binary for macOS, Linux, or Windows and start using Pi immediately — even TypeScript extensions run in-process without Node.js installed.

![pi-scriptgo architecture](docs/diagrams/architecture.en.drawio.svg)

> 📖 **Technical Deep Dive (GitHub Pages · EN / JA)**: [https://yukkes.github.io/pi-scriptgo/](https://yukkes.github.io/pi-scriptgo/) — zero-JavaScript bilingual architecture article with draw.io diagrams.

---

## 📌 Contents
- [Features](#features)
- [How it works](#how-it-works)
  - [1. Zero-patch compilation with DAG package sharding](#1-zero-patch-compilation-with-dag-package-sharding)
  - [2. Four-category native Go dependency stack](#2-four-category-native-go-dependency-stack)
  - [3. In-process TypeScript extensions without Node.js](#3-in-process-typescript-extensions-without-nodejs)
- [Quick start](#quick-start)
  - [1. Download a prebuilt binary (recommended)](#1-download-a-prebuilt-binary-recommended)
  - [2. Build from source (zero patches)](#2-build-from-source-zero-patches)
- [Benchmarks and verification](#benchmarks-and-verification)
- [Automation scripts](#automation-scripts)
- [Repository layout](#repository-layout)
- [Related projects](#related-projects)

---

## Features

| # | Feature | In short | More |
|:---:|---|---|---|
| **①** | **Single binary, no Node.js** | Ships as one standalone native executable for macOS, Linux, and Windows — no Node.js or `npm install` needed. | [Quick start](#1-download-a-prebuilt-binary-recommended) |
| **②** | **Zero-patch upstream tracking** | Checks out upstream Pi tags untouched and compiles all 8 packages mechanically; GitHub Actions tracks new Pi releases daily. | [How it works](#1-zero-patch-compilation-with-dag-package-sharding) |
| **③** | **Fast startup & compact size** | **75–89 ms** `--version` startup, **63–66 MiB** idle TUI RSS, and **18.2–18.7 MiB** `.text` (**40–41 MiB** stripped). | [Benchmarks](#benchmarks-and-verification) |
| **④** | **Native Go dependency stack** | Replaces heavy npm dependencies with Go stdlib, synced PiG pure-Go libraries, and thin `net/http` + SSE LLM adapters. | [Dependency layers](#2-four-category-native-go-dependency-stack) |
| **⑤** | **Built-in TS extension runtime** | Runs all **77 / 77** bundled TypeScript extensions in-process with zero Node.js or `esbuild` on `PATH`. | [Extension runtime](#3-in-process-typescript-extensions-without-nodejs) |
| **⑥** | **Verified end-to-end parity** | Verified across Pi **1.5.0–1.8.0** on 43/43 E2E scenarios, 99%+ of upstream Vitest suites, and cross-OS builds. | [Benchmarks](#benchmarks-and-verification) |

---

## How it works

### 1. Zero-patch compilation with DAG package sharding
`scripts/prepare-src.mjs` fetches the exact upstream Pi release tag into `.work/pi-<version>` without applying a single patch to Pi's TypeScript source.
`scriptgo` then compiles all 8 workspace packages (`schema`, `telemetry`, `tui`, `mcp`, `codemode`, `ai`, `agent`, `coding-agent`) into separate Go packages following the workspace dependency DAG, preserving clean incremental builds and Go dead-code elimination.

![DAG package sharding](docs/diagrams/dag-sharding.en.drawio.svg)

### 2. Four-category native Go dependency stack
External npm packages referenced by Pi are mapped to native Go implementations in [`scriptgo.json`](scriptgo.json) and organized into four clear layers:

![npm binding layers](docs/diagrams/npm-binding-layers.en.drawio.svg)

| Category | Strategy | Covered packages |
|---|---|---|
| **A — Stdlib & Go ecosystem** | Bind directly to Go standard library or mature Go modules. | `proper-lockfile` (`gofrs/flock`), `@silvia-odwyer/photon-node` (`golang.org/x/image`), `quickjs-wasi` (`tetratelabs/wazero`), AWS Bedrock (`aws-sdk-go-v2` SigV4 + EventStream), `undici` / proxy agents (`net/http`) |
| **B — Synced pure-Go from PiG** | 209 files mechanically synced from [PiG](https://github.com/MichaelKinsy/PiG) via `scripts/sync-pig.mjs` with `deps/LICENSE.PiG` and SHA-256 `deps/SOURCE`. | `yaml`, `minimatch`, `diff`, `semver`, `ignore`, `cross-spawn`, `hosted-git-info`, `marked`, `marked-cjk-friendly`, `get-east-asian-width`, `lovely-mermaid`, `typebox`, `partial-json`, `chalk`, `highlight.js` 10.7.3 (grammars generated by `scripts/gen-hljs-grammars.mjs`) |
| **C — Thin HTTP/SSE LLM adapters** | Direct `net/http` + shared SSE parser (`deps/llmsse`) — no bulky official Go SDKs. | `openai`, `@anthropic-ai/sdk`, `@google/genai` |
| **D — Embedded extension runtime** | In-process JS/TS engine (`deps/jiti`) for dynamically loaded user extensions. | `jiti` |

### 3. In-process TypeScript extensions without Node.js
Pi supports user-authored TypeScript extensions loaded dynamically at runtime via `jiti`.
Rather than shelling out to Node.js or bundling `esbuild`, `deps/jiti` (`deps/jiti/engine.go`, `deps/jiti/transpile.go`) embeds `goja` with a lightweight TypeScript type stripper and ESM/async-generator lowering pass — running all 77 bundled example extensions with no Node.js binary on `PATH`.
(See also [the cooperative async scheduler diagram](docs/diagrams/async-scheduler.en.drawio.svg) and the [Technical Deep Dive](https://yukkes.github.io/pi-scriptgo/) for details.)

---

## Quick start

### 1. Download a prebuilt binary (recommended)

Grab the binary for your platform from the [Releases](https://github.com/yukkes/pi-scriptgo/releases) page (e.g. `v1.8.0`):

| Platform | Architecture | Binary |
|---|---|---|
| macOS | Apple Silicon (`arm64`) | `pi-v1.8.0-darwin-arm64` |
| macOS | Intel (`amd64`) | `pi-v1.8.0-darwin-amd64` |
| Linux | x86_64 (`amd64`) | `pi-v1.8.0-linux-amd64` |
| Linux | ARM64 (`arm64`) | `pi-v1.8.0-linux-arm64` |
| Windows | x86_64 (`amd64`) | `pi-v1.8.0-windows-amd64.exe` |

Checksums for all assets are published in `SHA256SUMS.txt` on each release.

```bash
# Example (Linux x86_64)
chmod +x pi-v1.8.0-linux-amd64
mv pi-v1.8.0-linux-amd64 /usr/local/bin/pi

pi --version
pi
```

> **Note for macOS / Windows users:** Prebuilt release binaries are currently unsigned.
> - **macOS:** If Gatekeeper blocks execution, remove the quarantine attribute with `xattr -d com.apple.quarantine ./pi-v1.8.0-darwin-arm64` (or allow it in **System Settings → Privacy & Security**).
> - **Windows:** If SmartScreen warns about an unrecognized app, click **More info → Run anyway** (or verify the file hash against `SHA256SUMS.txt`).

### 2. Build from source (zero patches)

Building from source requires **Go 1.27+**, **Node.js 24+**, and a sibling checkout of [`scriptgo`](https://github.com/yukkes/scriptgo) (or `SCRIPTGO=/path/to/scriptgo`).

```bash
# One-command zero-patch build + full verification for any upstream Pi tag (e.g. 1.5.0–1.8.0)
scripts/build-version.sh 1.8.0 --prepare --verify -trimpath
```

Or run each step individually:

```bash
# 1. Fetch upstream Pi source (zero patches)
node scripts/prepare-src.mjs 1.8.0

# 2. Hydrate upstream provider model catalog JSON
(cd .work/pi-1.8.0/packages/ai && node catalog/generate.ts --strict --data-only)

# 3. Transpile all 8 Pi workspace packages to Go
scriptgo build -c scriptgo.json -o .

# 4. Build the standalone pi binary (DCE-clean goja build via -modfile)
scripts/build-pi.sh

# 5. Run gate, adapter, extension, and E2E verification suites
scripts/check-gates.sh --with-scan
go test -v ./deps/...
test/extensions/run.sh
test/e2e/run.sh
```

---

## Benchmarks and verification

Verified continuously across upstream Pi releases **1.5.0, 1.6.0, 1.7.0, and 1.8.0**:

| Metric / Suite | Verified result | Notes |
|---|---|---|
| **Upstream TS patches** | **0 patches** | Upstream Pi tags compiled completely untouched |
| **Binary `.text` section** | **18.2–18.7 MiB** (19.1–19.6 MB) | Below PiG's 25.8 MB baseline |
| **Stripped binary size** | **40–41 MiB** | Standalone single executable, no external runtime |
| **Startup latency (`pi --version`)** | **75–89 ms** | Native Go startup |
| **Idle TUI RSS (3 s)** | **63–66 MiB** | Measured while running interactive TUI |
| **End-to-end tests** | **43 / 43 passing** | `test/e2e/run.sh` |
| **Bundled example extensions** | **77 / 77 passing** | Executed with **no Node.js binary on `PATH`** (`test/extensions/run.sh`) |
| **Upstream Vitest parity** | **99%+ passing** | Across `tui`, `agent`, `schema`, `ai`, and `coding-agent` |
| **Cross-compilation** | **macOS / Linux / Windows** | `darwin/arm64`, `darwin/amd64`, `linux/amd64`, `linux/arm64`, `windows/amd64` |

---

## Automation scripts

| Script | Purpose |
|---|---|
| `scripts/build-version.sh` | End-to-end driver: fetch an upstream Pi tag, transpile, build `pi`, and run verification gates. |
| `scripts/prepare-src.mjs` | Checks out the upstream Pi release tag into `.work/pi-<version>` with zero patches. |
| `scripts/build-pi.sh` | Builds the final standalone `pi` binary with dead-code-elimination-friendly `-modfile` flags. |
| `scripts/check-gates.sh` | Verifies zero-patch invariant, API binding coverage (`bindgen --check`), binary size, and static scan checks. |
| `scripts/sync-pig.mjs` | Mechanically syncs pure-Go packages from PiG into `deps/pig/` and updates `deps/SOURCE` SHA-256 digests. |
| `scripts/gen-hljs-grammars.mjs` | Generates `highlight.js` grammar snapshots from the upstream Pi release. |
| `scripts/scan.mjs` | Audits upstream Pi source compatibility and external package imports. |

---

## Repository layout

| Path | Description |
|---|---|
| `scriptgo.json` | Workspace layout and external npm-to-Go binding configuration. |
| `deps/` | Thin Go binding adapters, synced PiG packages (`deps/pig/`), `deps/LICENSE.PiG`, `deps/SOURCE`, and `deps/BINDGEN_SURFACE.txt`. |
| `scripts/` | Build, sync, grammar generation, and verification automation scripts. |
| `.github/workflows/` | Linux CI (`ci.yml`), daily upstream Pi release tracker (`track-upstream.yml`), and GitHub Pages (`pages.yml`). |
| `docs/` | Bilingual (EN / JA) zero-JavaScript technical article and draw.io `.drawio.svg` diagrams. |
| `test/` & `tui_parity_test.go` | Extension tests, E2E test suites, and Node 24 TUI parity tests. |
| [`PLAN.md`](PLAN.md) | Architecture, dependency mapping, performance targets, and CI design. |

---

## Related projects

- [`scriptgo`](https://github.com/yukkes/scriptgo) — General-purpose TypeScript-to-Go compiler powering `pi-scriptgo`.
- [`earendil-works/pi`](https://github.com/earendil-works/pi) — Upstream Pi Coding Agent (`@earendil-works/pi-coding-agent`).
- [`MichaelKinsy/PiG`](https://github.com/MichaelKinsy/PiG) — Manual Go port of Pi Coding Agent (MIT), source of the synced pure-Go packages in `deps/pig/`.
