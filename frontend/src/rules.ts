// The forms that add a rule (SEC-002): the tools they offer, and the rule a filled-in
// form stands for.
import type { MCPServerInfo, Rule } from "./api.ts";

export const RULE_TOOLS = ["shell", "write_file", "edit_file", "read_file", "list_dir", "glob", "grep", "*"];

// Every MCP tool is named mcp__<server>__<tool>. A form's menu holds the start of the
// names it means: this for any server's tools, and more of it for one server's.
export const ANY_MCP = "mcp__";

export const serverTools = (id: string): string => `${ANY_MCP}${id}__`;

export const isMCP = (tool: string): boolean => tool.startsWith(ANY_MCP);

// toolName is the name typed for one of tool's, or a pattern of names: a tool of the
// server chosen, or, for any server's, one written with its server or without. Written in
// full it is taken as it stands. A character an MCP tool's name has as _ becomes one, or
// the rule would match nothing.
export function toolName(tool: string, typed: string): string {
  const name = typed.trim().replace(/[^\w\-*?[\]^\\]/g, "_");
  if (isMCP(name)) return name;
  const ofAnyServer = tool === ANY_MCP && name !== "" && name !== "*" && !name.includes("__");
  return tool + (ofAnyServer ? "*__" : "") + (name || "*");
}

// toolHints are the names to suggest after tool, of the servers that have run.
export function toolHints(servers: Pick<MCPServerInfo, "toolNames">[], tool: string): string[] {
  return servers
    .flatMap((s) => s.toolNames ?? [])
    .filter((name) => name.startsWith(tool))
    .map((name) => name.slice(tool.length))
    .sort();
}

// plainStar tells a rule whose command has a * that stands only for itself, as the engine
// reads one that is not a word of its own at the end (Rule.PlainStar): git push* stops no
// push. prefix is what to write with " *" after it instead, where the star hangs on a plain
// word; empty for one that may be about files (rm -rf /*) or stands elsewhere.
export function plainStar({ command, literal }: Pick<Rule, "command" | "literal">): { prefix: string } | null {
  const words = (command ?? "").trim().split(/\s+/);
  const isPrefix = words.at(-1) === "*";
  const text = (isPrefix ? words.slice(0, -1) : words).join(" ");
  if (literal || !text.includes("*")) return null;
  const hanging = isPrefix ? null : /^([^*]* )?([\w-]*\w):?\*$/.exec(text);
  return { prefix: hanging ? (hanging[1] ?? "") + hanging[2] : "" };
}

export interface RuleForm {
  effect: string;
  tool: string;
  // A command for shell, a tool's name for an MCP server's, a path for any other.
  pattern: string;
  scope: string;
  // Its rule was sent, and nothing was changed since.
  sent?: boolean;
}

// emptyIsAny says for which tools an empty box is a rule for every call, as the box then
// says itself. Never for commands, nor for any tool, whose calls are commands too: those
// name what they are about. brief is the form in the session's panel, which offers it for
// an MCP server's tools alone.
export function emptyIsAny(tool: string, brief = false): boolean {
  return isMCP(tool) || (!brief && tool !== "shell" && tool !== "*");
}

// mayAdd says whether a form's rule can be added as it stands. Once sent, not until the
// form is changed: adding a rule empties the box, so Enter pressed twice on git log *
// also allowed every command.
export function mayAdd(form: RuleForm, brief = false): boolean {
  return !form.sent && (form.pattern.trim() !== "" || emptyIsAny(form.tool, brief));
}

// afterAdding is the form once its rule was saved: empty for the next one, unless what is
// in the box was typed since.
export function afterAdding(now: RuleForm, saved: RuleForm): RuleForm {
  return now.pattern === saved.pattern ? { ...now, pattern: "", sent: true } : now;
}

export function newRule(form: RuleForm): Rule {
  const pattern = form.pattern.trim();
  const mcp = isMCP(form.tool);
  return {
    effect: form.effect,
    tool: mcp ? toolName(form.tool, pattern) : form.tool,
    command: form.tool === "shell" ? pattern : "",
    path: form.tool === "shell" || mcp ? "" : pattern,
    scope: form.scope,
    source: "",
  } as unknown as Rule;
}
