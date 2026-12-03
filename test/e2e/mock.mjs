// Mock LLM server for the E2E tests. It speaks four wire protocols:
//
//   POST /v1/chat/completions                       openai-completions
//   POST /v1/responses                              openai-responses
//   POST /v1/messages                               anthropic-messages
//   POST /v1beta/models/<id>:streamGenerateContent  google-generative-ai
//
// The reply is chosen from the first user message, the same way for every
// protocol (see plan()), so one scenario can run against each API:
//
//   SCRIPT:<name>  a scripted sequence of tool calls (scripts below), one per
//                  turn, then "done: <last tool result>"
//   TOOL           one bash call, then "Tool said: <result>"
//   THINK          a thinking block, then text
//   ECHO <text>    replies with <text>
//   MARKDOWN       markdown with headings, a list, a table and highlighted
//                  code blocks
//   ERROR<status>  an HTTP error with that status (e.g. ERROR400)
//   anything else  "Hello from mock"
//
// MOCK_DUMP=<dir> writes each request body to <dir>/reqN.json.
import http from "node:http";
import fs from "node:fs";

const port = Number(process.argv[2] ?? 18080);
let seq = 0;

const scripts = {
	fs: [
		{ name: "write", args: { path: "notes.txt", content: "alpha\nbeta\ngamma\n" } },
		{ name: "read", args: { path: "notes.txt" } },
		{ name: "edit", args: { path: "notes.txt", edits: [{ oldText: "beta", newText: "BETA" }] } },
		{ name: "read", args: { path: "notes.txt", offset: 2, limit: 1 } },
		{ name: "ls", args: { path: "." } },
	],
	errors: [
		{ name: "read", args: { path: "missing.txt" } },
		{ name: "edit", args: { path: "seed.txt", edits: [{ oldText: "nope", newText: "x" }] } },
		{ name: "bash", args: { command: "echo out; echo err >&2; exit 3" } },
		{ name: "nosuchtool", args: {} },
	],
	multi: [[
		{ name: "bash", args: { command: "echo one" } },
		{ name: "bash", args: { command: "echo two" } },
	]],
	big: [
		{ name: "bash", args: { command: "seq 1 3000" } },
		{ name: "read", args: { path: "seed.txt" } },
	],
	ext: [
		{ name: "greet", args: { who: "Pi" } },
	],
	hello: [
		{ name: "hello", args: { name: "Pi" } },
	],
	todo: [
		{ name: "todo", args: { action: "add", text: "ship it" } },
		{ name: "todo", args: { action: "list" } },
	],
	read_seed: [
		{ name: "read", args: { path: "seed.txt" } },
	],
};

function plan(userText, toolResults) {
	const n = toolResults.length;
	const last = n ? toolResults[n - 1] : "";
	const m = /ERROR(\d{3})/.exec(userText);
	if (m) return { status: Number(m[1]) };
	const s = /SCRIPT:(\w+)/.exec(userText);
	if (s && scripts[s[1]]) {
		// A turn is one assistant message; count assistant turns that called tools.
		const steps = scripts[s[1]];
		const turn = toolTurns;
		if (turn < steps.length) {
			const step = steps[turn];
			return { tools: (Array.isArray(step) ? step : [step]).map((t, i) => ({ ...t, id: `call_${turn + 1}_${i + 1}` })) };
		}
		return { text: "done: " + last.trim().slice(0, 200) };
	}
	if (userText.includes("TOOL")) {
		if (n === 0) return { tools: [{ id: "call_1", name: "bash", args: { command: "echo tool-output-42" } }] };
		return { text: "Tool said: " + last.trim() };
	}
	if (userText.includes("THINK")) return { thinking: "Let me ponder this.", text: "Thought about it." };
	if (userText.includes("MARKDOWN")) return { text: MARKDOWN };
	if (userText.startsWith("ECHO ")) return { text: "echo: " + userText.slice(5) };
	return { text: "Hello from mock" };
}
const MARKDOWN = [
	"# Title",
	"",
	"Some **bold**, *italic* and `inline code`, then a [link](https://example.com).",
	"",
	"- one",
	"- two",
	"  1. nested",
	"",
	"| a | b |",
	"|---|---|",
	"| 1 | 2 |",
	"",
	"```ts",
	"const answer: number = 42; // comment",
	'function greet(name: string) { return `hi ${name}`; }',
	"```",
	"",
	"```python",
	'def f(x):\n    """doc"""\n    return x * 2',
	"```",
	"",
	"```yaml",
	"key: value # note",
	"list: [1, true, 'x']",
	"```",
	"",
	"```html",
	'<div class="a">hi &amp; <b>bye</b></div>',
	"```",
	"",
	"```diff",
	"- old line",
	"+ new line",
	"```",
	"",
	"> quoted",
	"",
	"Markdown done.",
].join("\n");
let toolTurns = 0;

const textOf = (c) =>
	typeof c === "string" ? c : Array.isArray(c) ? c.map((p) => p.text ?? p.output ?? (p.content !== undefined ? textOf(p.content) : "")).join("") : c == null ? "" : JSON.stringify(c);

// ---- request parsing per protocol --------------------------------------------

// The plan follows the current prompt: the last user prompt and the turns
// after it. Earlier prompts of a continued session do not count.
const sinceLastPrompt = (list, isPrompt) => {
	let i = list.length - 1;
	while (i > 0 && !isPrompt(list[i])) i--;
	return list.slice(Math.max(i, 0));
};

function parseCompletions(j) {
	const msgs = sinceLastPrompt(j.messages, (m) => m.role === "user");
	toolTurns = msgs.filter((m) => m.role === "assistant" && m.tool_calls?.length).length;
	return { userText: textOf(msgs[0]?.content), toolResults: msgs.filter((m) => m.role === "tool").map((m) => textOf(m.content)) };
}
function parseResponses(j) {
	const input = sinceLastPrompt(j.input ?? [], (m) => m.role === "user");
	const calls = input.filter((m) => m.type === "function_call");
	toolTurns = new Set(calls.map((c) => c.call_id.split("_")[1])).size;
	const user = input.find((m) => m.role === "user");
	return { userText: textOf(user?.content), toolResults: input.filter((m) => m.type === "function_call_output").map((m) => textOf(m.output)) };
}
function parseAnthropic(j) {
	const isPrompt = (m) => m.role === "user" && !(Array.isArray(m.content) && m.content.some((b) => b.type === "tool_result"));
	const msgs = sinceLastPrompt(j.messages, isPrompt);
	const results = [];
	for (const m of msgs) if (Array.isArray(m.content)) for (const b of m.content) if (b.type === "tool_result") results.push(textOf(b.content));
	toolTurns = msgs.filter((m) => m.role === "assistant" && Array.isArray(m.content) && m.content.some((b) => b.type === "tool_use")).length;
	return { userText: textOf(msgs.find(isPrompt)?.content), toolResults: results };
}
function parseGoogle(j) {
	const isPrompt = (c) => c.role === "user" && !(c.parts ?? []).some((p) => p.functionResponse);
	const contents = sinceLastPrompt(j.contents, isPrompt);
	const results = [];
	for (const c of contents) for (const p of c.parts ?? []) if (p.functionResponse) results.push(textOf(p.functionResponse.response?.output ?? p.functionResponse.response?.error ?? p.functionResponse.response));
	toolTurns = contents.filter((c) => c.role === "model" && c.parts?.some((p) => p.functionCall)).length;
	return { userText: textOf(contents.find(isPrompt)?.parts), toolResults: results };
}

// ---- response encoding per protocol ------------------------------------------

// Events are written one at a time, EVENT_GAP_MS apart, as a real server
// streams them: each one reaches the client in its own read, so how far
// a client's consumer has got when the next event arrives does not depend
// on how many events one read happened to contain.
const EVENT_GAP_MS = Number(process.env.MOCK_EVENT_GAP_MS ?? 10);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function sse(res, events, named, tail = "") {
	res.writeHead(200, { "content-type": "text/event-stream" });
	res.flushHeaders();
	await sleep(EVENT_GAP_MS);
	for (const e of events) {
		res.write((named ? `event: ${e.type}\n` : "") + `data: ${JSON.stringify(e)}\n\n`);
		await sleep(EVENT_GAP_MS);
	}
	res.end(tail);
}

function encodeCompletions(res, p) {
	const c = (delta, finish = null) => ({ id: "c1", object: "chat.completion.chunk", created: 1, model: "mock", choices: [{ index: 0, delta, finish_reason: finish }] });
	const ev = [];
	if (p.thinking) ev.push(c({ role: "assistant", content: null, reasoning_content: p.thinking }));
	if (p.text) {
		const half = Math.ceil(p.text.length / 2);
		ev.push(c({ role: "assistant", content: p.text.slice(0, half) }), c({ content: p.text.slice(half) }));
	}
	(p.tools ?? []).forEach((t, i) => {
		const a = JSON.stringify(t.args);
		ev.push(c({ role: "assistant", content: null, tool_calls: [{ index: i, id: t.id, type: "function", function: { name: t.name, arguments: "" } }] }));
		ev.push(c({ tool_calls: [{ index: i, function: { arguments: a.slice(0, 5) } }] }), c({ tool_calls: [{ index: i, function: { arguments: a.slice(5) } }] }));
	});
	ev.push(c({}, p.tools ? "tool_calls" : "stop"));
	ev.push({ id: "c1", object: "chat.completion.chunk", created: 1, model: "mock", choices: [], usage: { prompt_tokens: 10, completion_tokens: 3, total_tokens: 13 } });
	sse(res, ev, false, "data: [DONE]\n\n");
}

function encodeResponses(res, p) {
	const ev = [];
	let sn = 0;
	const push = (e) => ev.push({ ...e, sequence_number: sn++ });
	push({ type: "response.created", response: { id: "resp_1", object: "response", status: "in_progress", output: [] } });
	let oi = 0;
	if (p.thinking) {
		const id = "rs_1";
		push({ type: "response.output_item.added", output_index: oi, item: { type: "reasoning", id, summary: [] } });
		push({ type: "response.reasoning_summary_part.added", item_id: id, output_index: oi, summary_index: 0, part: { type: "summary_text", text: "" } });
		push({ type: "response.reasoning_summary_text.delta", item_id: id, output_index: oi, summary_index: 0, delta: p.thinking });
		push({ type: "response.reasoning_summary_text.done", item_id: id, output_index: oi, summary_index: 0, text: p.thinking });
		push({ type: "response.output_item.done", output_index: oi, item: { type: "reasoning", id, summary: [{ type: "summary_text", text: p.thinking }] } });
		oi++;
	}
	if (p.text) {
		const id = "msg_1";
		push({ type: "response.output_item.added", output_index: oi, item: { type: "message", id, role: "assistant", status: "in_progress", content: [] } });
		push({ type: "response.content_part.added", item_id: id, output_index: oi, content_index: 0, part: { type: "output_text", text: "", annotations: [] } });
		const half = Math.ceil(p.text.length / 2);
		push({ type: "response.output_text.delta", item_id: id, output_index: oi, content_index: 0, delta: p.text.slice(0, half) });
		push({ type: "response.output_text.delta", item_id: id, output_index: oi, content_index: 0, delta: p.text.slice(half) });
		push({ type: "response.output_text.done", item_id: id, output_index: oi, content_index: 0, text: p.text });
		push({ type: "response.output_item.done", output_index: oi, item: { type: "message", id, role: "assistant", status: "completed", content: [{ type: "output_text", text: p.text, annotations: [] }] } });
		oi++;
	}
	for (const t of p.tools ?? []) {
		const a = JSON.stringify(t.args);
		const id = "fc_" + t.id;
		push({ type: "response.output_item.added", output_index: oi, item: { type: "function_call", id, call_id: t.id, name: t.name, arguments: "", status: "in_progress" } });
		push({ type: "response.function_call_arguments.delta", item_id: id, output_index: oi, delta: a });
		push({ type: "response.function_call_arguments.done", item_id: id, output_index: oi, arguments: a });
		push({ type: "response.output_item.done", output_index: oi, item: { type: "function_call", id, call_id: t.id, name: t.name, arguments: a, status: "completed" } });
		oi++;
	}
	push({ type: "response.completed", response: { id: "resp_1", object: "response", status: "completed", output: [], usage: { input_tokens: 10, output_tokens: 3, total_tokens: 13, input_tokens_details: { cached_tokens: 0 }, output_tokens_details: { reasoning_tokens: 0 } } } });
	sse(res, ev, true);
}

function encodeAnthropic(res, p) {
	const ev = [{ type: "message_start", message: { id: "msg_1", type: "message", role: "assistant", model: "mock", content: [], stop_reason: null, stop_sequence: null, usage: { input_tokens: 10, output_tokens: 1 } } }];
	let i = 0;
	if (p.thinking) {
		ev.push({ type: "content_block_start", index: i, content_block: { type: "thinking", thinking: "", signature: "" } });
		ev.push({ type: "content_block_delta", index: i, delta: { type: "thinking_delta", thinking: p.thinking } });
		ev.push({ type: "content_block_delta", index: i, delta: { type: "signature_delta", signature: "sig123" } });
		ev.push({ type: "content_block_stop", index: i++ });
	}
	if (p.text) {
		const half = Math.ceil(p.text.length / 2);
		ev.push({ type: "content_block_start", index: i, content_block: { type: "text", text: "" } });
		ev.push({ type: "content_block_delta", index: i, delta: { type: "text_delta", text: p.text.slice(0, half) } });
		ev.push({ type: "content_block_delta", index: i, delta: { type: "text_delta", text: p.text.slice(half) } });
		ev.push({ type: "content_block_stop", index: i++ });
	}
	for (const t of p.tools ?? []) {
		const a = JSON.stringify(t.args);
		ev.push({ type: "content_block_start", index: i, content_block: { type: "tool_use", id: "toolu_" + t.id, name: t.name, input: {} } });
		ev.push({ type: "content_block_delta", index: i, delta: { type: "input_json_delta", partial_json: a.slice(0, 5) } });
		ev.push({ type: "content_block_delta", index: i, delta: { type: "input_json_delta", partial_json: a.slice(5) } });
		ev.push({ type: "content_block_stop", index: i++ });
	}
	ev.push({ type: "message_delta", delta: { stop_reason: p.tools ? "tool_use" : "end_turn", stop_sequence: null }, usage: { output_tokens: 3 } });
	ev.push({ type: "message_stop" });
	sse(res, ev, true);
}

function encodeGoogle(res, p) {
	const usageMetadata = { promptTokenCount: 10, candidatesTokenCount: 3, totalTokenCount: 13 };
	const chunk = (parts, finishReason) => ({ candidates: [{ content: { role: "model", parts }, index: 0, ...(finishReason && { finishReason }) }], usageMetadata, modelVersion: "mock" });
	const ev = [];
	if (p.thinking) ev.push(chunk([{ text: p.thinking, thought: true }]));
	if (p.text) {
		const half = Math.ceil(p.text.length / 2);
		ev.push(chunk([{ text: p.text.slice(0, half) }]), chunk([{ text: p.text.slice(half) }]));
	}
	if (p.tools) ev.push(chunk(p.tools.map((t) => ({ functionCall: { id: t.id, name: t.name, args: t.args } }))));
	ev.push(chunk([], "STOP"));
	sse(res, ev, false);
}

const routes = [
	[/\/chat\/completions$/, parseCompletions, encodeCompletions],
	[/\/responses$/, parseResponses, encodeResponses],
	[/\/messages$/, parseAnthropic, encodeAnthropic],
	[/:streamGenerateContent/, parseGoogle, encodeGoogle],
];

http
	.createServer((req, res) => {
		let body = "";
		req.on("data", (c) => (body += c));
		req.on("end", () => {
			const url = req.url.split("?")[0];
			const route = req.method === "POST" && routes.find(([re]) => re.test(url));
			if (!route) {
				res.writeHead(404);
				return res.end();
			}
			const j = JSON.parse(body);
			if (process.env.MOCK_DUMP) fs.writeFileSync(`${process.env.MOCK_DUMP}/req${++seq}.json`, JSON.stringify({ path: url, body: j }, null, 2));
			const p = plan(...Object.values(route[1](j)));
			if (p.status) {
				res.writeHead(p.status, { "content-type": "application/json" });
				return res.end(JSON.stringify({ error: { message: `mock error ${p.status}`, type: "invalid_request_error", code: String(p.status) } }));
			}
			route[2](res, p);
		});
	})
	.listen(port, "127.0.0.1", () => console.error("mock listening", port));
