import { memo, useEffect, useEffectEvent, useMemo, useState, type ReactElement } from "react";
import { EngineService, type FileEntry, type FileView, type Session } from "./api.ts";
import type { FileChange } from "./transcript.ts";
import { relative } from "./paths.ts";
import { unsavedFiles } from "./docEdits.ts";
import OpenFile from "./OpenFile.tsx";
import { t } from "./i18n.ts";
import { ChevronIcon } from "./icons.tsx";

// FilesPanel is the Files tab of the right panel (GUI-013): a tree of the
// session's folder with the files the agent edited, those git reports as
// changed and those the user has not saved (GUI-057) marked; a file opens
// beside it (OpenFile.tsx), or in the user's own editor. A panel too narrow
// for both shows one at a time, the tree until a file is chosen and then the
// file with a way back: side by side at the panel's usual width, the tree cut
// names short and the file showed thirty characters of a line.

interface Props {
  session: Session;
  // Changes the git state event, so the changed marks refresh.
  gitKey: string;
  agentEdits: FileChange[];
  onError: (err: unknown) => void;
  // The language, so that its change draws the tab again.
  locale: string;
}

export default memo(function FilesPanel({ session, gitKey, agentEdits, onError }: Props) {
  const root = session.worktree || session.projectRoot;
  const [folders, setFolders] = useState<Record<string, FileEntry[]>>({});
  // A folder can be named "constructor" or "__proto__", which any plain object has.
  const opened = (rel: string) => (Object.hasOwn(folders, rel) ? folders[rel] : undefined);
  const [open, setOpen] = useState<Set<string>>(new Set([""]));
  // The file chosen, and a count: choosing one again opens it afresh.
  const [view, setView] = useState<{ file: FileView; n: number } | null>(null);
  const [unsaved, setUnsaved] = useState(() => new Set(unsavedFiles(session.id)));
  // In a narrow panel: the tree, or the file chosen from it.
  const [listing, setListing] = useState(true);
  const [gitChanged, setGitChanged] = useState<string[]>([]);

  const load = (rel: string) =>
    EngineService.ListFolder(session.id, rel)
      .then((list) => setFolders((f) => ({ ...f, [rel]: list ?? [] })))
      .catch(onError);
  // The open folders reload when the agent changes something; closed ones
  // are forgotten, so they load afresh when opened again.
  const reloadOpen = useEffectEvent(() => {
    setFolders((f) => Object.fromEntries(Object.entries(f).filter(([rel]) => open.has(rel))));
    for (const rel of open) load(rel);
  });
  useEffect(() => {
    reloadOpen();
    EngineService.Changes(session.id)
      .then((c) => setGitChanged(c.repo && !c.blocked ? (c.files ?? []).map((f) => f.path) : []))
      .catch(() => setGitChanged([]));
  }, [session.id, gitKey]);

  const edited = useMemo(() => new Set(agentEdits.map((c) => relative(c.path, root))), [agentEdits, root]);
  const changed = useMemo(() => new Set(gitChanged), [gitChanged]);
  // A folder is marked when something inside it changed.
  const marked = (path: string, dir: boolean) => {
    if (!dir) return unsaved.has(path) ? "unsaved" : edited.has(path) ? "agent" : changed.has(path) ? "git" : "";
    const prefix = path + "/";
    for (const p of unsaved) if (p.startsWith(prefix)) return "unsaved";
    for (const p of edited) if (p.startsWith(prefix)) return "agent";
    for (const p of changed) if (p.startsWith(prefix)) return "git";
    return "";
  };

  const toggle = (rel: string) => {
    const next = new Set(open);
    if (next.has(rel)) next.delete(rel);
    else {
      next.add(rel);
      if (!opened(rel)) load(rel);
    }
    setOpen(next);
  };
  const show = (rel: string) =>
    EngineService.ViewFile(session.id, rel)
      .then((file) => {
        setView((was) => ({ file, n: (was?.n ?? 0) + 1 }));
        setListing(false);
      })
      .catch(onError);

  const markTitle = { unsaved: t("files.notSaved"), agent: t("files.changedByAgent"), git: t("files.changedSinceCommit") };
  const markName = { unsaved: t("files.mark.unsaved"), agent: t("files.mark.agent"), git: t("files.mark.git") };
  const tree = (rel: string, depth: number): ReactElement[] =>
    (opened(rel) ?? []).flatMap((f) => {
      const mark = marked(f.path, f.isDir);
      const row = (
        <li key={f.path}>
          <button
            className={`file-row ${mark ? `file-${mark}` : ""} ${view?.file.path === f.path ? "file-on" : ""}`}
            style={{ paddingLeft: 6 + depth * 14 }}
            title={mark ? markTitle[mark] : f.path}
            aria-expanded={f.isDir ? open.has(f.path) : undefined}
            onClick={() => (f.isDir ? toggle(f.path) : show(f.path))}
          >
            <span className="file-icon">{f.isDir && <ChevronIcon />}</span>
            <span className="file-label">{f.name}</span>
            {mark && (
              <>
                <span className="file-mark" aria-hidden="true" />
                <span className="sr-only">{markName[mark]}</span>
              </>
            )}
          </button>
        </li>
      );
      return f.isDir && open.has(f.path) ? [row, ...tree(f.path, depth + 1)] : [row];
    });

  return (
    <div className="files-panel" data-showing={view && !listing ? "file" : "tree"}>
      <ul className="file-tree" aria-label={t("files.label")}>
        {tree("", 0)}
        {folders[""]?.length === 0 && <li className="muted">{t("files.empty")}</li>}
      </ul>
      {view ? (
        <OpenFile
          key={`${view.n} ${view.file.path}`}
          sessionId={session.id}
          first={view.file}
          gitKey={gitKey}
          onBack={() => setListing(true)}
          onUnsaved={(path, on) => setUnsaved((was) => (was.has(path) === on ? was : new Set(on ? [...was, path] : [...was].filter((p) => p !== path))))}
          onError={onError}
        />
      ) : (
        <div className="file-view">
          <p className="muted">{t("files.choose")}</p>
        </div>
      )}
    </div>
  );
});
