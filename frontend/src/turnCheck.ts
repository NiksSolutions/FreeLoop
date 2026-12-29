import { t, type PlainKey } from "./i18n.ts";

// What a project's check after a turn (HRN-024) says, the same for the window and the
// phone. Pure, so turnCheck.test.ts covers it.

// checkOver reports that nothing follows a check: it is not running, and its failure has
// not sent the agent back to work.
export function checkOver(data: unknown): boolean {
  const d = (data ?? {}) as { status?: string; sent?: string };
  return d.status !== "running" && d.sent !== "round";
}

// VIA_AGENT marks what an agent told a subagent of its own, in that one's session (HRN-025).
export const VIA_AGENT = "agent";

// The messages an agent gets that no user wrote, by their mark. The app's are its report
// of helpers, a failed check, and to go on after a limit of the agent's account (WFL-005).
const SENT: Record<string, PlainKey> = {
  helpers: "session.item.fromHelpers",
  check: "session.item.fromCheck",
  limit: "session.item.fromLimit",
  [VIA_AGENT]: "session.item.fromAgent",
};

// fromApp reports a message that is not the user's.
export function fromApp(via: string | undefined): boolean {
  return Object.hasOwn(SENT, via ?? "");
}

// sentByApp says what such a message is, "" for the user's own.
export function sentByApp(via: string | undefined): string {
  return fromApp(via) ? t(SENT[via!]) : "";
}

export interface CheckFacts {
  status: string;
  // How many failures went back to the agent before this check, and how many may.
  round: number;
  rounds: number;
  // How a failure went to the agent: "round", as the app's message, "message", with one
  // that was waiting, or "". held is what kept it back, a budget or an account's limit.
  sent: string;
  held: string;
}

const TITLES: Record<string, PlainKey> = {
  running: "session.check.running",
  passed: "session.check.passed",
  failed: "session.check.failed",
  timeout: "session.check.timeout",
  error: "session.check.error",
  stopped: "session.check.stopped",
  interrupted: "session.check.interrupted",
};

// lastRound reports a failure after the last round, which nobody is sent.
const lastRound = (c: CheckFacts) => c.status === "failed" && !c.sent && c.rounds > 0 && c.round >= c.rounds;

export function checkTitle(c: CheckFacts): string {
  return t(lastRound(c) ? "session.check.stillFails" : (TITLES[c.status] ?? "session.check.failed"));
}

// checkRound says which round a check followed, "" for the one after the user's own turn.
export function checkRound(c: CheckFacts): string {
  return c.round > 0 ? t("session.check.round", { round: c.round, rounds: c.rounds }) : "";
}

// checkFollows says what happens with a failure.
export function checkFollows(c: CheckFacts): string {
  if (c.status !== "failed") return "";
  if (c.sent === "round") return t("session.check.sentBack", { round: c.round + 1, rounds: c.rounds });
  if (c.sent === "message") return t("session.check.sentWithMessage");
  if (c.held) return t("session.check.held", { why: c.held });
  return lastRound(c) ? t("session.check.lastRound") : "";
}
