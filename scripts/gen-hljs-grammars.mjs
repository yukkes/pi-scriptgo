#!/usr/bin/env node
// Generates the highlight.js grammar snapshots deps/pig/hljs embeds, from the
// Pi checkout in .work/pi-<version>, with PiG's own generator
// (.work/PiG/automation/gen/generate-highlight-grammars.mjs).
//
//   node scripts/gen-hljs-grammars.mjs [version]
//
// That generator reads a built Pi package (dist/utils/syntax-highlight.js);
// a checkout has only the TypeScript source, so a stand-in package root
// re-exports src/utils/syntax-highlight.ts, which Node runs with its types
// stripped. Its node_modules links the checkout's, so the generator and Pi
// share one highlight.js instance. Both snapshots are written as gzip: PiG
// stores the full one as zstd, a decoder pi-scriptgo would otherwise not link.
import { execFileSync } from "node:child_process";
import { mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { pathToFileURL } from "node:url";

const root = join(dirname(new URL(import.meta.url).pathname), "..");
const version = process.argv[2] ?? "1.8.0";
const pi = join(root, ".work", `pi-${version}`);
const out = join(root, "deps", "pig", "hljs");
const gen = join(root, ".work", "PiG", "automation", "gen");

const stand = join(root, ".work", "hljs-root");
rmSync(stand, { recursive: true, force: true });
mkdirSync(join(stand, "dist", "utils"), { recursive: true });
writeFileSync(join(stand, "package.json"), readFileSync(join(pi, "packages", "coding-agent", "package.json")));
symlinkSync(join(pi, "node_modules"), join(stand, "node_modules"));
const src = pathToFileURL(join(pi, "packages", "coding-agent", "src", "utils", "syntax-highlight.ts")).href;
writeFileSync(join(stand, "dist", "utils", "syntax-highlight.js"), `export * from ${JSON.stringify(src)};\n`);

const allJSON = join(stand, "grammars_all.json");
execFileSync("node", ["--no-warnings", join(gen, "generate-highlight-grammars.mjs"), stand, out, allJSON], { stdio: "inherit" });
const { writeGzipText } = await import(pathToFileURL(join(gen, "write-gzip-text.mjs")).href);
writeGzipText(join(out, "grammars_all.json.gz"), readFileSync(allJSON, "utf8"));
rmSync(stand, { recursive: true, force: true });
console.log(`hljs grammars for pi ${version} -> deps/pig/hljs`);
