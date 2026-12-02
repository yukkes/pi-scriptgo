// usage: node screen.mjs RAW XTERM_PKG_DIR  -> prints the 120x40 screen after RAW
// The text comes first, then each line's style runs (colors and attributes)
// after a "--- styles ---" line, so screens compare in color too.
import { createRequire } from "node:module";
import fs from "node:fs";
const require = createRequire(process.argv[3] + "/package.json");
const { Terminal } = require("@xterm/headless");
const term = new Terminal({ cols: 120, rows: 40, allowProposedApi: true });

function style(cell) {
	const color = (mode, v) => (mode === 0 ? "-" : mode === 16777216 ? "#" + v.toString(16).padStart(6, "0") : String(v));
	const flags = [
		cell.isBold() && "b",
		cell.isDim() && "d",
		cell.isItalic() && "i",
		cell.isUnderline() && "u",
		cell.isInverse() && "r",
		cell.isStrikethrough() && "s",
	]
		.filter(Boolean)
		.join("");
	return `${color(cell.getFgColorMode(), cell.getFgColor())}/${color(cell.getBgColorMode(), cell.getBgColor())}${flags ? "/" + flags : ""}`;
}

term.write(fs.readFileSync(process.argv[2]), () => {
	const b = term.buffer.active;
	const lines = [];
	const styles = [];
	const cell = b.getNullCell();
	for (let i = 0; i < term.rows; i++) {
		const line = b.getLine(b.viewportY + i);
		lines.push((line?.translateToString(true) ?? "").trimEnd());
		if (!line) continue;
		const runs = [];
		let last = "-/-";
		for (let x = 0; x < term.cols; x++) {
			line.getCell(x, cell);
			const s = style(cell);
			if (s !== last) {
				runs.push(`${x}:${s}`);
				last = s;
			}
		}
		if (runs.length) styles.push(`${i}: ${runs.join(" ")}`);
	}
	console.log(lines.join("\n"));
	console.log("--- styles ---");
	console.log(styles.join("\n"));
});
