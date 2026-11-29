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
		.replaceAll('"github.com/MichaelKinsy/PiG/tui/widthx"', '"pi-scriptgo/deps/pig/widthx"');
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

function syncGoDir(relSrcDir, relDstDir, skip = new Set()) {
	const fullSrc = join(pigDir, relSrcDir);
	for (const entry of readdirSync(fullSrc).sort()) {
		if (!entry.endsWith(".go") || entry.endsWith("_test.go") || skip.has(entry)) continue;
		syncFile(join(relSrcDir, entry), join(relDstDir, entry), rewriteImports);
	}
}

// Clean previously synced PiG files.
rmSync(join(depsDir, "pig"), { recursive: true, force: true });
mkdirSync(depsDir, { recursive: true });

// 1. PiG LICENSE (MIT)
copyFileSync(join(pigDir, "LICENSE"), join(depsDir, "LICENSE.PiG"));

// 2. Shared PiG base packages used by widthx & marked
syncGoDir("internal/jsstring", "pig/jsstring", new Set(["jsstring.go", "own_keys.go", "stringify.go", "surrogate_json.go"]));
syncFile("internal/jsstring/jsstring.go", "pig/jsstring/jsstring.go", (s) => {
	const cut = s.indexOf("\n// ToFixed ");
	const trimmed = cut >= 0 ? s.slice(0, cut) + "\n" : s;
	return trimmed.replace(/import \([\s\S]*?\)\n/, 'import "strings"\n');
});
syncGoDir("internal/sortx", "pig/sortx");
syncGoDir("internal/lazyregexp", "pig/lazyregexp");
syncGoDir("tui/widthx", "pig/widthx");

// 3. marked 18.0.11 + marked-cjk-friendly 0.1.2 lexer files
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
	return toMarkedPkg(trimmed)
		.replace(/\t"pi-scriptgo\/deps\/pig\/latex"\n/, "");
});

writeFileSync(join(depsDir, "SOURCE"), manifest.join("\n") + "\n");
console.log(`Synced ${manifest.length - 3} files from PiG@${commit.slice(0, 12)}`);
