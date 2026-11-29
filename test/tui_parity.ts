import {
	Box,
	fuzzyFilter,
	Input,
	Markdown,
	matchesKey,
	parseKey,
	SelectList,
	Text,
	truncateToWidth,
	visibleWidth,
	wrapTextWithAnsi,
} from "../.work/pi-1.7.0/packages/tui/src/index.ts";

const results: Record<string, unknown> = {};

// 1. visibleWidth (ASCII, CJK, emoji, ANSI)
results.visibleWidth = [
	visibleWidth("hello"),
	visibleWidth("日本語テスト"),
	visibleWidth("\x1b[31mred\x1b[0m text"),
	visibleWidth("a\x1b[1;32m世界\x1b[0m!"),
	visibleWidth("👍🏽 ok"),
];

// 2. wrapTextWithAnsi
results.wrap = {
	plain: wrapTextWithAnsi("the quick brown fox jumps over the lazy dog", 15),
	cjk: wrapTextWithAnsi("こんにちは世界、日本語の折り返しテストです。", 12),
	ansi: wrapTextWithAnsi("\x1b[36mhello world from ansi colored text\x1b[0m", 12),
};

// 3. truncateToWidth
results.truncate = [
	truncateToWidth("hello world", 8, "...", false),
	truncateToWidth("hello world", 8, "...", true),
	truncateToWidth("日本語の文字列を切り詰める", 10, "…", false),
	truncateToWidth("\x1b[33mcolored long text\x1b[0m", 10, "...", false),
];

// 4. fuzzyFilter
const items = ["src/tui/markdown.ts", "src/tui/editor.ts", "src/agent/loop.ts", "README.md"];
results.fuzzy = {
	md: fuzzyFilter(items, "md", (s) => s),
	tuiEd: fuzzyFilter(items, "tuied", (s) => s),
};

// 5. keys (parseKey / matchesKey)
results.keys = {
	enter: [parseKey("\r"), matchesKey("\r", "enter")],
	ctrlC: [parseKey("\x03"), matchesKey("\x03", "ctrl+c")],
	up: [parseKey("\x1b[A"), matchesKey("\x1b[A", "up")],
	shiftTab: [parseKey("\x1b[Z"), matchesKey("\x1b[Z", "shift+tab")],
};

// 6. Text + Box rendering
const textComp = new Text("Hello **world** from Pi TUI\nSecond line 日本語", 1, 0);
results.textRender = textComp.render(20);

const box = new Box(1, 1);
box.addChild(new Text("Inside box content", 0, 0));
results.boxRender = box.render(24);

// 7. Input editing & rendering
const input = new Input();
input.handleInput("h");
input.handleInput("i");
input.handleInput("!");
results.inputValue = input.getValue();
results.inputRender = input.render(20);

// 8. SelectList rendering & navigation
const listTheme = {
	selectedPrefix: (s: string) => `> ${s}`,
	selectedText: (s: string) => `[${s}]`,
	description: (s: string) => `(${s})`,
	scrollInfo: (s: string) => `<${s}>`,
	noMatch: (s: string) => `!${s}!`,
};
const selectList = new SelectList(
	[
		{ value: "a", label: "Alpha", description: "first option" },
		{ value: "b", label: "Beta", description: "second option" },
		{ value: "c", label: "Gamma" },
	],
	5,
	listTheme,
);
const selectInitial = selectList.render(40);
selectList.handleInput("\x1b[B"); // down
const selectAfterDown = selectList.render(40);
results.selectList = { initial: selectInitial, afterDown: selectAfterDown };

// 9. Markdown rendering (headings, bold, CJK, lists, blockquote, code block, table)
const mdTheme = {
	heading: (s: string) => `H(${s})`,
	link: (s: string) => `L(${s})`,
	linkUrl: (s: string) => `U(${s})`,
	code: (s: string) => `C(${s})`,
	codeBlock: (s: string) => `CB(${s})`,
	codeBlockBorder: (s: string) => `B(${s})`,
	quote: (s: string) => `Q(${s})`,
	quoteBorder: (s: string) => `QB(${s})`,
	hr: (s: string) => `HR(${s})`,
	listBullet: (s: string) => `LB(${s})`,
	bold: (s: string) => `**${s}**`,
	italic: (s: string) => `*${s}*`,
	strikethrough: (s: string) => `~~${s}~~`,
	underline: (s: string) => `_${s}_`,
};
const mdDoc = [
	"# Title Heading",
	"",
	"Paragraph with **bold**, *italic*, and `inline code`.",
	"",
	"日本語の**強調**テストと[リンク](https://example.com)。",
	"",
	"- item one",
	"- item two",
	"",
	"> A quoted line",
	"",
	"```ts",
	"const x = 1;",
	"```",
].join("\n");
const md = new Markdown(mdDoc, 1, 0, mdTheme);
results.markdown = md.render(50);

console.log(JSON.stringify(results, null, 2));
