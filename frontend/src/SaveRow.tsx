import { t } from "./i18n.ts";

// SaveRow ends a form: Save, which submits it unless onSave does the saving, and Cancel.
export function SaveRow({ busy, onSave, onCancel }: { busy?: boolean; onSave?: () => void; onCancel: () => void }) {
  return (
    <div className="row">
      <button type={onSave ? "button" : "submit"} className="primary" disabled={busy} onClick={onSave}>
        {t("common.save")}
      </button>
      <button type="button" onClick={onCancel}>
        {t("common.cancel")}
      </button>
    </div>
  );
}
