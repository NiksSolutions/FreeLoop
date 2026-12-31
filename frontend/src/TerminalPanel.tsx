import { useEffect, useEffectEvent, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { EngineService, TERMINAL_EVENT_NAME, type Session, type TerminalInfo, type TerminalOutput } from "./api.ts";
import { after, bytesOf, countWide, fitSize } from "./terminal.ts";
import { terminalClipboard } from "./platform.ts";
import { openURL } from "./host.ts";
import { safeHref } from "./markdown.ts";
import { t } from "./i18n.ts";
import { CloseIcon } from "./icons.tsx";
import { PathEnds } from "./PathText.tsx";

// TerminalPanel is the Terminal tab of the right panel (GUI-012): shells in
// the session's environment, a container for a Docker session. The shells
// live in the engine, so they keep running while the tab is closed; opening
// it again shows what they printed meanwhile. Typing here is the user's own
// action and is not recorded in the session. A shell needs no agent, so the tab
// opens before the agent is signed in, and offers the agent's own sign-in where
// the user looks for it (HRN-022).

interface Props {
  session: Session;
  // The session's agent, by name.
  agent: string;
  onSignIn?: () => void;
  onError: (err: unknown) => void;
}

// toTab moves the keyboard to the panel's tab. A shell takes it from there once it shows.
function toTab() {
  document.querySelector<HTMLElement>('.panel-tablist [role="tab"][aria-selected="true"]')?.focus();
}

export default function TerminalPanel({ session, agent, onSignIn, onError }: Props) {
  const [terms, setTerms] = useState<TerminalInfo[] | null>(null);
  const [current, setCurrent] = useState<string>("");
  const archived = session.status === "archived";

  const open = () =>
    EngineService.OpenTerminal(session.id, 80, 24)
      .then((shell) => {
        setTerms((list) => [...(list ?? []), shell]);
        setCurrent(shell.id);
      })
      .catch(onError);

  // Read again after an archive, which ends the session's shells.
  const openNow = useEffectEvent(open);
  const failed = useEffectEvent((err: unknown) => onError(err));
  useEffect(() => {
    if (archived) {
      setTerms(null);
      setCurrent("");
      return;
    }
    EngineService.SessionTerminals(session.id)
      .then((list) => {
        setTerms(list ?? []);
        if (list?.length) setCurrent(list[list.length - 1].id);
        else openNow();
      })
      .catch(failed);
  }, [session.id, archived]);

  const close = (id: string) => {
    EngineService.CloseTerminal(id).catch(() => {});
    const rest = (terms ?? []).filter((shell) => shell.id !== id);
    setTerms(rest);
    if (current === id) choose(rest.length ? rest[rest.length - 1].id : "");
  };
  const choose = (id: string) => {
    toTab();
    setCurrent(id);
  };

  if (archived) return <p className="muted">{t("terminal.archived")}</p>;
  if (!terms) return <p className="muted">{t("terminal.starting")}</p>;
  const shown = terms.find((shell) => shell.id === current);
  return (
    <div className="terminal-panel">
      <div className="terminal-tabs" role="group" aria-label={t("terminal.list")}>
        {terms.map((shell, i) => (
          <span key={shell.id} className={shell.id === current ? "terminal-tab terminal-tab-on" : "terminal-tab"}>
            <button aria-current={shell.id === current ? "true" : undefined} onClick={() => choose(shell.id)}>
              {t("terminal.shell", { number: i + 1 })}
            </button>
            <button aria-label={t("terminal.close", { number: i + 1 })} title={t("terminal.closeThis")} onClick={() => close(shell.id)}>
              <CloseIcon />
            </button>
          </span>
        ))}
        <button
          className="terminal-new"
          onClick={() => {
            toTab();
            open();
          }}
          title={t("terminal.openAnother")}
        >
          {t("terminal.new")}
        </button>
        {onSignIn && (
          <button className="terminal-new terminal-sign-in" onClick={onSignIn} title={t("session.signIn.tip")}>
            {t("terminal.signIn", { name: agent })}
          </button>
        )}
      </div>
      {shown ? (
        <>
          <p className="muted terminal-where">
            <PathEnds path={shown.where} />
            <span>{t("terminal.leave")}</span>
          </p>
          <TerminalView key={shown.id} id={shown.id} onError={onError} />
        </>
      ) : (
        <p className="muted">{t("terminal.none")}</p>
      )}
    </div>
  );
}

// cellSize reads the size of one character cell from xterm's renderer; the
// public API does not offer it.
function cellSize(term: Terminal): { width: number; height: number } {
  const dims = (term as unknown as { _core?: { _renderService?: { dimensions?: { css?: { cell?: { width: number; height: number } } } } } })._core?._renderService
    ?.dimensions?.css?.cell;
  return { width: dims?.width ?? 0, height: dims?.height ?? 0 };
}

function themeColors() {
  const css = getComputedStyle(document.documentElement);
  const v = (name: string) => css.getPropertyValue(name).trim();
  return { background: v("--bg-card") || "#1b1b1a", foreground: v("--text") || "#ececea", cursor: v("--text") || "#ececea" };
}

// The code font in force (GUI-025): xterm takes its font as a value, not from
// the page's style sheet.
function codeFont() {
  return getComputedStyle(document.documentElement).getPropertyValue("--mono").trim() || "monospace";
}

// The code font's weight in force, and bold output three steps above it, as bold
// text sits above the text's weight in the page.
function codeWeights() {
  const w = parseInt(getComputedStyle(document.documentElement).getPropertyValue("--weight-code"), 10) || 400;
  return { fontWeight: w, fontWeightBold: Math.min(900, w + 300) };
}

function TerminalView({ id, onError }: { id: string; onError: (err: unknown) => void }) {
  const box = useRef<HTMLDivElement>(null);
  const [exited, setExited] = useState<number | null>(null);

  const failed = useEffectEvent((err: unknown) => onError(err));
  useEffect(() => {
    const term = new Terminal({
      fontFamily: codeFont(),
      ...codeWeights(),
      // Two points under the app's text, as it was at the default of 14.
      fontSize: (parseFloat(getComputedStyle(document.documentElement).fontSize) || 14) - 2,
      cursorBlink: true,
      // Lets a screen reader read the output and the line being typed.
      screenReaderMode: true,
      scrollback: 5000,
      theme: themeColors(),
      // The Unicode add-on needs it, and nothing else here uses it.
      allowProposedApi: true,
      // A link a program prints (OSC 8), such as an agent's sign-in, opens in the
      // system's browser as one in a message does. xterm's own asked with the page's
      // bare confirm box and opened it in the app's window (found on Linux, 2026-12-01).
      linkHandler: {
        activate: (_e, uri) => {
          const href = safeHref(uri);
          if (href) openURL(href).catch(failed);
        },
      },
    });
    countWide(term);
    // For the app check, which cannot reach the terminal object.
    box.current!.dataset.unicode = term.unicode.activeVersion;
    term.open(box.current!);
    // A shell takes Tab, so the keyboard needs another way out (NFR-A11Y-001).
    term.attachCustomKeyEventHandler((e) => {
      // The system's copy and paste go to the browser, which hands them to xterm.
      if (terminalClipboard(e, term.hasSelection())) return false;
      if (e.key !== "Escape" || !e.shiftKey) return true;
      if (e.type === "keydown") toTab();
      return false;
    });
    let size = { cols: 0, rows: 0 };
    const fit = () => {
      const el = box.current;
      const cell = cellSize(term);
      if (!el || !cell.width) return;
      const next = fitSize(el.clientWidth - 8, el.clientHeight - 4, cell.width, cell.height);
      if (next.cols === size.cols && next.rows === size.rows) return;
      size = next;
      term.resize(next.cols, next.rows);
      EngineService.ResizeTerminal(id, next.cols, next.rows).catch(() => {});
    };
    const observer = new ResizeObserver(() => fit());
    // The text size, the code font and its weight can change while the terminal is open.
    const rootStyle = new MutationObserver(() => {
      term.options.fontSize = (parseFloat(getComputedStyle(document.documentElement).fontSize) || 14) - 2;
      term.options.fontFamily = codeFont();
      Object.assign(term.options, codeWeights());
      fit();
    });
    rootStyle.observe(document.documentElement, { attributes: true, attributeFilter: ["style"] });
    observer.observe(box.current!);

    // What it printed so far, then what it prints from now on; chunks that
    // arrive while the screen loads wait for it.
    let shownTo = -1;
    const early: TerminalOutput[] = [];
    const show = (out: TerminalOutput) => {
      const data = bytesOf(out.data);
      const fresh = after(data, out.offset, shownTo);
      if (fresh.length) term.write(fresh);
      shownTo = Math.max(shownTo, out.offset + data.length);
      if (out.exited) setExited(out.exitCode ?? 0);
    };
    const off = Events.On(TERMINAL_EVENT_NAME, ({ data }) => {
      const out = data as TerminalOutput;
      if (out.id !== id) return;
      if (shownTo >= 0) show(out);
      else early.push(out);
    });
    // Closed before the screen came: xterm's disposed renderer throws on a fit.
    let gone = false;
    EngineService.TerminalScreen(id)
      .then((scr) => {
        if (gone) return;
        shownTo = scr.offset;
        show(scr);
        early.forEach(show);
        fit();
        // Only from the panel, where opening a terminal puts the keyboard (toTab): drawn
        // again as the user came back to its pane, or started while they wrote a message,
        // it took what they typed next.
        if (box.current?.closest(".panel")?.contains(document.activeElement)) term.focus();
      })
      .catch(failed);
    const input = term.onData((d) => EngineService.WriteTerminal(id, d).catch(() => {}));
    return () => {
      gone = true;
      off();
      input.dispose();
      observer.disconnect();
      rootStyle.disconnect();
      term.dispose();
    };
  }, [id]);

  return (
    <>
      <div className="terminal-box" ref={box} role="group" aria-label={t("terminal.label")} />
      {exited !== null && <p className="muted">{exited ? t("terminal.exitedCode", { code: String(exited) }) : t("terminal.exited")}</p>}
    </>
  );
}
