// A stand-in for the models of the agents in TestAgentsInTheSandbox, run in the sandbox's
// container: node standin.js <port> <log>. Asked with a tool that runs commands, it has the
// agent run the one after "RUN " in the user's last message, and then says "done". It logs
// each request's path, the start of its credentials and the command it answered with.
"use strict";
const fs = require("node:fs");
const http = require("node:http");
const [port, log] = process.argv.slice(2);

const usage = { input_tokens: 10, output_tokens: 5 };
let answers = 0;
const id = (kind) => `${kind}_${process.pid}_${++answers}`;
// command is the one to run, unless the last to run has its result among the messages.
const command = (messages, isResult) => {
  const asked = /RUN ((?:[^"\\]|\\.)*?) END/g;
  const at = messages.findLastIndex((m) => JSON.stringify(m).search(asked) >= 0);
  if (at < 0 || messages.slice(at + 1).some(isResult)) return undefined;
  return JSON.parse(`"${[...JSON.stringify(messages[at]).matchAll(asked)].pop()[1]}"`);
};

// Each answers one way of asking a model: what to send for a command to run, or for none.
const anthropic = (body, run) => {
  const block = run ? { type: "tool_use", id: id("toolu"), name: run.tool, input: {} } : { type: "text", text: "" };
  const delta = run ? { type: "input_json_delta", partial_json: JSON.stringify({ command: run.command, description: "Do it" }) } : { type: "text_delta", text: "done" };
  const message = { id: id("msg"), type: "message", role: "assistant", model: body.model, content: [], stop_reason: null, usage };
  return [
    { type: "message_start", message },
    { type: "content_block_start", index: 0, content_block: block },
    { type: "content_block_delta", index: 0, delta },
    { type: "content_block_stop", index: 0 },
    { type: "message_delta", delta: { stop_reason: run ? "tool_use" : "end_turn" }, usage: { output_tokens: 5 } },
    { type: "message_stop" },
  ];
};
const responses = (body, run) => {
  const args = run && (run.tool === "exec_command" ? { cmd: run.command } : { command: run.command });
  const item = run
    ? { type: "function_call", id: id("fc"), call_id: id("call"), status: "completed", name: run.tool, arguments: JSON.stringify(args) }
    : { type: "message", id: id("msg"), role: "assistant", status: "completed", content: [{ type: "output_text", text: "done", annotations: [] }] };
  const response = id("resp");
  const counted = { input_tokens: 1, output_tokens: 1, total_tokens: 2, input_tokens_details: { cached_tokens: 0 }, output_tokens_details: { reasoning_tokens: 0 } };
  return [
    { type: "response.created", response: { id: response, status: "in_progress", output: [] } },
    { type: "response.output_item.done", output_index: 0, item },
    { type: "response.completed", response: { id: response, object: "response", status: "completed", model: "stand-in", output: [item], usage: counted } },
  ];
};
const gemini = (body, run) => {
  const part = run ? { functionCall: { name: run.tool, args: { command: run.command, description: "Do it" } } } : { text: "done" };
  return [{ candidates: [{ content: { role: "model", parts: [part] }, finishReason: "STOP", index: 0 }], usageMetadata: { promptTokenCount: 1, candidatesTokenCount: 1, totalTokenCount: 2 } }];
};
const chat = (body, run) => {
  const call = run && { index: 0, id: id("call"), type: "function", function: { name: run.tool, arguments: JSON.stringify({ command: run.command, description: "Do it" }) } };
  const chunk = (delta, finish) => ({ id: "c", object: "chat.completion.chunk", created: 1, model: "stand-in", choices: [{ index: 0, delta, finish_reason: finish }] });
  return [chunk(run ? { role: "assistant", tool_calls: [call] } : { role: "assistant", content: "done" }, null), chunk({}, run ? "tool_calls" : "stop"), "[DONE]"];
};

const ways = [
  // The tools it is offered, the conversation, what a tool's result in it is, and how it is
  // answered.
  { path: /\/messages$/, tools: (b) => (b.tools ?? []).map((t) => t.name), messages: (b) => b.messages, result: (m) => JSON.stringify(m).includes('"tool_result"'), answer: anthropic },
  { path: /\/responses$/, tools: (b) => (b.tools ?? []).map((t) => t.name), messages: (b) => b.input, result: (m) => /_call_output$/.test(m.type ?? ""), answer: responses },
  { path: /[gG]enerateContent/, tools: (b) => (b.tools ?? []).flatMap((t) => (t.functionDeclarations ?? []).map((f) => f.name)), messages: (b) => b.contents, result: (m) => JSON.stringify(m).includes("functionResponse"), answer: gemini },
  { path: /\/chat\/completions$/, tools: (b) => (b.tools ?? []).map((t) => t.function?.name), messages: (b) => b.messages, result: (m) => m.role === "tool", answer: chat },
];
const shells = ["Bash", "exec_command", "shell_command", "shell", "run_shell_command", "bash"];

http
  .createServer((req, res) => {
    const parts = [];
    req.on("data", (d) => parts.push(d));
    req.on("end", () => {
      const path = req.url.split("?")[0];
      const key = req.headers.authorization ?? req.headers["x-api-key"] ?? req.headers["x-goog-api-key"] ?? "";
      fs.appendFileSync(log, `${req.method} ${path} ${key.slice(0, 40)}\n`);
      let body = {};
      try {
        body = JSON.parse(Buffer.concat(parts).toString() || "{}");
      } catch {}
      const json = (code, what) => (res.writeHead(code, { "content-type": "application/json" }), res.end(JSON.stringify(what)));
      if (/count_?[tT]okens/.test(path)) return json(200, { input_tokens: 10, totalTokens: 10 });
      if (/\/models$/.test(path)) return json(200, { data: [{ id: "stand-in", object: "model" }], models: [] });
      const way = req.method === "POST" && ways.find((w) => w.path.test(path.replace(/:stream/, ":")));
      if (!way) return json(404, { error: { message: "the stand-in has no " + path } });
      const tool = way.tools(body).find((n) => shells.includes(n));
      const line = tool && command(way.messages(body) ?? [], way.result);
      const search = (body.tools ?? []).find((t) => t.type === "web_search");
      if (tool) fs.appendFileSync(log, `  ${tool}: ${line ?? "none"}${search ? " " + JSON.stringify(search) : ""}\n`);
      const events = way.answer(body, line && { tool, command: line });
      res.writeHead(200, { "content-type": "text/event-stream" });
      for (const e of events) res.write((e.type ? `event: ${e.type}\n` : "") + `data: ${typeof e === "string" ? e : JSON.stringify(e)}\n\n`);
      res.end();
    });
  })
  .on("upgrade", (req, socket) => socket.end("HTTP/1.1 426 Upgrade Required\r\n\r\n"))
  .listen(Number(port), "127.0.0.1", () => console.log("up"));
