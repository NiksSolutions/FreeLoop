import { useEffect, useState } from "react";
import { EngineService } from "./api.ts";
import { keptPicture, readPicture } from "./images.ts";
import { t } from "./i18n.ts";
import PictureViewer from "./PictureViewer.tsx";

// The pictures a user message carried (SES-015), loaded from the session's
// attachments once and kept for the rest of the app's run (images.ts). They are
// the user's own files; nothing a model writes is ever shown as an image.

export default function AttachedImages({ sid, images }: { sid: string; images: { name: string; mimeType: string }[] }) {
  const [, setLoaded] = useState(0);
  // Those that could not be read, for as long as this view is shown; the next one tries again.
  const [missing, setMissing] = useState<ReadonlySet<string>>(() => new Set());
  // The picture shown over the whole window (PictureViewer), which takes the focus
  // and gives it back on closing.
  const [open, setOpen] = useState<string | null>(null);
  useEffect(() => {
    let live = true;
    for (const img of images) {
      const key = `${sid}/${img.name}`;
      if (keptPicture(key)) continue;
      readPicture(key, () => EngineService.Attachment(sid, img.name))
        .then(() => live && setLoaded((n) => n + 1))
        .catch(() => live && setMissing((m) => new Set(m).add(key)));
    }
    return () => {
      live = false;
    };
  }, [sid, images]);
  return (
    <div className="msg-pictures">
      {images.map((img, i) => {
        const key = `${sid}/${img.name}`;
        const src = keptPicture(key);
        if (!src && missing.has(key)) return <span key={img.name} className="muted">{t("transcript.picture.missing")}</span>;
        if (!src) return <span key={img.name} className="msg-picture msg-picture-loading" aria-label={t("transcript.picture.loading")} />;
        return (
          <button key={img.name} className="msg-picture" onClick={() => setOpen(src)} aria-label={t("transcript.picture.show", { number: i + 1 })}>
            <img src={src} alt={t("transcript.picture.alt", { number: i + 1 })} />
          </button>
        );
      })}
      {open && <PictureViewer src={open} alt={t("transcript.picture.full")} onClose={() => setOpen(null)} />}
    </div>
  );
}
