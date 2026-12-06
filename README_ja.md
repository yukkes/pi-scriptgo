# pi-scriptgo

[![CI](https://github.com/yukkes/pi-scriptgo/actions/workflows/ci.yml/badge.svg)](https://github.com/yukkes/pi-scriptgo/actions/workflows/ci.yml)
[![Track Upstream](https://github.com/yukkes/pi-scriptgo/actions/workflows/track-upstream.yml/badge.svg)](https://github.com/yukkes/pi-scriptgo/actions/workflows/track-upstream.yml)
[![Pages](https://github.com/yukkes/pi-scriptgo/actions/workflows/pages.yml/badge.svg)](https://yukkes.github.io/pi-scriptgo/)
[![Docs EN/JA](https://img.shields.io/badge/docs-EN%20%2F%20JA-2563eb?logo=githubpages&logoColor=white)](https://yukkes.github.io/pi-scriptgo/)
[![Release](https://img.shields.io/github/v/release/yukkes/pi-scriptgo)](https://github.com/yukkes/pi-scriptgo/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/yukkes/pi-scriptgo)](go.mod)

[English](README.md) | **日本語**

**Pi Coding Agent を Node.js 不要の単一ネイティブ Go バイナリとして動かす — upstream へのパッチゼロで自動追従**

`pi-scriptgo` は、[Pi Coding Agent](https://github.com/earendil-works/pi)（`@earendil-works/pi-coding-agent`）の自動 Go 移植プロジェクトです。
Pi を手作業で書き直したりフォークを保守したりする代わりに、[`scriptgo`](https://github.com/yukkes/scriptgo) で本家 Pi の TypeScript リリースを**パッチゼロのまま**直接 Go へコンパイルし、外部 npm 依存は [PiG](https://github.com/MichaelKinsy/PiG)（MIT）と共有するネイティブ Go ライブラリへ接続します。
macOS / Linux / Windows 向けの単一バイナリをダウンロードするだけで即座に使い始められ、TypeScript 製の拡張機能も Node.js なしでプロセス内実行できます。

![pi-scriptgo アーキテクチャ](docs/diagrams/architecture.ja.drawio.svg)

> 📖 **技術詳細記事（GitHub Pages・日英対応）**: [https://yukkes.github.io/pi-scriptgo/](https://yukkes.github.io/pi-scriptgo/) — draw.io 図解付きのゼロ JavaScript アーキテクチャ解説。

---

## 📌 目次
- [主な特長](#主な特長)
- [設計思想としくみ](#設計思想としくみ)
  - [1. パッチゼロのコンパイルと DAG パッケージ分割](#1-パッチゼロのコンパイルと-dag-パッケージ分割)
  - [2. 4 階層のネイティブ Go 依存スタック](#2-4-階層のネイティブ-go-依存スタック)
  - [3. Node.js なしで動くプロセス内 TypeScript 拡張ランタイム](#3-nodejs-なしで動くプロセス内-typescript-拡張ランタイム)
- [クイックスタート](#クイックスタート)
  - [1. ビルド済みバイナリをダウンロード（おすすめ）](#1-ビルド済みバイナリをダウンロードおすすめ)
  - [2. ソースからビルドする（パッチゼロ）](#2-ソースからビルドするパッチゼロ)
- [ベンチマークと検証結果](#ベンチマークと検証結果)
- [自動化スクリプト](#自動化スクリプト)
- [リポジトリ構成](#リポジトリ構成)
- [関連プロジェクト](#関連プロジェクト)

---

## 主な特長

| # | 特長 | ひとことで | 詳細 |
|:---:|---|---|---|
| **①** | **単一バイナリ・Node.js 不要** | macOS / Linux / Windows 向けの単一ネイティブ実行ファイルとして配布。Node.js も `npm install` も不要です。 | [クイックスタート](#1-ビルド済みバイナリをダウンロードおすすめ) |
| **②** | **パッチゼロで本家に自動追従** | 本家 Pi のリリースタグを無改変のまま取得し、全 8 パッケージを機械的にコンパイル。GitHub Actions が毎日新リリースを追従します。 | [しくみ](#1-パッチゼロのコンパイルと-dag-パッケージ分割) |
| **③** | **高速起動・コンパクトなメモリ** | `--version` 起動 **75〜89 ms**、TUI アイドル RSS **63〜66 MiB**、`.text` サイズ **18.2〜18.7 MiB**（strip 後 **40〜41 MiB**）。 | [ベンチマーク](#ベンチマークと検証結果) |
| **④** | **ネイティブ Go 依存スタック** | 重い npm 依存を Go 標準ライブラリ・PiG 同期 pure-Go パッケージ・薄い `net/http` + SSE アダプタに置き換えています。 | [依存レイヤー](#2-4-階層のネイティブ-go-依存スタック) |
| **⑤** | **TS 拡張機能をプロセス内実行** | `PATH` 上に Node.js も `esbuild` もない環境で、同梱の TypeScript 拡張 **77 / 77** 本がすべて動作します。 | [拡張ランタイム](#3-nodejs-なしで動くプロセス内-typescript-拡張ランタイム) |
| **⑥** | **徹底したパリティ検証** | Pi **1.5.0〜1.8.0** の各バージョンで E2E 43/43、本家 Vitest 99% 以上、クロス OS ビルドを継続検証しています。 | [ベンチマーク](#ベンチマークと検証結果) |

---

## 設計思想としくみ

### 1. パッチゼロのコンパイルと DAG パッケージ分割
`scripts/prepare-src.mjs` は本家 Pi の指定タグを `.work/pi-<version>` に無改変のまま取得します。
続けて `scriptgo` が全 8 ワークスペースパッケージ（`schema`, `telemetry`, `tui`, `mcp`, `codemode`, `ai`, `agent`, `coding-agent`）を依存 DAG に沿って独立した Go パッケージへ変換し、増分ビルドと Go リンカのデッドコード削除（DCE）を両立します。

![DAG パッケージ分割](docs/diagrams/dag-sharding.ja.drawio.svg)

### 2. 4 階層のネイティブ Go 依存スタック
Pi が利用する外部 npm パッケージは [`scriptgo.json`](scriptgo.json) でネイティブ Go 実装に割り当てられており、役割に応じて 4 カテゴリに整理されています。

![npm バインディング階層](docs/diagrams/npm-binding-layers.ja.drawio.svg)

| カテゴリ | 方針 | 対象パッケージ |
|---|---|---|
| **A — 標準ライブラリ & Go エコシステム** | Go 標準ライブラリや実績ある Go モジュールへ直接バインド。 | `proper-lockfile`（`gofrs/flock`）、`@silvia-odwyer/photon-node`（`golang.org/x/image`）、`quickjs-wasi`（`tetratelabs/wazero`）、AWS Bedrock（`aws-sdk-go-v2` SigV4 + EventStream）、`undici` / プロキシ（`net/http`） |
| **B — PiG 同期 pure-Go パッケージ** | [PiG](https://github.com/MichaelKinsy/PiG) の 209 ファイルを `scripts/sync-pig.mjs` で機械同期（`deps/LICENSE.PiG` と SHA-256 マニフェスト `deps/SOURCE` 付き）。 | `yaml`, `minimatch`, `diff`, `semver`, `ignore`, `cross-spawn`, `hosted-git-info`, `marked`, `marked-cjk-friendly`, `get-east-asian-width`, `lovely-mermaid`, `typebox`, `partial-json`, `chalk`, `highlight.js` 10.7.3（文法は `scripts/gen-hljs-grammars.mjs` で本家から生成） |
| **C — 薄い HTTP/SSE LLM アダプタ** | 巨大な公式 Go SDK を使わず、`net/http` と共通 SSE パーサ（`deps/llmsse`）で軽量に実装。 | `openai`, `@anthropic-ai/sdk`, `@google/genai` |
| **D — 組み込み拡張ランタイム** | 動的ロードされるユーザー拡張向けのプロセス内 JS/TS エンジン（`deps/jiti`）。 | `jiti` |

### 3. Node.js なしで動くプロセス内 TypeScript 拡張ランタイム
Pi はユーザーが書いた TypeScript 拡張を実行時に `jiti` 経由で動的に読み込みます。
`deps/jiti`（`deps/jiti/engine.go`, `deps/jiti/transpile.go`）は Node.js や `esbuild` を外部起動する代わりに、組み込み `goja` と軽量な TypeScript 型除去・ESM / async generator 変換パスを備えており、`PATH` に Node.js が存在しない環境でも全 77 本のサンプル拡張をそのまま実行できます。
（協調的非同期スケジューラの詳細は [async-scheduler 図](docs/diagrams/async-scheduler.ja.drawio.svg) および [技術詳細記事](https://yukkes.github.io/pi-scriptgo/) をご覧ください。）

---

## クイックスタート

### 1. ビルド済みバイナリをダウンロード（おすすめ）

[Releases](https://github.com/yukkes/pi-scriptgo/releases) ページからお使いの環境向けバイナリをダウンロードします（例: `v1.8.0`）。

| OS | アーキテクチャ | バイナリ |
|---|---|---|
| macOS | Apple Silicon (`arm64`) | `pi-v1.8.0-darwin-arm64` |
| macOS | Intel (`amd64`) | `pi-v1.8.0-darwin-amd64` |
| Linux | x86_64 (`amd64`) | `pi-v1.8.0-linux-amd64` |
| Linux | ARM64 (`arm64`) | `pi-v1.8.0-linux-arm64` |
| Windows | x86_64 (`amd64`) | `pi-v1.8.0-windows-amd64.exe` |

各リリースのチェックサムは `SHA256SUMS.txt` で公開されています。

```bash
# 例（Linux x86_64）
chmod +x pi-v1.8.0-linux-amd64
mv pi-v1.8.0-linux-amd64 /usr/local/bin/pi

pi --version
pi
```

> **macOS / Windows をご利用の方へ:** リリースバイナリは現在コード署名されていません。
> - **macOS:** Gatekeeper で実行がブロックされた場合は、`xattr -d com.apple.quarantine ./pi-v1.8.0-darwin-arm64` で隔離属性を外すか、**システム設定 → プライバシーとセキュリティ**から実行を許可してください。
> - **Windows:** SmartScreen の警告が出た場合は、**詳細情報 → 実行**を選択してください（必要に応じて `SHA256SUMS.txt` でハッシュを確認できます）。

### 2. ソースからビルドする（パッチゼロ）

ソースからのビルドには **Go 1.27+**、**Node.js 24+**、および隣接ディレクトリに配置した [`scriptgo`](https://github.com/yukkes/scriptgo)（または `SCRIPTGO=/path/to/scriptgo`）が必要です。

```bash
# 任意の本家 Pi タグ（例: 1.5.0〜1.8.0）をパッチゼロで取得・ビルド・全検証する 1 コマンド
scripts/build-version.sh 1.8.0 --prepare --verify -trimpath
```

各ステップを個別に実行することもできます。

```bash
# 1. 本家 Pi のソースを取得（パッチゼロ）
node scripts/prepare-src.mjs 1.8.0

# 2. プロバイダ・モデルカタログ JSON を生成
(cd .work/pi-1.8.0/packages/ai && node catalog/generate.ts --strict --data-only)

# 3. 全 8 ワークスペースパッケージを Go へトランスパイル
scriptgo build -c scriptgo.json -o .

# 4. 単一バイナリ pi をビルド（-modfile による DCE 対応 goja ビルド）
scripts/build-pi.sh

# 5. ゲート・アダプタ・拡張機能・E2E テストを実行
scripts/check-gates.sh --with-scan
go test -v ./deps/...
test/extensions/run.sh
test/e2e/run.sh
```

---

## ベンチマークと検証結果

本家 Pi **1.5.0 / 1.6.0 / 1.7.0 / 1.8.0** の各リリースで以下を継続検証しています。

| 項目 / スイート | 検証結果 | 補足 |
|---|---|---|
| **本家 TS へのパッチ数** | **0 パッチ** | 本家リリースタグを完全に無改変のままビルド |
| **バイナリ `.text` サイズ** | **18.2〜18.7 MiB**（19.1〜19.6 MB） | PiG の 25.8 MB ベースラインを下回るサイズ |
| **strip 後バイナリサイズ** | **40〜41 MiB** | 外部ランタイム不要の単一実行ファイル |
| **起動時間（`pi --version`）** | **75〜89 ms** | Go ネイティブの高速起動 |
| **TUI アイドル RSS（3 秒）** | **63〜66 MiB** | 対話 TUI 起動時のメモリ使用量 |
| **E2E シナリオテスト** | **43 / 43 合格** | `test/e2e/run.sh` |
| **同梱サンプル拡張機能** | **77 / 77 合格** | `PATH` に **Node.js がない環境**で全件実行（`test/extensions/run.sh`） |
| **本家 Vitest パリティ** | **99% 以上合格** | `tui` / `agent` / `schema` / `ai` / `coding-agent` 各スイート |
| **クロスビルド** | **macOS / Linux / Windows** | `darwin/arm64`, `darwin/amd64`, `linux/amd64`, `linux/arm64`, `windows/amd64` |

---

## 自動化スクリプト

| スクリプト | 役割 |
|---|---|
| `scripts/build-version.sh` | 本家 Pi タグ取得・トランスパイル・ビルド・ゲート検証までを一括実行するドライバ。 |
| `scripts/prepare-src.mjs` | 本家 Pi のリリースタグを `.work/pi-<version>` へパッチゼロで取得。 |
| `scripts/build-pi.sh` | デッドコード削除に配慮した `-modfile` オプション付きで単一バイナリ `pi` をビルド。 |
| `scripts/check-gates.sh` | パッチゼロ不変条件、バインディング網羅性（`bindgen --check`）、バイナリサイズ、スキャン結果を検証。 |
| `scripts/sync-pig.mjs` | PiG から pure-Go パッケージを `deps/pig/` へ機械同期し、`deps/SOURCE` の SHA-256 を更新。 |
| `scripts/gen-hljs-grammars.mjs` | 本家 Pi リリースから `highlight.js` の文法スナップショットを生成。 |
| `scripts/scan.mjs` | 本家 Pi ソースの構文互換性と外部パッケージ import を監査。 |

---

## リポジトリ構成

| パス | 内容 |
|---|---|
| `scriptgo.json` | ワークスペース構成と外部 npm → Go バインディング定義。 |
| `deps/` | 薄い Go アダプタ、PiG 同期パッケージ（`deps/pig/`）、`deps/LICENSE.PiG`、`deps/SOURCE`、`deps/BINDGEN_SURFACE.txt`。 |
| `scripts/` | ビルド・同期・文法生成・検証用の自動化スクリプト群。 |
| `.github/workflows/` | Linux CI（`ci.yml`）、毎日の本家リリース追従（`track-upstream.yml`）、GitHub Pages（`pages.yml`）。 |
| `docs/` | 日英対応のゼロ JavaScript 技術記事および draw.io 由来 `.drawio.svg` 図版。 |
| `test/` & `tui_parity_test.go` | 拡張機能テスト、E2E テスト、Node 24 との TUI パリティテスト。 |
| [`PLAN.md`](PLAN.md) | アーキテクチャ、依存マッピング、性能目標、CI 設計。 |

---

## 関連プロジェクト

- [`scriptgo`](https://github.com/yukkes/scriptgo) — `pi-scriptgo` の基盤となる汎用 TypeScript-to-Go コンパイラ。
- [`earendil-works/pi`](https://github.com/earendil-works/pi) — 移植元の本家 Pi Coding Agent（`@earendil-works/pi-coding-agent`）。
- [`MichaelKinsy/PiG`](https://github.com/MichaelKinsy/PiG) — Pi Coding Agent の手動 Go 移植（MIT）。`deps/pig/` の pure-Go パッケージの同期元。
