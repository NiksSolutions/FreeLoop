// Makes /opt/freeloop/agent, which starts the agent of a sandbox's image (ENV-012): the
// program that npx would start for the package. node agent.js <package>
"use strict";
const fs = require("node:fs");
const path = require("node:path");

const name = process.argv[2];
const dir = path.join("/opt/freeloop/lib/node_modules", name);
const { bin } = JSON.parse(fs.readFileSync(path.join(dir, "package.json"), "utf8"));
const own = name.split("/").pop();
const bins = typeof bin === "string" ? { [own]: bin } : (bin ?? {});
const files = new Set(Object.values(bins));
const file = bins[own] ?? (files.size === 1 ? [...files][0] : undefined);
if (!file) {
  console.error(`${name} names no program to start`);
  process.exit(1);
}
const program = path.join(dir, file);
const first = fs.readFileSync(program).subarray(0, 100).toString("latin1").split("\n")[0];
// On the Node.js it was installed with, whichever one the image has for the project.
const node = /^#!.*\bnode\b/.test(first) ? "/opt/freeloop/bin/node " : "";
fs.writeFileSync("/opt/freeloop/agent", `#!/bin/sh\nexec ${node}'${program}' "$@"\n`, { mode: 0o755 });
