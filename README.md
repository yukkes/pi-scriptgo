# pi-scriptgo

[![CI](https://github.com/yukkes/pi-scriptgo/actions/workflows/ci.yml/badge.svg)](https://github.com/yukkes/pi-scriptgo/actions/workflows/ci.yml)
[![Track Upstream](https://github.com/yukkes/pi-scriptgo/actions/workflows/track-upstream.yml/badge.svg)](https://github.com/yukkes/pi-scriptgo/actions/workflows/track-upstream.yml)
[![Pages](https://github.com/yukkes/pi-scriptgo/actions/workflows/pages.yml/badge.svg)](https://yukkes.github.io/pi-scriptgo/)
[![Docs EN/JA](https://img.shields.io/badge/docs-EN%20%2F%20JA-2563eb?logo=githubpages&logoColor=white)](https://yukkes.github.io/pi-scriptgo/)
[![Release](https://img.shields.io/github/v/release/yukkes/pi-scriptgo)](https://github.com/yukkes/pi-scriptgo/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/yukkes/pi-scriptgo)](go.mod)

Automated zero-patch Go port of [Pi Coding Agent](https://github.com/earendil-works/pi) (`@earendil-works/pi-coding-agent`) built with [`scriptgo`](https://github.com/yukkes/scriptgo) and Go libraries shared with [PiG](https://github.com/MichaelKinsy/PiG) (MIT).

📖 **Technical Deep Dive (GitHub Pages · EN / JA)**: [https://yukkes.github.io/pi-scriptgo/](https://yukkes.github.io/pi-scriptgo/) — zero-JavaScript bilingual architecture article with draw.io diagrams.

## Overview

`pi-scriptgo` transpiles upstream Pi TypeScript releases directly into Go packages with **zero patches to Pi's TypeScript source**, while binding external npm dependencies to native Go libraries via thin Go adapters:

- **Zero-patch core**: Checks out upstream Pi tags untouched into `.work/pi-<version>` and compiles all 8 workspace packages (`schema`, `telemetry`, `tui`, `mcp`, `codemode`, `ai`, `agent`, `coding-agent`) mechanically via `scriptgo`.
- **Shared Go library stack (from PiG & Go ecosystem)**:
  - **Category A (Stdlib & Go packages)**: `proper-lockfile` (`gofrs/flock`), `@silvia-odwyer/photon-node` (`golang.org/x/image`), `quickjs-wasi` (`tetratelabs/wazero`), AWS Bedrock (`aws-sdk-go-v2` SigV4 + binary EventStream), `undici` / proxy agents (`net/http`).
  - **Category B (Synced pure-Go packages from PiG)**: 209 files mechanically synced via `scripts/sync-pig.mjs` with `deps/LICENSE.PiG` and SHA-256 `deps/SOURCE` manifest, providing `yaml`, `minimatch`, `diff`, `semver`, `ignore`, `cross-spawn`, `hosted-git-info`, `marked`, `marked-cjk-friendly`, `get-east-asian-width`, `lovely-mermaid`, `typebox`, `partial-json`, `chalk`, and `highlight.js` 10.7.3 (PiG's Go port of its engine, with grammar snapshots generated from the Pi release by `scripts/gen-hljs-grammars.mjs`).
  - **Category C (Custom thin HTTP/SSE LLM adapters)**: Direct `net/http` + shared SSE parser (`deps/llmsse`) for `openai`, `@anthropic-ai/sdk`, and `@google/genai` — no bulky official Go SDKs.
  - **Category D (Runtime extensions `jiti`)**: extensions run in-process on an embedded engine (goja with a built-in lightweight TypeScript stripper and ESM/async-generator lowering; `deps/jiti/engine.go`, `deps/jiti/transpile.go`): no Node.js or esbuild needed.
- **Verified standalone binary**: Full `pi` binary compiles cleanly with **0 patches** across Pi **1.5.0, 1.6.0, 1.7.0, and 1.8.0** to **18.2–18.7 MiB `.text`** (19.1–19.6 MB, below PiG's 25.8 MB baseline; **40–41 MiB stripped**), **75–89 ms** `--version` latency, and **63–66 MiB** idle TUI RSS (3 s), passing all 43 E2E scenarios, 77/77 bundled example extensions with no Node.js binary on `PATH`, `darwin/arm64` + `windows/amd64` cross-builds, and 99%+ of upstream Vitest suites across `tui`, `agent`, `schema`, `ai`, and `coding-agent`.

## Repository Layout

- `scriptgo.json` — Workspace and external npm package binding configuration.
- `deps/` — Thin Go binding adapters, synced PiG pure-Go packages (`deps/pig/`), `deps/LICENSE.PiG`, `deps/SOURCE`, and `deps/BINDGEN_SURFACE.txt`.
- `scripts/` — Automation scripts (`prepare-src.mjs`, `scan.mjs`, `sync-pig.mjs`, `build-pi.sh`, `check-gates.sh`, `build-version.sh`).
- `.github/workflows/` — Linux CI (`ci.yml`), daily upstream Pi release tracker (`track-upstream.yml`), and GitHub Pages deployment (`pages.yml`).
- `docs/` — Bilingual (EN / JA) zero-JavaScript technical article and draw.io-sourced `.drawio.svg` architecture diagrams.
- `test/` & `*_test.go` — Node 24 parity tests and adapter test suites.
- [`PLAN.md`](PLAN.md) — Architecture, dependency mapping, targets, and CI design.

## Quick Start

Requires Go 1.27+, Node.js 24+, and a sibling checkout of [`scriptgo`](https://github.com/yukkes/scriptgo) (or `SCRIPTGO=/path/to/scriptgo`).

```bash
# One-command zero-patch build + full verification for any upstream Pi tag (e.g. 1.5.0–1.8.0)
scripts/build-version.sh 1.8.0 --prepare --verify -trimpath

# Or run individual steps manually:
# 1. Fetch upstream Pi source (zero patches)
node scripts/prepare-src.mjs 1.8.0

# 2. Hydrate upstream provider model catalog JSON
(cd .work/pi-1.8.0/packages/ai && node catalog/generate.ts --strict --data-only)

# 3. Transpile all Pi workspace packages to Go
scriptgo build -c scriptgo.json -o .

# 4. Build the standalone pi binary (DCE-clean goja build via -modfile)
scripts/build-pi.sh

# 5. Run gate, adapter, extension, and E2E tests
scripts/check-gates.sh --with-scan
go test -v ./deps/...
test/extensions/run.sh
test/e2e/run.sh
```

## Related Projects

- [`scriptgo`](https://github.com/yukkes/scriptgo) — General-purpose TypeScript-to-Go compiler.
- [`MichaelKinsy/PiG`](https://github.com/MichaelKinsy/PiG) — Manual Go port of Pi Coding Agent (MIT), source of the synced pure-Go packages in `deps/pig/`.
