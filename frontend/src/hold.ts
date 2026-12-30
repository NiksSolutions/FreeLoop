import type { SessionHold } from "./api.ts";
import { t, type PlainKey } from "./i18n.ts";

// What holds a session (GUI-058), in words: its mark in the sidebar and header, and what
// the mark opens. The engine says which it is (heldBy); a session with nothing around it
// has no mark.

export interface HoldLook {
  icon: "box" | "alert" | "server";
  tone: "ok" | "warn" | "plain";
  label: PlainKey;
  title: PlainKey;
}

const LOOKS: Record<string, HoldLook> = {
  sandbox: { icon: "box", tone: "ok", label: "hold.sandbox", title: "hold.sandboxTitle" },
  outside: { icon: "alert", tone: "warn", label: "hold.outside", title: "hold.outsideTitle" },
  container: { icon: "box", tone: "ok", label: "hold.container", title: "hold.containerTitle" },
  remote: { icon: "server", tone: "plain", label: "hold.remote", title: "hold.remoteTitle" },
};

// holdLook is how a session held by by is marked, or null for one that is not, a word a
// newer engine may send included.
export function holdLook(by: string | undefined): HoldLook | null {
  return Object.hasOwn(LOOKS, by ?? "") ? LOOKS[by!] : null;
}

// holdLines says what h lets the session do, one sentence a line. agent is the name of an
// agent that runs its commands itself, or "" for the app's own.
export function holdLines(h: SessionHold, agent: string): string[] {
  const lines: string[] = [];
  if (h.by === "sandbox" && h.container) {
    const more = [...(h.read ?? []), ...(h.write ?? [])];
    lines.push(agent ? t("hold.boxAgent", { agent }) : t("hold.boxCommands"));
    lines.push(more.length > 0 ? t("hold.boxSeesAlso", { folders: more.join(", ") }) : t("hold.boxSees"));
    if ((h.write ?? []).length > 0) lines.push(t("hold.boxWrites", { folders: (h.write ?? []).join(", ") }));
    lines.push(h.network === "none" ? t("hold.boxNoNetwork") : t("hold.boxHosts", { hosts: (h.hosts ?? []).join(", ") }));
    lines.push(t("hold.boxAsks"), agent ? t("hold.boxServers") : t("hold.boxNoServers"));
  } else if (h.by === "sandbox") {
    const folders = h.write ?? [];
    lines.push(folders.length > 0 ? t("hold.writeAlso", { folders: folders.join(", ") }) : t("hold.write"));
    if (h.network === "none") lines.push(t("hold.networkNone"));
    else if (h.network === "hosts") lines.push(t("hold.networkHosts", { hosts: (h.hosts ?? []).join(", ") }));
    else lines.push(t("hold.networkLocal"));
    lines.push(t("hold.leaving"), t("hold.notCovered"));
  } else if (h.by === "outside") {
    lines.push(t("hold.outsideWhy", { agent }), t("hold.outsideNew"));
  } else if (h.by === "container") {
    lines.push(t("hold.containerSees"), t("hold.containerNetwork"));
  } else if (h.by === "remote") {
    lines.push(t("hold.remoteRuns", { host: h.host }));
  } else {
    lines.push(t("hold.nothing"));
  }
  if (h.changed) lines.push(t("hold.changed"));
  return lines;
}
