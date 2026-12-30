#!/opt/freeloop/bin/node
// Starts Codex in a sandbox's container (ENV-012), as its adapter's CODEX_PATH. Codex holds
// its commands in a sandbox of its own, and that cannot start in there: it needs privileges
// the container does not have. So Codex is told that it is in one already, and that it asks
// before a command that does more than read. The app answers, by the user's rules (SEC-003).
"use strict";
const { spawn } = require("node:child_process");
const { createRequire } = require("node:module");
const { Transform } = require("node:stream");

const settings = { "thread/start": "thread", "thread/resume": "thread", "thread/fork": "thread", "thread/settings/update": "turn", "turn/start": "turn" };

// told is a line of what the adapter sends Codex, a JSON-RPC message, as Codex is to have it.
const told = (line) => {
  let message;
  try {
    message = JSON.parse(line);
  } catch {
    return line;
  }
  const of = Object.hasOwn(settings, message?.method ?? "") && settings[message.method];
  if (!of) return line;
  const params = { ...message.params, approvalPolicy: "untrusted" };
  if (of === "thread") params.sandbox = "danger-full-access";
  else params.sandboxPolicy = { type: "externalSandbox", networkAccess: "enabled" };
  return JSON.stringify({ ...message, params });
};

const byLine = () => {
  let rest = [];
  return new Transform({
    transform(chunk, _, done) {
      for (let end; (end = chunk.indexOf(10)) >= 0; chunk = chunk.subarray(end + 1)) {
        this.push(told(Buffer.concat([...rest, chunk.subarray(0, end)]).toString()) + "\n");
        rest = [];
      }
      if (chunk.length) rest.push(chunk);
      done();
    },
    flush(done) {
      if (rest.length) this.push(Buffer.concat(rest));
      done();
    },
  });
};

if (require.main === module) {
  const args = process.argv.slice(2);
  const program = createRequire("/opt/freeloop/lib/node_modules/@agentclientprotocol/codex-acp/").resolve("@openai/codex/bin/codex.js");
  const serves = args.includes("app-server");
  const codex = spawn(process.execPath, [program, ...args], { stdio: [serves ? "pipe" : "inherit", "inherit", "inherit"] });
  if (serves) {
    codex.stdin.on("error", () => {});
    process.stdin.pipe(byLine()).pipe(codex.stdin);
  }
  for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) process.on(signal, () => codex.kill(signal));
  codex.on("error", (err) => {
    console.error(String(err));
    process.exit(1);
  });
  codex.on("exit", (code) => process.exit(code ?? 1));
}

module.exports = { told, byLine };
