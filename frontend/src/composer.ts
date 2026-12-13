import { list, t } from "./i18n.ts";

// What the plug's picker says when it lists no resource (MCP-007). The plug is always
// there, also for adding a server, so the session may use none, or none of its servers
// may run yet: they start with the session's next message.
export interface McpState {
  servers: { id: string; name: string; state: string }[] | null;
  problems: string[] | null;
}

export function resourceNote(mcp: McpState): string {
  const servers = mcp.servers ?? [];
  if (servers.length === 0) return t("composer.resourcePicker.noServers");
  if (!servers.some((s) => s.state === "running")) {
    if (servers.some((s) => s.state === "starting")) return t("composer.resourcePicker.starting");
    return t("composer.resourcePicker.notRunning", { names: list(servers.map((s) => s.name || s.id)) });
  }
  const problems = mcp.problems ?? [];
  if (problems.length) return t("composer.resourcePicker.noneProblems", { problems: problems.join("; ") });
  return t("composer.resourcePicker.none");
}

// The message box's placeholder. An empty box's height does not count its placeholder,
// so a pane the user is not in, where the box is narrow and one line, gets the short
// form, whole.
export function placeholder(running: boolean, inPane: boolean): string {
  if (running) return t(inPane ? "composer.placeholder.queue" : "composer.placeholder.queueShort");
  return t(inPane ? "composer.placeholder" : "composer.placeholder.short");
}

export type TabAction = "history" | "command" | "mention" | "suggestion" | "wait" | "move";

// What the box offers when Tab is pressed: the count of each open list (null for the
// earlier prompts' search when it is closed, "loading" for an @ list whose files are on
// their way) and the grey rest of an earlier prompt.
export interface Offer {
  shift: boolean;
  history: number | null;
  commands: number;
  mention: number | "loading" | null;
  rest: string;
}

// tabAction is what Tab does in the message box (GUI-049): it takes what is offered,
// the entry picked in an open list or the grey rest of an earlier prompt, as Enter or
// → do, and waits for an @ list still loading. Only with nothing offered does it move
// the focus on, so the box never holds the keyboard; Shift+Tab always goes back.
export function tabAction(o: Offer): TabAction {
  if (o.shift) return "move";
  if (o.history !== null) return o.history > 0 ? "history" : "move";
  if (o.commands > 0) return "command";
  if (o.mention === "loading") return "wait";
  if (o.mention !== null) return o.mention > 0 ? "mention" : "move";
  return o.rest ? "suggestion" : "move";
}

// A list item's start: its indent, then a dash, star or plus, or a number with a dot
// or bracket, and a checkbox if it has one.
const LIST_ITEM = /^(\s*)(?:([-*+])|(\d{1,9})([.)]))( +)(\[[ xX]\] +)?/;

// What a new line in a list changes: the text from `from` to `to` becomes `insert`,
// and the caret goes after it.
export interface ListEdit {
  from: number;
  to: number;
  insert: string;
}

// continueList is what a new line does at the end of a list item, as in a Markdown
// editor: the next line starts with the same marker, a number one higher and a
// checkbox unticked. A new line on an item still empty ends the list instead, taking
// the marker away. Null where the caret's line is no list item, where the caret is
// inside the marker, or with text selected: the box makes its own new line there.
export function continueList(text: string, start: number, end: number): ListEdit | null {
  if (start !== end) return null;
  const lineStart = text.lastIndexOf("\n", start - 1) + 1;
  const nextBreak = text.indexOf("\n", start);
  const lineEnd = nextBreak < 0 ? text.length : nextBreak;
  const m = LIST_ITEM.exec(text.slice(lineStart, lineEnd));
  if (!m) return null;
  const [marker, indent, bullet, number, closer, space, box] = m;
  if (start < lineStart + marker.length) return null;
  if (lineStart + marker.length === lineEnd) return { from: lineStart, to: lineEnd, insert: "" };
  const next = bullet ?? `${Number(number) + 1}${closer}`;
  return { from: start, to: start, insert: `\n${indent}${next}${space}${box ? "[ ] " : ""}` };
}
