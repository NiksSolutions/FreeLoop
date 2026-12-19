// What the model sees besides the conversation (NFR-PRIV-003): the records a built-in
// session writes of each kind of model call, made readable. Pure, so
// modelContext.test.ts covers it. Everything here is shown as plain text: the project's
// instructions come from the repository and must never reach the page as markup.
import { t, type PlainKey } from "./i18n.ts";

export interface ToolDef {
  name: string;
  description: string;
  inputSchema?: unknown;
}

export interface ModelContext {
  purpose: string;
  providerId?: string;
  model: string;
  effort?: string;
  system: string;
  tools: ToolDef[];
  sent?: string;
}

export interface PromptSection {
  title: string;
  text: string;
  chars: number;
  // From the repository: the project's AGENTS.md or CLAUDE.md, nested or not.
  fromRepository: boolean;
}

// What each kind of call is for, as catalogue keys: translated where it is shown.
export const PURPOSE_LABEL: Record<string, PlainKey> = {
  turn: "modelSees.purpose.turn",
  compaction: "modelSees.purpose.compaction",
  commit_message: "modelSees.purpose.commitMessage",
  pull_request: "modelSees.purpose.pullRequest",
  handoff: "modelSees.purpose.handoff",
};

// The order the kinds of call are shown in.
export const PURPOSE_ORDER = ["turn", "compaction", "commit_message", "pull_request", "handoff"];

// sections splits a system prompt at its top-level headings ("# Safety"); what comes
// before the first heading is the introduction. A repository's file, between its
// <project_instructions> tags, never splits: a heading of its own would otherwise
// show what follows it without the repository's mark (audit #30). The engine escapes
// a closing tag inside the file, so only the app's own ends the block.
export function sections(system: string): PromptSection[] {
  const out: PromptSection[] = [];
  const repository = (title: string) => /^Project instructions|^Instructions for /.test(title);
  let title = t("modelSees.introduction");
  let lines: string[] = [];
  let inFile = false;
  const flush = () => {
    const text = lines.join("\n").trim();
    if (text) out.push({ title, text, chars: text.length, fromRepository: repository(title) });
  };
  for (const line of system.split("\n")) {
    const heading = inFile ? null : /^# (.+)$/.exec(line);
    if (heading) {
      flush();
      title = heading[1].trim();
      lines = [];
      continue;
    }
    lines.push(line);
    if (inFile) inFile = line !== "</project_instructions>";
    else inFile = repository(title) && /^<project_instructions[\s>]/.test(line);
  }
  flush();
  return out;
}

// tokens is a rough count for a size: about four characters a token.
export function tokens(chars: number): number {
  return Math.round(chars / 4);
}

// sizeText says how big something is, in words.
export function sizeText(chars: number): string {
  return t("modelSees.size", { chars, tokens: tokens(chars) });
}

// latestByPurpose keeps the newest record of each kind of call, in display order, with
// how many records each had.
export function latestByPurpose(records: readonly ModelContext[]): { context: ModelContext; changes: number }[] {
  const latest = new Map<string, { context: ModelContext; changes: number }>();
  for (const r of records) latest.set(r.purpose, { context: r, changes: (latest.get(r.purpose)?.changes ?? 0) + 1 });
  return [...latest.values()].sort((a, b) => order(a.context.purpose) - order(b.context.purpose));
}

function order(purpose: string): number {
  const i = PURPOSE_ORDER.indexOf(purpose);
  return i < 0 ? PURPOSE_ORDER.length : i;
}
