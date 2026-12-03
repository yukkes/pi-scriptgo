#!/usr/bin/env node
// Checks out a Pi release tag, unmodified, into .work/pi-<version>.
//
//   node scripts/prepare-src.mjs 1.7.0 [--node-modules <dir>]
//
// No patch is applied: pi-scriptgo follows Pi mechanically. The dependencies'
// declaration files come from `npm ci` when npm is available, or from an
// existing install of the same release passed with --node-modules.
import { execFileSync } from "node:child_process";
import { existsSync, rmSync, symlinkSync } from "node:fs";
import { dirname, join, resolve } from "node:path";

const root = join(dirname(new URL(import.meta.url).pathname), "..");
const args = process.argv.slice(2);
const version = args[0];
if (!version) {
  console.error("usage: prepare-src.mjs <version> [--node-modules <dir>]");
  process.exit(1);
}
const flag = args.indexOf("--node-modules");
const nodeModules = flag >= 0 ? resolve(args[flag + 1]) : null;
const target = join(root, ".work", `pi-${version}`);
const repo = process.env.PI_REPO ?? "https://github.com/earendil-works/pi";

rmSync(target, { recursive: true, force: true });
execFileSync("git", ["-c", "advice.detachedHead=false", "clone", "--quiet", "--depth", "1", "--branch", `v${version}`, repo, target], {
  stdio: "inherit",
});
const commit = execFileSync("git", ["-C", target, "rev-parse", "HEAD"], { encoding: "utf8" }).trim();
console.log(`pi ${version} at ${commit}`);

if (nodeModules) {
  if (!existsSync(nodeModules)) throw new Error(`${nodeModules} does not exist`);
  symlinkSync(nodeModules, join(target, "node_modules"));
  console.log(`node_modules -> ${nodeModules}`);
} else {
  execFileSync("npm", ["ci", "--ignore-scripts"], { cwd: target, stdio: "inherit" });
}

// The Node side of the upstream tests resolves @earendil-works/pi-schema
// through its package entry (dist/), which vitest aliases to no source file:
// build it, or every test that reaches pi-ai's validation fails to load.
execFileSync(join(target, "node_modules/.bin/tsc"), ["-p", "tsconfig.build.json"], {
  cwd: join(target, "packages/schema"),
  stdio: "inherit",
});
