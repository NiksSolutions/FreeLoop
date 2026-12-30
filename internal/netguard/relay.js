// FreeLoop's relay: the only way out of a sandbox's container, which has no network of its
// own (ENV-012). It runs in a container beside that one and shares its localhost, where
// programs in the sandbox use it as their proxy. It hands each of their connections to
// FreeLoop, as one HTTP/2 stream on its standard input and output, and decides nothing
// itself: FreeLoop, at the other end, says which hosts can be reached.
//
//   node relay.js <port> [<program> <argument>...]
//
// The program, FreeLoop's watch over the sandbox's folders, runs with it, and the relay ends
// when it does. What it reads comes from FreeLoop. What it prints goes there as the relay's
// own error output, past the connections: nothing that is done with those holds it up.
"use strict";
const { spawn } = require("node:child_process");
const http2 = require("node:http2");
const net = require("node:net");
const { Duplex } = require("node:stream");

const [port, program, ...args] = process.argv.slice(2);
const session = http2.connect("http://freeloop", {
  createConnection: () => Duplex.from({ readable: process.stdin, writable: process.stdout }),
  // In MB: past Node's own 10, a few downloads at once would stop each other.
  maxSessionMemory: 128,
});
// All connections together may have more on the way than as many as there can be have at 64 KB
// each. So those whose programs do not read keep none of the others waiting, nor what the
// program is given.
session.on("connect", () => session.setLocalWindowSize(64 << 20));
session.on("close", () => process.exit(0));
session.on("error", () => process.exit(1));

const relay = net.createServer((conn) => {
  const stream = session.request({ ":method": "POST", ":path": "/" }, { endStream: false });
  conn.on("error", () => stream.close());
  conn.on("close", () => stream.close());
  stream.on("error", () => conn.destroy());
  // Not destroyed: what came last may still be on its way to a program that reads slowly.
  stream.on("close", () => conn.end());
  conn.pipe(stream);
  stream.pipe(conn);
});
const fail = (err) => {
  console.error(err.message);
  process.exit(1);
};
relay.on("error", fail);
relay.listen(Number(port), "127.0.0.1", () => {
  session.request({ ":method": "POST", ":path": "/ready" }).resume();
  if (!program) return;
  const child = spawn(program, args, { stdio: ["pipe", 2, 2] });
  child.on("error", fail);
  child.on("exit", (code) => fail(new Error(`${program} ended (${code})`)));
  child.stdin.on("error", () => {});
  session.request({ ":path": "/given" }).pipe(child.stdin);
});
