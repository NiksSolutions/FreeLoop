import { visibleCommand } from "./a11y.ts";
import { planText } from "./planView.ts";
import type { PermissionOption, ToolItem } from "./transcript.ts";

// What the attention view needs to know about requests (GUI-002, GUI-006), and a row that
// names one. Pure, so attentionview.test.ts covers it.

type Timed = { requestId: string; createdAt?: string | Date };

// oldestFirst lists every waiting request across sessions, longest wait first.
export function oldestFirst<T extends Timed>(perSession: readonly (readonly T[] | null | undefined)[]): T[] {
  const time = (r: T) => new Date(r.createdAt ?? 0).getTime() || 0;
  return perSession.flatMap((rs) => rs ?? []).sort((a, b) => time(a) - time(b));
}

// currentOf is the request the keys act on: the one chosen while it still waits,
// else the longest wait, so answering one moves on without losing the place.
export function currentOf(list: readonly Timed[], chosen: string | null): string | null {
  if (chosen && list.some((r) => r.requestId === chosen)) return chosen;
  return list[0]?.requestId ?? null;
}

export function moved(list: readonly Timed[], current: string | null, by: number): string | null {
  if (list.length === 0) return null;
  const i = list.findIndex((r) => r.requestId === current);
  return list[Math.min(list.length - 1, Math.max(0, (i < 0 ? 0 : i) + by))].requestId;
}

// keyAnswers says whether the current request's card answers an approval key pressed
// on target: only while the card shows (shows, by approvalShows; issue 107), and never
// for a key pressed inside another request's card, such as ⌘↩ in its note, which meant
// that request (security audit, 2026-12-14).
export function keyAnswers(target: unknown, card: unknown, shows: boolean): boolean {
  const home = (target as { closest?: (selector: string) => unknown } | null)?.closest?.(".attention-request") ?? null;
  return shows && (home === null || home === card);
}

// commandSaysAll reports a request whose command is all there is to it, so that its input
// would only say it again. One with a detail may be more than its command: a call goose
// passes on from another agent, whose input can name a file as well. So is one whose input
// sets anything beside the command, whatever the agent calls it: the folder it runs in, or
// a switch that takes it out of the agent's own sandbox.
export function commandSaysAll(req: { command?: string; detail?: string; input?: unknown }): boolean {
  if (!req.command || req.detail) return false;
  if (typeof req.input !== "object") return unset(req.input) || req.input === req.command;
  return Object.entries(req.input ?? {}).every(([name, value]) => COMMAND_WORDS.includes(name) || unset(value));
}

// The line itself, and what the agent says it is for, which sets nothing.
const COMMAND_WORDS = ["command", "description"];

// unset reports a value that asks for nothing, such as a switch that is off.
const unset = (v: unknown) => v === undefined || v === false || v === "" || (typeof v === "object" && Object.keys(v ?? {}).length === 0);

// rowAnswers is what a row may answer that names a waiting call and is not its card: one in
// the Approvals tab, or one in the command palette, which has room for a command of so many
// characters and nothing else. "Allow once" is only for a row that says all it would allow,
// which is a command alone: an edit's change, another tool's arguments, a helper's task, a
// guard hook that failed and a command's way out of the sandbox are on the card. A form is
// sent from its card, with its answers, and a plan is answered only where it reads in full,
// as the engine has it for the phone (DecideOnce).
export function rowAnswers(item: ToolItem, room?: number): { allow?: PermissionOption; deny?: PermissionOption } {
  const p = item.permission;
  if (!p || (p.kind ?? item.toolKind) === "switch_mode" || planText(item) !== null) return {};
  const option = (kind: string) => p.options.find((o) => o.kind === kind);
  const said = commandSaysAll({ command: p.command, detail: p.detail, input: item.input }) && !p.form && !p.hookFailed && !p.leavesSandbox;
  const fits = room === undefined || (!p.paths?.length && visibleCommand(p.command ?? "").length <= room);
  return { allow: said && fits ? option("allow_once") : undefined, deny: option("reject_once") };
}

export type EditPreview = { oldText: string; newText: string };

// editPreview finds the change in a tool call's input, in the spellings the
// built-in harness and agents use, so an edit can be read before it is allowed.
export function editPreview(input: unknown): EditPreview | null {
  if (!input || typeof input !== "object") return null;
  const o = input as Record<string, unknown>;
  const text = (...names: string[]) => {
    for (const n of names) if (typeof o[n] === "string") return o[n] as string;
    return null;
  };
  const after = text("new_string", "new_text", "newText", "newString", "after");
  const before = text("old_string", "old_text", "oldText", "oldString", "before");
  if (after !== null && before !== null) return { oldText: before, newText: after };
  const written = text("content", "contents");
  return written !== null ? { oldText: "", newText: written } : null;
}

// proposedEdit is the change a call proposes, to be read before it is allowed
// (GUI-006): only a call of kind edit, since another tool's content is not a file's.
export function proposedEdit(kind: string | undefined, input: unknown): EditPreview | null {
  return kind === "edit" ? editPreview(input) : null;
}
