#!/usr/bin/env node
// Synchronizes pinned pure-Go dependency implementations from .work/PiG into
// deps/ with PiG's LICENSE and a deps/SOURCE manifest (commit + SHA-256).
//
// Usage: node scripts/sync-pig.mjs
import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { copyFileSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";

const root = join(dirname(new URL(import.meta.url).pathname), "..");
const pigDir = join(root, ".work", "PiG");
const depsDir = join(root, "deps");

const commit = execFileSync("git", ["-C", pigDir, "rev-parse", "HEAD"], { encoding: "utf8" }).trim();
const manifest = [`# Synced from https://github.com/MichaelKinsy/PiG`, `commit: ${commit}`, ""];

function sha256(buf) {
	return createHash("sha256").update(buf).digest("hex");
}

function rewriteImports(src) {
	return src
		.replaceAll('"github.com/MichaelKinsy/PiG/internal/', '"pi-scriptgo/deps/pig/')
		.replaceAll('"github.com/MichaelKinsy/PiG/tui/widthx"', '"pi-scriptgo/deps/pig/widthx"')
		.replaceAll('"github.com/MichaelKinsy/PiG/durable/core/jv"', '"pi-scriptgo/deps/pig/jv"')
		.replaceAll('"github.com/MichaelKinsy/PiG/extensions/sdk/json"', '"pi-scriptgo/deps/pig/sdkjson"')
		.replaceAll('"github.com/MichaelKinsy/PiG/schema/formats/internal/idna"', '"pi-scriptgo/deps/pig/schema/formats/idna"')
		.replaceAll('"github.com/MichaelKinsy/PiG/schema/internal/ecmaregex"', '"pi-scriptgo/deps/pig/schema/ecmaregex"')
		.replaceAll('"github.com/MichaelKinsy/PiG/schema/formats"', '"pi-scriptgo/deps/pig/schema/formats"')
		.replaceAll('"github.com/MichaelKinsy/PiG/schema"', '"pi-scriptgo/deps/pig/schema"');
}

function syncFile(relSrc, relDst, transform = (s) => s) {
	const srcPath = join(pigDir, relSrc);
	const dstPath = join(depsDir, relDst);
	mkdirSync(dirname(dstPath), { recursive: true });
	const raw = readFileSync(srcPath);
	const out = transform(raw.toString("utf8"));
	writeFileSync(dstPath, out);
	manifest.push(`${sha256(raw)}  ${relSrc}  ->  deps/${relDst}`);
}

function syncGoDir(relSrcDir, relDstDir, skip = new Set(), transform = (s) => s) {
	const fullSrc = join(pigDir, relSrcDir);
	for (const entry of readdirSync(fullSrc).sort()) {
		if (!entry.endsWith(".go") || entry.endsWith("_test.go") || skip.has(entry)) continue;
		syncFile(join(relSrcDir, entry), join(relDstDir, entry), (s) => transform(rewriteImports(s)));
	}
}

// Clean previously synced PiG files.
rmSync(join(depsDir, "pig"), { recursive: true, force: true });
mkdirSync(depsDir, { recursive: true });

// 1. PiG LICENSE (MIT)
copyFileSync(join(pigDir, "LICENSE"), join(depsDir, "LICENSE.PiG"));

// 2. Shared PiG base packages
syncGoDir("durable/core/jv", "pig/jv");
syncGoDir("extensions/sdk/json", "pig/sdkjson");
syncGoDir("internal/jsparity", "pig/jsparity");
syncGoDir("internal/jsnumber", "pig/jsnumber");
syncGoDir("internal/jsstring", "pig/jsstring");
syncGoDir("internal/sortx", "pig/sortx");
syncGoDir("internal/lazyregexp", "pig/lazyregexp");
syncGoDir("internal/nodebase64", "pig/nodebase64");
syncGoDir("internal/nodepath", "pig/nodepath");
syncGoDir("internal/nodeurl", "pig/nodeurl");
syncGoDir("internal/jsonwire", "pig/jsonwire");
syncGoDir("internal/chord/chordjson", "pig/chord/chordjson");
syncGoDir("tui/widthx", "pig/widthx");

// 3. Category B pure-Go ports from PiG
syncGoDir("internal/yaml12", "pig/yaml12");
syncGoDir("internal/ignorerules", "pig/ignorerules");
syncGoDir("internal/minimatch", "pig/minimatch");
syncGoDir("internal/nodesemver", "pig/nodesemver");
syncGoDir("internal/jsdiff", "pig/jsdiff");
syncGoDir("internal/mermaid", "pig/mermaid");
syncGoDir("schema/internal/ecmaregex", "pig/schema/ecmaregex");
syncGoDir("schema/formats/internal/idna", "pig/schema/formats/idna");
syncGoDir("schema", "pig/schema");
syncGoDir("schema/formats", "pig/schema/formats");
// A schema pattern is an ECMAScript regular expression with the u flag, as
// typebox's UnicodeRegExp makes it (lookaheads included): CompilePattern
// compiles it with PiG's ecmaregex rather than Go's RE2 regexp, and the
// patterns typebox builds itself use ECMAScript syntax (\u{..}, not \x{..}).
syncGoDir("internal/typebox", "pig/typebox", new Set(), (s) => {
	if (!s.includes("*regexp.Regexp") && !s.includes("CompilePattern")) return s;
	s = s
		.replaceAll("*regexp.Regexp", "*ecmaregex.Regexp")
		.replace("regexp.Compile(pattern)", "ecmaregex.Compile(pattern)")
		.replaceAll("[^\\x00-\\x{10FFFF}]", "[^\\u{0}-\\u{10FFFF}]");
	if (!s.includes("ecmaregex.")) return s;
	const code = s.replace(/\/\/.*$/gm, "").replaceAll("ecmaregex.", "");
	if (!/\bregexp\./.test(code)) s = s.replace('\t"regexp"\n', "");
	// Insert the import where gofmt sorts it within the import block.
	const path = '"pi-scriptgo/deps/pig/schema/ecmaregex"';
	return s.replace(/^import \(\n([\s\S]*?)\n\)/m, (_, body) => {
		const lines = body.split("\n");
		const at = lines.findIndex((l) => l.trim() > path);
		lines.splice(at < 0 ? lines.length : at, 0, "\t" + path);
		return "import (\n" + lines.join("\n") + "\n)";
	});
});
syncGoDir("internal/jsarray", "pig/jsarray");

// highlight.js 10.7.3 engine (tui/internal/hljs). Its grammar snapshots are
// regenerated from this Pi release by scripts/gen-hljs-grammars.mjs, both as
// gzip: the full one is not zstd here (no zstd decoder to link).
syncGoDir("tui/internal/hljs", "pig/hljs", new Set(), (s) =>
	s
		.replace("//go:embed grammars_all.json.zst", "//go:embed grammars_all.json.gz")
		.replace(/\t"pi-scriptgo\/deps\/pig\/zstdblob"\n/, "")
		.replaceAll("zstdblob.Decode(allGrammars)", "gunzip(allGrammars)"),
);

// 4. marked 18.0.11 + marked-cjk-friendly 0.1.2 lexer files
const toMarkedPkg = (s) =>
	rewriteImports(s).replace(/^package tui\b/m, "package marked");

syncFile("tui/markdown_marked.go", "marked/pig_marked.go", (s) => {
	const cut = s.indexOf("\n// renderInlineTokens ports");
	const trimmed = cut >= 0 ? s.slice(0, cut) + "\n" : s;
	return toMarkedPkg(trimmed);
});
syncFile("tui/markdown_marked_lexer.go", "marked/pig_marked_lexer.go", toMarkedPkg);
syncFile("tui/markdown_marked_block.go", "marked/pig_marked_block.go", toMarkedPkg);
syncFile("tui/markdown_cjk.go", "marked/pig_cjk.go", toMarkedPkg);
syncFile("tui/markdown_latex.go", "marked/pig_latex_tok.go", (s) => {
	const cut = s.indexOf("\nfunc renderInlineLatex(");
	const trimmed = cut >= 0 ? s.slice(0, cut) + "\n" : s;
	return toMarkedPkg(trimmed).replace(/\t"pi-scriptgo\/deps\/pig\/latex"\n/, "");
});

// 5. hosted-git-info 9.0.3 (coding/source/hostedgit.go)
syncFile("coding/source/hostedgit.go", "hosted-git-info/pig_hostedgit.go", (s) =>
	rewriteImports(s).replace(/^package source\b/m, "package hostedgitinfo"),
);

// 6. jsdiff unified patch (internal/codingagent/tools/unified_patch.go)
syncFile("internal/codingagent/tools/unified_patch.go", "diff/pig_unified_patch.go", (s) => {
	const cutStart = s.indexOf("\n// ─── structuredPatch hunking");
	const header = `package diff\n\nimport (\n\t"strconv"\n\t"strings"\n\n\t"pi-scriptgo/deps/pig/jsdiff"\n)\n`;
	return header + s.slice(cutStart);
});

// 7. partial-json 0.1.7 parser (ai/streaming_json.go)
syncFile("ai/streaming_json.go", "partial-json/pig_partial_json.go", (s) => {
	const cut = s.indexOf("\n// partialJSONParser is partial-json");
	const header = `package partialjson

import (
	"encoding/json"
	"maps"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	sdkjson "pi-scriptgo/deps/pig/sdkjson"
	"pi-scriptgo/deps/pig/jsonwire"
)

type schemaObjectOrder map[string][]string

func schemaPath(parent, segment string) string {
	if parent == "" {
		return segment
	}
	return parent + "/" + segment
}
`;
	let body = s.slice(cut);
	// Remove parseValidJSONObject (depends on jsstring/JsonObject) which we don't need here.
	const pvoStart = body.indexOf("\n// parseValidJSONObject is");
	const pvoEnd = body.indexOf("\n// nonFiniteToNull replaces");
	if (pvoStart >= 0 && pvoEnd > pvoStart) {
		body = body.slice(0, pvoStart) + body.slice(pvoEnd);
	}
	return header + body;
});

writeFileSync(join(depsDir, "SOURCE"), manifest.join("\n") + "\n");
execFileSync("node", [join(root, "scripts", "gen-hljs-grammars.mjs")], { stdio: "inherit" });
console.log(`Synced ${manifest.length - 3} files from PiG@${commit.slice(0, 12)}`);
