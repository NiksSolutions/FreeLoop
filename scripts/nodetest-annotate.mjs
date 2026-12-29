// A second reporter for the frontend's `node --test` (NFR-REL-003), beside Node's own. A run
// that found no test fails: Node calls it a success, and so CI's Windows job was green for
// seven weeks without running one, since cmd.exe takes single quotes as part of a pattern.
// On GitHub the tests that failed become annotations too, as scripts/gotest-annotate.sh makes
// Go's: anyone can read those, where the job's log needs the repository's admin.
import { relative } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("..", import.meta.url));

// A workflow command ends at its line and % starts an escape in it; a property ends at a
// colon or a comma as well.
const text = (s) => s.replace(/%/g, "%25").replace(/\r/g, "").replace(/\n/g, "%0A");
const property = (s) => text(s).replace(/:/g, "%3A").replace(/,/g, "%2C");

function annotation({ name, file, line, details }, stderr) {
  // A file that broke off before its tests says why on stderr only.
  const why = details.error?.cause instanceof Error ? String(details.error.cause) : stderr || details.error?.message;
  const said = `${name}\n${why}`.split("\n").slice(0, 14).join("\n").slice(0, 2000);
  const at = file ? `,file=${property(relative(root, file).replaceAll("\\", "/"))},line=${line ?? 1}` : "";
  return `::error title=Interface test${at}::${text(said)}\n`;
}

export default async function* annotate(source) {
  const onGitHub = process.env.GITHUB_ACTIONS === "true";
  const stderr = new Map();
  let ran = 0;
  let named = 0;
  for await (const { type, data } of source) {
    if (type === "test:stderr") stderr.set(data.file, (stderr.get(data.file) ?? "") + data.message);
    if (type !== "test:pass" && type !== "test:fail") continue;
    ran++;
    // GitHub shows ten of a step. A test that failed for one inside it is named by that one.
    if (type === "test:fail" && onGitHub && named < 10 && data.details.error?.failureType !== "subtestsFailed") {
      named++;
      yield annotation(data, stderr.get(data.file));
    }
  }
  if (ran > 0) return;
  process.exitCode = 1;
  yield `${onGitHub ? "::error title=Interface tests::" : ""}No test ran: no file matches the pattern\n`;
}
