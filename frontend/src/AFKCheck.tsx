import { visibleCommand } from "./a11y.ts";
import { checkRounds } from "./afk.ts";
import type { AFKPlan } from "./api.ts";
import { t } from "./i18n.ts";

// AFKCheck says in a run's dialog which check decides when an issue is done (HRN-024). A
// project without one is offered its own commands, none of them chosen: the one the user
// chooses becomes the project's check when the run starts. One that waits for approval is
// the plan's problem, said above.
export default function AFKCheck({ plan, chosen, onChoose }: { plan: AFKPlan; chosen: string; onChoose: (command: string) => void }) {
  const command = plan.check.effective.command;
  const offers = plan.checkOffers ?? [];
  if (command) {
    return (
      <p className="afk-check">
        {t("afk.dialog.check")} <code>{visibleCommand(command)}</code> <span className="muted">{checkRounds(plan.check)}</span>
      </p>
    );
  }
  if (plan.problem) return null;
  if (offers.length === 0) return <p className="muted afk-check">{t("afk.dialog.checkNothing")}</p>;
  return (
    <fieldset className="afk-commands afk-check">
      <legend>{t("afk.dialog.check")}</legend>
      <p className="muted">{t("afk.dialog.checkHint")}</p>
      <label className="row">
        <input type="radio" name="afk-check" checked={chosen === ""} onChange={() => onChoose("")} />
        <span>{t("afk.dialog.checkNone")}</span>
      </label>
      {offers.map((c) => (
        <label key={c} className="row">
          <input type="radio" name="afk-check" checked={chosen === c} onChange={() => onChoose(c)} />
          <code>{visibleCommand(c)}</code>
        </label>
      ))}
    </fieldset>
  );
}
