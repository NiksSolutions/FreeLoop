// What the agent registry's browser shows of each agent (HRN-015). Pure, so
// agentRegistry.test.ts covers it.
import { visibleCommand } from "./a11y.ts";

export type RegistryRow = {
  name: string;
  version: string;
  how?: string;
  package?: string;
  archive?: string;
  sha256?: string;
  command?: string;
  args?: string[] | null;
  env?: Record<string, string | undefined> | null;
  unavailable?: string;
  builtIn: boolean;
  added?: string;
};

// action is what a row offers: an agent that comes with the app or cannot run here
// offers nothing; one added offers an update while the registry has another version,
// and removing it.
export function action(a: RegistryRow): "builtIn" | "unavailable" | "add" | "update" | "added" {
  if (a.builtIn) return "builtIn";
  if (a.added) return a.added !== a.version && !a.unavailable ? "update" : "added";
  return a.unavailable ? "unavailable" : "add";
}

// runs is what adding the agent would run, as the confirmation shows it: the variables
// it sets, then the pinned package, or the program with the download it comes from. A
// stranger wrote all of it, so a word with a space in it is quoted, and a line break or a
// hidden character shows as what it is.
export function runs(a: RegistryRow): { line: string; download?: { archive: string; sha: string } } {
  const word = (s: string) => (/[\s"'\\]/.test(s) || s === "" ? JSON.stringify(s) : s);
  const env = Object.entries(a.env ?? {}).map(([k, v]) => `${k}=${v ? word(v) : ""}`);
  const line = (...program: (string | undefined)[]) => visibleCommand([...env, ...program.filter(Boolean), ...(a.args ?? []).map(word)].join(" "));
  switch (a.how) {
    case "npx":
      return { line: line("npx -y", a.package) };
    case "uvx":
      return { line: line("uvx", a.package) };
    default:
      return { line: line(a.command), download: { archive: visibleCommand(a.archive ?? ""), sha: a.sha256 ?? "" } };
  }
}

// matches says whether a row is one a filter's words find, by name or package.
export function matches(a: RegistryRow & { id: string; description?: string }, words: string): boolean {
  const hay = [a.id, a.name, a.description, a.package].join(" ").toLowerCase();
  return words
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => hay.includes(w));
}
