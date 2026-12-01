import http from "node:http";
import fs from "node:fs";
let seq = 0;
const port = Number(process.argv[2] ?? 18080);
const chunk = (delta, finish = null) => ({ id: "c1", object: "chat.completion.chunk", created: 1, model: "mock", choices: [{ index: 0, delta, finish_reason: finish }] });
const usage = { id: "c1", object: "chat.completion.chunk", created: 1, model: "mock", choices: [], usage: { prompt_tokens: 10, completion_tokens: 3, total_tokens: 13 } };
http.createServer((req, res) => {
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", () => {
    if (!req.url.endsWith("/chat/completions")) { res.writeHead(404); return res.end(); }
    const j = JSON.parse(body);
    if (process.env.MOCK_DUMP) fs.writeFileSync(`${process.env.MOCK_DUMP}/req${++seq}.json`, JSON.stringify(j, null, 2));
    const msgs = j.messages;
    const last = msgs[msgs.length - 1];
    const firstUser = msgs.find((m) => m.role === "user");
    const userText = typeof firstUser?.content === "string" ? firstUser.content : JSON.stringify(firstUser?.content ?? "");
    console.error("REQ", msgs.length, "last role", last.role, "tools", (j.tools ?? []).map((t) => t.function.name).join(","));
    res.writeHead(200, { "content-type": "text/event-stream" });
    let events;
    if (userText.includes("TOOL") && last.role !== "tool") {
      events = [
        chunk({ role: "assistant", content: null, tool_calls: [{ index: 0, id: "call_1", type: "function", function: { name: "bash", arguments: "" } }] }),
        chunk({ tool_calls: [{ index: 0, function: { arguments: '{"command":' } }] }),
        chunk({ tool_calls: [{ index: 0, function: { arguments: '"echo tool-output-42"}' } }] }),
        chunk({}, "tool_calls"), usage,
      ];
    } else if (last.role === "tool") {
      const out = typeof last.content === "string" ? last.content : JSON.stringify(last.content);
      events = [chunk({ role: "assistant", content: "Tool said: " + out.trim() }), chunk({}, "stop"), usage];
    } else {
      events = [chunk({ role: "assistant", content: "Hello" }), chunk({ content: " from mock" }), chunk({}, "stop"), usage];
    }
    for (const e of events) res.write(`data: ${JSON.stringify(e)}\n\n`);
    res.end("data: [DONE]\n\n");
  });
}).listen(port, () => console.error("mock listening", port));
