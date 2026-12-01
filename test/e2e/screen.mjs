// usage: node screen.mjs RAW XTERM_PKG_DIR  -> prints the 120x40 screen after RAW
import { createRequire } from "node:module";
import fs from "node:fs";
const require = createRequire(process.argv[3] + "/package.json");
const { Terminal } = require("@xterm/headless");
const term = new Terminal({ cols: 120, rows: 40, allowProposedApi: true });
term.write(fs.readFileSync(process.argv[2]), () => {
	const b = term.buffer.active;
	const lines = [];
	for (let i = 0; i < term.rows; i++) lines.push((b.getLine(b.viewportY + i)?.translateToString(true) ?? "").trimEnd());
	console.log(lines.join("\n"));
});
