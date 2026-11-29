#!/usr/bin/env node
// Counts, per kind, the constructs scriptgo does not translate yet in one Pi
// package.
//
//   node scripts/scan.mjs <version> <package>     e.g. 1.7.0 tui
//
// scriptgo is found at $SCRIPTGO, or built from the sibling ../scriptgo.
import { execFileSync } from "node:child_process";
import { readdirSync, statSync } from "node:fs";
import { dirname, join } from "node:path";

const root = join(dirname(new URL(import.meta.url).pathname), "..");
const [version, pkg] = process.argv.slice(2);
if (!version || !pkg) {
  console.error("usage: scan.mjs <version> <package>");
  process.exit(1);
}

function scriptgo() {
  if (process.env.SCRIPTGO) return process.env.SCRIPTGO;
  const repo = join(root, "..", "scriptgo");
  const bin = join(repo, ".work", "bin", "scriptgo");
  execFileSync("go", ["build", "-o", bin, "./gen/cmd/scriptgo"], { cwd: repo, stdio: "inherit" });
  return bin;
}

function sources(dir) {
  const out = [];
  for (const entry of readdirSync(dir)) {
    const path = join(dir, entry);
    if (statSync(path).isDirectory()) out.push(...sources(path));
    else if (/\.(c|m)?ts$/.test(entry) && !/\.d\.(c|m)?ts$/.test(entry) && !/\.test\.(c|m)?ts$/.test(entry)) out.push(path);
  }
  return out;
}

const src = join(root, ".work", `pi-${version}`, "packages", pkg, "src");
const files = sources(src).sort();
const report = JSON.parse(execFileSync(scriptgo(), ["scan", ...files], { encoding: "utf8", maxBuffer: 64 << 20 }));
console.log(`${pkg}: ${report.files} files, ${report.topLevelStatements} top-level statements, ${report.blockedUnits} blocked`);
for (const { kind, count } of report.byKind) console.log(`${String(count).padStart(5)}  ${kind}`);
