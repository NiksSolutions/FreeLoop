import type { CSSProperties } from "react";
import { t } from "./i18n.ts";
import { sourceColor, type Source } from "./source.ts";

// SourceMark is the chip that says what a session runs on (GUI-034): the picture the user
// chose, else two letters in an outline, both in the source's colour, drawn as the line
// icons are.
export default function SourceMark({ source, detail }: { source: Source; detail?: string }) {
  const name = t("marks.provider", { name: source.name }) + (detail ? ` · ${detail}` : "");
  return (
    <span className={source.icon ? "source-mark source-mark-picture" : "source-mark"} role="img" aria-label={name} title={name} style={{ "--source": sourceColor(source.slot) } as CSSProperties}>
      {source.icon ? <img src={source.icon} alt="" draggable={false} /> : <span aria-hidden="true">{source.letters}</span>}
    </span>
  );
}
