import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

// Node calls a run that found no test a success (NFR-REL-003).
test("a run of these tests that finds none fails", () => {
  // Without this one the run would take itself for a file of the run it is started from.
  const { NODE_TEST_CONTEXT: _, ...env } = process.env;
  const run = spawnSync(process.execPath, ["--test", "--test-reporter=../scripts/nodetest-annotate.mjs", "'src/**/*.test.ts'"], {
    cwd: fileURLToPath(new URL("../", import.meta.url)),
    env,
    encoding: "utf8",
  });
  assert.equal(run.status, 1, run.stderr);
  assert.match(run.stdout, /No test ran/);
});
