# pi-scriptgo 計画

Pi（`@earendil-works/pi-coding-agent`）を、scriptgo で Go のネイティブバイナリにする。

**状態**: 2026-11-29 に作り始めた。パッチを当てていない Pi 1.7.0 を取り出し、tui パッケージを scriptgo で変換して、未対応の書き方を数える段階である。

## 方針

2026-11-29 に、次のように決めた。

1. **scriptgo は汎用のコンパイラとして使う。** Pi に固有の規則は scriptgo に入れない。Pi の都合は、このリポジトリの設定ファイルと Node.js のスクリプトで扱う。scriptgo の設計は `../scriptgo/PLAN.md` にある。
2. **Pi 本体は機械的に追従する。** 本家のタグの TS ソースを、パッチなしで変換する。Pi 本体の変換に AI は使わない。
3. **npm の依存は、PiG の Go の実装を写して使う。** scriptgo のパッケージの束縛（scriptgo の PLAN の §2.6）として、このリポジトリに置く。AI に任せるのは、npm の API と PiG の実装をつなぐ薄いアダプタと、PiG が移植していない依存だけにする（§3）。
4. **CI の費用は §5 の上限に収める。**

## 1. Pi について分かっていること

### 1.1 Pi のソース

数え方は `../ts2go/scripts/analyze-pi-source.mjs` による。

- **規模**: 本体の 4 パッケージ（ai、agent、coding-agent、tui）で 488 ファイル、130,160 行ある（1.7.0）。
- **構文の変化**: 1.5.0 から 1.7.0 の間に、新しい種類の構文は増えていない。リリースごとの変更は 52 から 134 ファイル、追加は 1.3 千行から 2.9 千行である。
- **型チェッカー**: Pi は型チェックに TypeScript 7.0.2 を使っている。scriptgo も同じ版の typescript-go を使う。
- **型が当てにならない箇所**:

  | 書き方 | 数 |
  |---|---:|
  | ユニオン型 | 2,844 |
  | `obj[式]` | 1,328 |
  | オブジェクトの spread | 1,277 |
  | `as` | 961 |
  | `unknown` | 739 |
  | `!` | 302 |
  | `any` | 204 |
  | `delete` | 39 |

- **使っていない機能**: `eval`、`with`、デコレータは使っていない。`Proxy` は 2 か所、`Reflect` は 6 か所、`WeakRef` は 2 か所、`Worker` は 1 か所だけである。
- **JS のインタプリタが必要な機能**: 拡張の実行時読み込み（`jiti`、`module.registerHooks`）は、インタプリタがないと動かない。
- **依存**: npm の依存は 30 個、Node の組み込みモジュールは 25 個ある。

### 1.2 scriptc でビルドした Pi（pi-scriptc）

Pi 1.7.0 を scriptc 0.4.17 でビルドした結果である。分析の詳細は `../pi-scriptc-binary-size.md` にある。

| 項目 | 結果 |
|---|---|
| Pi のソースへの修正 | 171 か所のパッチと、上書きファイル 3 個 |
| 実行ファイル | 203 MB。マシンコード（`.text`）は 161 MB |
| 実行 | 起動時に落ちる。TypeBox が `'~unsafe': Type` と宣言している値が実際は `null` で、型の検査で例外になる |

### 1.3 PiG（手作業の Go への移植）

[MichaelKinsy/PiG](https://github.com/MichaelKinsy/PiG)（MIT）の v0.8.0 の Linux x64 版を調べた結果は次のとおりである。

| 項目 | 値 |
|---|---:|
| 実行ファイル | 63 MB |
| マシンコード（`.text`） | 25.8 MB |
| 関数のメタデータ（`.gopclntab`） | 18.1 MB |
| 読み取り専用データ（`.rodata`） | 10.1 MB |
| 型情報（`.go.type`） | 5.3 MB |

PiG は Pi v1.7.0 を固定している（`.upstream/pin`、コミット `fb0fe823`）。移植の範囲は Pi と完全には同じではないので、サイズの比較は目安である。

## 2. 構成

```
scripts/prepare-src.mjs   本家のタグを .work/pi-<版> に取り出す（パッチなし）
scripts/scan.mjs          Pi のパッケージを scriptgo で変換し、未対応の書き方を数える
deps/<name>@<version>/    パッケージの束縛。PiG の実装の写しとアダプタ（§3）
scriptgo.json             束縛の対応表（scriptgo の束縛の書式が決まったら作る）
```

scriptgo は、`$SCRIPTGO` で指定するか、隣の `../scriptgo` からビルドして使う。

## 3. npm の依存

### 3.1 追従のしかた

| 対象 | 追従のしかた | AI の作業 |
|---|---|---|
| Pi 本体。ワークスペースの `@earendil-works/pi-*` をすべて含む | 本家のタグを、パッチなしで scriptgo で変換する | なし |
| PiG が移植済みで、版が一致する依存 | PiG の実装を、固定したコミットから機械的に写す | アダプタだけ。依存の版か、Pi が使う名前が変わったときに作り直す |
| PiG が移植していない依存と、版が一致しない依存 | AI で Go に変換する | 変換と、Node 版と比べるテスト |

### 3.2 写し方

- **置き場所**: PiG の実装は `internal/` の下にあるので、Go の規則で別のモジュールからは import できない。そこで、ファイルを `deps/<name>@<version>/pig/` に写す。写す作業は Node.js のスクリプトにする。
- **記録**: 写したファイルには、PiG の LICENSE（MIT）を添える。写し元のコミット、パス、各ファイルの SHA-256 を、`deps/<name>@<version>/SOURCE` に書く。
- **変更の禁止**: 写した中身は手で変えない。直すときは PiG に送るか、AI の変換に切り替える。
- **アダプタ**: `deps/<name>@<version>/adapter.go` が、scriptgo の束縛の呼び出しの形を、PiG の API に対応付ける。対象は、Pi が実際に使う名前だけである。
- **テスト**: 依存ごとに、本物の npm パッケージ（Node）と、アダプタ越しの Go 実装に、同じ入力を与えて比べる。PiG の差分テストも一緒に写して流す。
- **版の確認**: 移植した版は、PiG のファイルの先頭のコメントに書かれている（例: `internal/yaml12` は「Ports yaml 2.9.0」）。CI は、これを Pi の lockfile の版と比べる。

### 3.3 依存の対応表

PiG のコミット `1271cebcd60a`（2026-11-29）の `docs/parity/PORT_MAP.md` と、各ファイルの先頭のコメントから作った。「要確認」は、まだ中身を読んでいない箇所である。

| npm の依存 | PiG の実装 | 扱い |
|---|---|---|
| `yaml` | `internal/yaml12`（yaml 2.9.0 の移植） | 写す |
| `minimatch`、`brace-expansion` | `internal/minimatch`（minimatch 11.0.3、brace-expansion 5.0.12 の移植） | 写す |
| `diff` | `internal/jsdiff`（jsdiff 8.0.4 のうち Pi が呼ぶ部分） | 写す |
| `semver` | `internal/nodesemver` | 写す |
| `ignore` | `internal/ignorerules` | 写す |
| `cross-spawn` | `internal/crossspawn` | 写す |
| `hosted-git-info` | `coding/source/hostedgit.go` | 写す |
| `lovely-mermaid` | `internal/mermaid` | 写す |
| `marked`、`marked-cjk-friendly` | `tui/markdown_marked.go`、`tui/markdown_marked_lexer.go` | 写す |
| `highlight.js` | `tui/highlight.go` | 写す |
| `get-east-asian-width` | `tui/widthx` | 写す |
| `chalk` | `coding/cli/chalk_color.go` | 写す |
| `proper-lockfile` | `internal/filelock`（`github.com/gofrs/flock` を使用） | 写す |
| `@silvia-odwyer/photon`、`photon-node` | `internal/photonimage`（`golang.org/x/image` を使用） | 写す |
| `quickjs-wasi` | `codemode/engine_wazero.go`（`github.com/tetratelabs/wazero` を使用） | 写す |
| `typebox` | `internal/typebox`（typebox 1.3.27 の検査とエラーの部分だけ） | 一部を写し、`Type.*` の組み立ては AI で変換 |
| `@aws-sdk/client-bedrock-runtime`、`@aws-sdk/credential-provider-node`、`@smithy/node-http-handler` | `third_party/awssdk`（`aws-sdk-go-v2` のフォーク） | 写す |
| `undici`、`http-proxy-agent`、`https-proxy-agent` | `net/http` と `ai/http_transport.go` | scriptgo のランタイムの `fetch` を使い、既定値を PiG に合わせる。プロキシは要確認 |
| `partial-json` | `ai/event_stream_partial.go` | 要確認 |
| `openai`、`@anthropic-ai/sdk`、`@google/genai` | PiG は SDK を移植せず、`ai/` の各プロバイダが HTTP を直接扱う | 要確認。Pi は SDK を呼ぶので、SDK の API を Go で持つ必要がある。PiG の実装は通信の正解として参照する |
| `jiti` | PiG は拡張を Node の子プロセスで動かす（`coding/extension/host/subprocess`） | §7 で決める |

Pi が使う `Intl.Segmenter` には、PiG の `internal/wordsegmenter` を写して使う。undici の既定値は、PiG の `ai/http_transport.go` に合わせる。たとえば、接続のタイムアウトは 10,000 ms である。

## 4. 成功条件と中止基準

| 項目 | 目標 | 中止基準 |
|---|---|---|
| Pi のソースへのパッチ | 0 | 一般的な規則で消せないパッチが残る |
| 対象の版 | 1.5.0 から 1.7.0 の各版と、以後の新しい版 | なし |
| マシンコード（`.text`） | 40 MB 以下。PiG の 25.8 MB を目安にする | 見込みが 80 MB を超える |
| 実行ファイル | 60 MB 以下 | 見込みが 100 MB を超える |
| RSS（TUI で 3 秒待機） | 80 MB 以下 | 見込みが 115 MB 以上。Bun 版と同じ |
| Lambda の `-p`（8 MB の会話） | Node 版（約 290 MB）の半分以下 | Node 版以上 |
| `--version` | 189 ms 以下 | 500 ms を超える |
| 互換性 | pi-perry の比較テスト 51 ケースが、既知の差分を除いて一致 | なし |
| ビルド | GitHub の標準ランナー（4 vCPU、16 GB）で 60 分以内。決定的 | 16 GB で足りない |

マシンコードと実行ファイルの目標は、PiG の値から 2026-11-29 に決めた。実行ファイルの 60 MB は PiG の 63 MB より小さいので、達成できるかは §6 のフェーズ 0 で見積もる。

## 5. CI

### 5.1 費用の上限

2026-11-28 に、scriptc のワークフローをそのまま持ち込んだ非公開リポジトリで、1 日に約 5,000 分（倍率込み）を使い切った。そのため、次の規則を守る。

- **ワークフローは自分で書く**: 他のリポジトリのワークフローや `dependabot.yml` を写さない。
- **毎日の CI は Linux だけで動かす**: macOS は 10 倍、Windows は 2 倍で数えられる。macOS と Windows のビルドは、リリースのときだけ動かす。
- **月の上限**: 非公開リポジトリでの CI は、月 1,500 分以内に収める。超えそうなら、公開リポジトリにするか、ローカルで検証する。

### 5.2 流れ

1. **毎日**: 本家の最新のリリースタグを取得する。そのタグのリリースがまだなければ、ビルドを始める。
2. **ビルド**: `scripts/prepare-src.mjs` でタグを取り出し、scriptgo と `go build` を順に実行する。Pi のソースへのパッチを置くディレクトリが存在しないことも、CI で検査する。
3. **失敗したとき**: 変換できなかった書き方、知らない組み込み関数、変わった依存を一覧にして、Issue を立てる。直すのは scriptgo、束縛のどちらかで、Pi 側は直さない。scriptgo の汎用の機能で直せるものは、scriptgo に入れる。変わった依存は、PiG がその版を移植済みなら写し直し、そうでなければ AI の作業にする。
4. **テスト**: 本家の Node 版と Go 版の比較テストを流し、サイズと RSS の上限を確かめる。全部通ったらリリースする。
5. **PiG への追従**: 毎週、PiG の main を取得して、次の 2 つを調べる。
   - 写したファイルが `SOURCE` の SHA-256 と変わっていないか
   - Pi の lockfile の版に追い付いた依存がないか

   見つかったものは Issue にする。写し直しは PR にし、比較テストが通ったものだけを取り込む。

## 6. フェーズ

### フェーズ 0: 実現できるかの調査

1. tui パッケージを scriptgo で変換し、未対応の書き方を減らす。生成したコードのマシンコードを、PiG の対応するパッケージと比べる。
2. Pi 1.7.0 の全パッケージで、型付きになる値と `rt.Value` になる値の割合を数える。
3. 正規表現の `u` と `v` のフラグ（51 か所）、後読み（3 か所）が `regexp2` で動くか確かめる。
- **続けるかどうかの基準**: tui パッケージのマシンコードが、PiG の対応するパッケージの 2 倍以内であること。満たさなければ中止して報告する。

2026-11-29 の時点で、tui パッケージの 858 個のトップレベルの文のうち 302 個が、未対応の書き方で止まる（`scripts/scan.mjs 1.7.0 tui`）。多いのは、省略できる引数（41）、正規表現（34 と、`test` などのメソッド）、`Set`（17）、オプショナルチェーン（16）である。

### フェーズ 1: tui と依存

PiG の `marked`、`get-east-asian-width`、`Intl.Segmenter` の実装を写して束縛にし、tui パッケージを Go でビルドする。

### フェーズ 2: 残りの依存

§3.3 の対応表に沿って、依存を写すか AI で変換する。どの依存も、Node 版と比べるテストを通す。

### フェーズ 3: Pi を最後まで動かす

`--version`、`-p`（偽の LLM サーバーを使う）、RPC、TUI、比較テスト 51 ケースを通す。サイズと RSS を測る。Lambda の計測は `../pi-runtime-research/lambda/` を使う。

### フェーズ 4: 本家への自動追従

§5 の CI を作り、1.5.0 から 1.7.0 の各版を、パッチなしでビルドして比べる。

## 7. 未決定のこと

1. **拡張の実行時読み込み（jiti）**: 次の 3 つから選ぶ。
   - goja を内蔵して、JS として動かす
   - PiG と同じく、拡張を Node の子プロセスで動かす。拡張を使うときだけ Node が要る
   - 対応しない
2. **SDK の扱い**: `openai`、`@anthropic-ai/sdk`、`@google/genai` の SDK の API を、PiG の各プロバイダの実装から組み立てられるか（§3.3 の要確認）。
3. **リモート**: リポジトリを GitHub に置くか、置くなら公開か非公開か。非公開なら §5.1 の上限を守る。

## 8. リスク

| リスク | 影響 | 対策 |
|---|---|---|
| 型が当てにならない箇所が多く、`rt.Value` が増える | コードが膨らみ、遅くなる | フェーズ 0 の 2 で割合を数える。scriptgo の型の規則を、プログラム自身の注釈を最大限信じる方向で調整する |
| Pi が scriptgo の汎用の機能では扱えない書き方を使う | パッチなしで変換できない | 書き方を一般化して scriptgo に足す。足せないものは中止基準に照らして判断する |
| PiG の移植が、Pi の依存の版より遅れる | 写せる依存が減り、AI の作業が増える | 版が一致しない依存だけを AI で変換し、PiG が追い付いたら写しに戻す |
| PiG の実装が PiG の内部の型や関数に依存している | 一部だけを写せない | 写す単位を、依存するパッケージごとにする。`internal/jsstring` などの土台も一緒に写す |
| PiG が作業を止めるか、ライセンスを変える | 新しい版を写せなくなる | 写したファイルは `deps/` に固定してあるので、使い続けられる。新しい版は AI の変換に切り替える |
