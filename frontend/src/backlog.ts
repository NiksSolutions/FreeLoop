// A workflow's backlog on the Board (WFL-004): what is wrong with an issue, and how many
// can run, said in words. Pure, so backlog.test.ts covers it.
import { t } from "./i18n.ts";

export interface BacklogItem {
  id: string;
  title: string;
  // The file's path in the project, for hovering over its card.
  path?: string;
  state: string;
  type: string;
  waitsOn: string[] | null;
  cycle?: boolean;
  problem?: string;
}

// typeLabel says who does an issue: an agent unattended, or a person.
export function typeLabel(it: BacklogItem): string {
  return t(it.type === "afk" ? "backlog.type.afk" : "backlog.type.human");
}

// trouble says only what is wrong with an issue's place in the backlog: a cycle, or a file
// the app cannot read. What it waits on is in the card's meta line.
export function trouble(it: BacklogItem): string {
  return [it.cycle && t("backlog.cycle"), it.problem && t("backlog.unreadable", { problem: it.problem })].filter(Boolean).join(" · ");
}

// counts sums up a backlog for its heading: how many AFK issues are ready to run,
// and how many are open in all.
export function counts(items: BacklogItem[] | null): { open: number; afkReady: number } {
  const list = items ?? [];
  return {
    open: list.filter((i) => i.state !== "done").length,
    afkReady: list.filter((i) => i.state === "ready" && i.type === "afk" && !i.problem).length,
  };
}
