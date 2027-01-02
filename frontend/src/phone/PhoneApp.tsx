import { createContext, memo, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { language, LANGUAGES, setLanguage, t, type Language } from "../i18n.ts";
import { visibleCommand, visibleText } from "../a11y.ts";
import { Markdown } from "../Markdown.tsx";
import { createBatcher } from "../eventBatch.ts";
import { apply, viewOf, emptyTranscript, hookFailedText, phoneName, transcriptFrom, turnRuns, type Item, type Transcript, type TranscriptEvent } from "../transcript.ts";
import { checkFollows, checkRound, checkTitle, fromApp, sentByApp } from "../turnCheck.ts";
import { MAX_IMAGES, room } from "../images.ts";
import { unsentOf, unsentText } from "../drafts.ts";
import { useKept } from "../useKept.ts";
import { prepareImage } from "../imageprep.ts";
import { api, followSession, followSummary, PasskeyNeeded, passkeyCeremony, SlowDown, Unpaired, type Picture, type PhoneRequest, type Summary } from "./api.ts";
import { applicationServerKey, asks, deviceName, onceOptions, requestOf, pairCode, pastedPictures, pushBody, sessionFromHash, sessionHash, pushSupported, toolCommand, untilAnswered } from "./phone.ts";
import { cancelled, OldBrowser, passkeysSupported, type Challenge, type Need } from "./passkey.ts";
import { Options } from "../Options.tsx";
import { useSteady } from "../steady.ts";

// The phone app (GUI-052): what needs the user, the sessions, one session live with
// a message box, and settings. From here a plain request is allowed or denied once;
// anything more is answered on the computer.

type Screen = { kind: "needs" } | { kind: "sessions" } | { kind: "session"; id: string } | { kind: "settings" };

// The phone's passkey as the server last said (null before it has), and how to say it
// changed: every passkey prompt on screen then asks for a new challenge.
const PasskeyState = createContext<{ need: Need | null; round: number; changed: () => void }>({ need: null, round: 0, changed: () => {} });

export default function PhoneApp() {
  const [paired, setPaired] = useState<boolean | null>(null);
  const [summary, setSummary] = useState<Summary | null>(null);
  // A tapped notification opens /phone/#session=<id> (issue 029), at start or while the app is open.
  const [screen, setScreen] = useState<Screen>(() => {
    const id = sessionFromHash(location.hash);
    return id ? { kind: "session", id } : { kind: "needs" };
  });
  const [, setLang] = useState<Language>(language());

  useEffect(() => {
    const open = (e: HashChangeEvent) => {
      const id = sessionFromHash(new URL(e.newURL).hash);
      if (id) setScreen({ kind: "session", id });
    };
    window.addEventListener("hashchange", open);
    return () => window.removeEventListener("hashchange", open);
  }, []);
  // The address names the session shown, and none once it is left: a second notification for
  // it then changes the address again, which is all the app hears of a tap (issue 156). Not
  // before the phone is paired: until then it may hold the pairing code.
  const shown = screen.kind === "session" ? screen.id : "";
  useEffect(() => {
    if (paired) history.replaceState(null, "", location.pathname + sessionHash(shown));
  }, [paired, shown]);

  // Paired once the summary answers; the stream keeps it fresh and takes itself up again.
  // While the computer is out of reach, as with Tailscale stopped, the app says so
  // rather than show empty lists (issue 060).
  const [unreachable, setUnreachable] = useState(false);
  const unpaired = paired === false;
  useEffect(() => {
    if (unpaired) return;
    let live = true;
    const reached = (s: Summary) => {
      if (!live) return;
      setPaired(true);
      setSummary(s);
      setUnreachable(false);
    };
    const check = () =>
      api
        .summary()
        .then(reached)
        .catch((err) => {
          if (!live) return;
          if (err instanceof Unpaired) setPaired(false);
          else {
            setPaired((p) => p ?? true);
            setUnreachable(true);
          }
        });
    check();
    const stop = followSummary(reached, check);
    return () => {
      live = false;
      stop();
    };
  }, [unpaired]);

  // Whether the phone has its passkey (OQ-052): one paired before passkeys is asked to
  // add one on the first screen, and Settings says.
  const [passkeyNeed, setPasskeyNeed] = useState<Need | null>(null);
  const [passkeyRound, setPasskeyRound] = useState(0);
  useEffect(() => {
    if (!paired) return;
    let live = true;
    api
      .passkey()
      .then((p) => live && setPasskeyNeed(p.need))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [paired, passkeyRound]);
  const passkey = useMemo(() => ({ need: passkeyNeed, round: passkeyRound, changed: () => setPasskeyRound((n) => n + 1) }), [passkeyNeed, passkeyRound]);

  // While the app is open its icon shows how many requests wait, from the summary the
  // authenticated stream keeps fresh (never from a push).
  const waiting = summary?.attention.reduce((n, a) => n + a.requests.length + (a.error ? 1 : 0), 0) ?? 0;
  useEffect(() => {
    const nav = navigator as Navigator & { setAppBadge?: (n: number) => Promise<void>; clearAppBadge?: () => Promise<void> };
    if (waiting > 0) nav.setAppBadge?.(waiting).catch(() => {});
    else nav.clearAppBadge?.().catch(() => {});
  }, [waiting]);

  if (paired === null) return <p className="phone-note">{t("phone.loading")}</p>;
  if (!paired)
    return (
      <PasskeyState.Provider value={passkey}>
        <Pairing onPaired={() => setPaired(true)} />
      </PasskeyState.Provider>
    );

  const row = (sid: string) => summary?.sessions.find((s) => s.id === sid);
  const title = (sid: string) => row(sid)?.title ?? sid;
  // Below the title in the lists, above the message box in a session: where the eye is.
  const banner = unreachable && (
    <p role="alert" className="phone-unreachable">
      <span>{t("phone.unreachable")}</span>
      <button onClick={() => location.reload()}>{t("phone.unreachable.retry")}</button>
    </p>
  );
  return (
    <PasskeyState.Provider value={passkey}>
      <div className="phone">
        {screen.kind === "session" ? (
          // Its own for each session: nothing of one, as a message that waits for the passkey, goes to the next (issue 156).
          <SessionScreen key={screen.id} id={screen.id} title={title(screen.id)} status={row(screen.id)?.status} banner={banner} onBack={() => setScreen({ kind: "sessions" })} />
        ) : (
          <>
            <header className="phone-bar">
              <h1>FreeLoop</h1>
            </header>
            <main className="phone-main">
              {banner}
              {screen.kind === "needs" && (passkeyNeed === "missing" || passkeyNeed === "pair-again") && <PasskeyCheck need={passkeyNeed} onDone={() => {}} />}
              {screen.kind === "needs" && <Needs summary={summary} title={title} onOpen={(id) => setScreen({ kind: "session", id })} />}
              {screen.kind === "sessions" && <Sessions summary={summary} onOpen={(id) => setScreen({ kind: "session", id })} />}
              {screen.kind === "settings" && (
                <Settings
                  onLanguage={(l) => {
                    setLanguage(l, navigator.languages);
                    localStorage.setItem("freeloop.phone.language", l);
                    setLang(l);
                  }}
                  onSignedOut={() => setPaired(false)}
                />
              )}
            </main>
            <nav className="phone-tabs" aria-label={t("phone.tabs")}>
              <button aria-current={screen.kind === "needs" ? "page" : undefined} onClick={() => setScreen({ kind: "needs" })}>
                {t("phone.needs")}
                {waiting > 0 && <span className="phone-count">{waiting}</span>}
              </button>
              <button aria-current={screen.kind === "sessions" ? "page" : undefined} onClick={() => setScreen({ kind: "sessions" })}>
                {t("phone.sessions")}
              </button>
              <button aria-current={screen.kind === "settings" ? "page" : undefined} onClick={() => setScreen({ kind: "settings" })}>
                {t("phone.settings")}
              </button>
            </nav>
          </>
        )}
      </div>
    </PasskeyState.Provider>
  );
}

// The challenge every passkey prompt on screen shares: the server keeps one per phone, the
// newest, for two minutes, so it is fetched again after 90 seconds, and once used.
let shared: { at: number; challenge: Promise<Challenge> } | null = null;
function currentChallenge(): Promise<Challenge> {
  if (!shared || Date.now() - shared.at > 90_000) {
    const mine = { at: Date.now(), challenge: api.passkeyChallenge() };
    shared = mine;
    mine.challenge.catch(() => {
      if (shared === mine) shared = null;
    });
  }
  return shared.challenge;
}

// PasskeyCheck asks for the phone's passkey (OQ-052): to make it when the phone has none,
// or to show it with Face ID, Touch ID or the phone's code once the last check is 18
// hours old. The challenge is fetched before the tap, so that the tap asks the browser at
// once: Safari asks for a passkey only straight from one.
function PasskeyCheck({ need, onDone, onCancel, cancelLabel }: { need: Exclude<Need, "">; onDone: () => void; onCancel?: () => void; cancelLabel?: string }) {
  const { round, changed } = useContext(PasskeyState);
  const supported = passkeysSupported({ PublicKeyCredential: (window as { PublicKeyCredential?: unknown }).PublicKeyCredential, credentials: navigator.credentials, isSecureContext: window.isSecureContext });
  const usable = supported && need !== "pair-again";
  const [ch, setCh] = useState<Challenge | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!usable) return;
    let live = true;
    const take = () => {
      if (document.visibilityState === "hidden") return;
      currentChallenge()
        .then((c) => live && setCh(c))
        .catch((err) => live && setError(String(err.message ?? err)));
    };
    take();
    const timer = setInterval(take, 30_000);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [usable, round]);
  const making = ch ? "create" in ch : need === "missing";
  const go = () => {
    if (!ch) return;
    setBusy(true);
    setError("");
    passkeyCeremony(ch)
      .then(() => onDone())
      .catch((err) => setError(cancelled(err) ? t("phone.passkey.cancelled") : err instanceof OldBrowser ? t("phone.passkey.oldBrowser") : String(err.message ?? err)))
      .finally(() => {
        shared = null;
        setBusy(false);
        changed();
      });
  };
  const text = need === "pair-again" ? t("phone.passkey.pairAgain") : !supported ? t("phone.passkey.unsupported") : making ? t("phone.passkey.add.why") : t("phone.passkey.check.why");
  return (
    <div className="phone-passkey">
      <p>{text}</p>
      {(usable || onCancel) && (
        <div className="phone-row">
          {usable && (
            <button className="primary" disabled={!ch || busy} onClick={go}>
              {making ? t("phone.passkey.add") : t("phone.passkey.check")}
            </button>
          )}
          {onCancel && (
            <button disabled={busy} onClick={onCancel}>
              {cancelLabel ?? t("common.cancel")}
            </button>
          )}
        </div>
      )}
      {error && <p role="alert">{error}</p>}
    </div>
  );
}

function Pairing({ onPaired }: { onPaired: () => void }) {
  const [code, setCode] = useState(pairCode(location.hash));
  const [name, setName] = useState(deviceName(navigator.userAgent));
  const [state, setState] = useState<"idle" | "waiting" | "passkey" | "refused" | "expired">("idle");
  const [error, setError] = useState("");
  const pair = () => {
    setError("");
    api
      .pair(code, name)
      .then(({ id, seconds }) => {
        setState("waiting");
        // The server's own words, or that it cannot be reached, until a try gets through.
        const tried = (failed: Error | null) => setError(!failed ? "" : failed instanceof TypeError || !failed.message ? t("phone.unreachable") : failed.message);
        return untilAnswered(() => api.pairAnswer(id), seconds, tried);
      })
      .then((answer) => {
        setError("");
        if (answer === "allowed") history.replaceState(null, "", location.pathname);
        // Paired: now its passkey, before it can answer (OQ-052).
        setState(answer === "allowed" ? "passkey" : answer);
      })
      .catch((err) => setError(err instanceof SlowDown ? t("phone.pair.wait", { count: err.seconds }) : String(err.message ?? err)));
  };
  return (
    <main className="phone-pair">
      <h1>{t("phone.pair.title")}</h1>
      <p>{t("phone.pair.how")}</p>
      {state === "passkey" ? (
        <>
          <p role="status" className="phone-waiting">
            {t("phone.pair.passkey")}
          </p>
          <PasskeyCheck need="missing" onDone={onPaired} onCancel={onPaired} cancelLabel={t("phone.passkey.later")} />
        </>
      ) : state === "waiting" ? (
        <p role="status" className="phone-waiting">
          {t("phone.pair.confirm")}
        </p>
      ) : (
        <>
          <label>
            {t("phone.pair.code")}
            <input value={code} onChange={(e) => setCode(e.target.value)} autoCapitalize="characters" autoComplete="off" spellCheck={false} />
          </label>
          <label>
            {t("phone.pair.name")}
            <input value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          <button className="primary" onClick={pair} disabled={!code.trim()}>
            {t("phone.pair.button")}
          </button>
        </>
      )}
      {(state === "refused" || state === "expired") && <p role="alert">{t(state === "refused" ? "phone.pair.refused" : "phone.pair.expired")}</p>}
      {error && <p role="alert">{error}</p>}
    </main>
  );
}

function RequestCard({ req }: { req: PhoneRequest }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // An answer the server holds back until the phone shows its passkey, and what it needs.
  const [held, setHeld] = useState<{ need: Exclude<Need, "">; optionId: string } | null>(null);
  const { allow, deny } = onceOptions(req.options);
  const answer = (optionId: string) => {
    setBusy(true);
    setError("");
    api
      .decide(req.requestId, optionId)
      .catch((err) => (err instanceof PasskeyNeeded ? setHeld({ need: err.need, optionId }) : setError(String(err.message ?? err))))
      .finally(() => setBusy(false));
  };
  const { change, input } = asks(req);
  const box = useRef<HTMLDivElement>(null);
  const steady = useSteady(box, req.requestId);
  return (
    <div className="phone-request" ref={box} onClickCapture={steady}>
      <strong>{visibleCommand(req.title || req.tool)}</strong>
      {req.subagent && <p className="phone-muted">{t("tool.askedBy", { name: visibleCommand(req.subagent.name) })}</p>}
      {req.command && <pre>{visibleCommand(req.command)}</pre>}
      {req.detail && <pre className="phone-asks">{visibleText(req.detail)}</pre>}
      {(req.paths ?? []).length > 0 && <pre>{req.paths!.map(visibleCommand).join("\n")}</pre>}
      {change && (
        <pre className="phone-asks">
          {change.map((l, i) => (
            <div key={i} className={l.sign === "+" ? "phone-add" : l.sign === "-" ? "phone-del" : ""}>
              {l.sign} {l.text}
            </div>
          ))}
        </pre>
      )}
      {input &&
        (change ? (
          <details>
            <summary className="phone-muted">{t("attention.input")}</summary>
            <pre className="phone-asks">{input}</pre>
          </details>
        ) : (
          <pre className="phone-asks">{input}</pre>
        ))}
      {req.hookFailed && <p className="phone-warn">{visibleCommand(hookFailedText(req.hookFailed))}</p>}
      {req.leavesSandbox && <p className="phone-warn">{t("phone.request.leavesSandbox")}</p>}
      {req.onLaptop || !allow ? (
        <p className="phone-note">{t("phone.request.onLaptop")}</p>
      ) : held ? (
        <PasskeyCheck
          need={held.need}
          onDone={() => {
            setHeld(null);
            answer(held.optionId);
          }}
          onCancel={() => setHeld(null)}
        />
      ) : (
        <div className="phone-row">
          <button className="primary" disabled={busy} onClick={() => answer(allow.optionId)}>
            {t("phone.request.allowOnce")}
          </button>
          {deny && (
            <button disabled={busy} onClick={() => answer(deny.optionId)}>
              {t("phone.request.deny")}
            </button>
          )}
        </div>
      )}
      {error && <p role="alert">{error}</p>}
    </div>
  );
}

function Needs({ summary, title, onOpen }: { summary: Summary | null; title: (sid: string) => string; onOpen: (id: string) => void }) {
  // Nothing read yet, as while the computer is out of reach: no claim that nothing waits.
  if (!summary) return null;
  const list = summary.attention;
  if (list.length === 0) return <p className="phone-note">{t("phone.needs.none")}</p>;
  return (
    <ul className="phone-list">
      {list.map((a) => (
        <li key={a.sessionId}>
          <button className="phone-link" onClick={() => onOpen(a.sessionId)}>
            {title(a.sessionId)}
          </button>
          {a.requests.map((r) => (
            <RequestCard key={r.requestId} req={r} />
          ))}
          {a.error && <p className="phone-warn">{a.error}</p>}
          {a.stuck && <p className="phone-warn">{a.stuck}</p>}
        </li>
      ))}
    </ul>
  );
}

const statusKey = { running: "phone.status.running", waiting_permission: "phone.status.waiting", waiting_input: "phone.status.waiting", error: "phone.status.error", queued: "phone.status.queued" } as const;

function Sessions({ summary, onOpen }: { summary: Summary | null; onOpen: (id: string) => void }) {
  if (!summary) return null;
  const list = summary.sessions;
  if (list.length === 0) return <p className="phone-note">{t("phone.sessions.none")}</p>;
  return (
    <ul className="phone-list">
      {list.map((s) => (
        <li key={s.id}>
          <button className="phone-session" onClick={() => onOpen(s.id)}>
            <span>{s.title}</span>
            <span className="phone-muted">
              {s.projectName}
              {s.status in statusKey && ` · ${t(statusKey[s.status as keyof typeof statusKey])}`}
            </span>
          </button>
        </li>
      ))}
    </ul>
  );
}

// toEnd scrolls the page to its end: the newest message, just above the message box.
function toEnd() {
  window.scrollTo(0, document.documentElement.scrollHeight);
}

// How many events a session opens with on the phone: its end, as on the computer (issue 046),
// which reads the earlier ones right after. The phone does not, so what came before them,
// such as the start of a long turn, it has from the session's status (turnRuns).
const PHONE_TAIL = 2000;

type AttachedPicture = Picture & { id: number };
const NO_PICTURES: AttachedPicture[] = [];
let nextPicture = 0;

function SessionScreen({ id, title, status, banner, onBack }: { id: string; title: string; status?: string; banner: ReactNode; onBack: () => void }) {
  const [tr, setTr] = useState<Transcript>(emptyTranscript);
  // Kept for the session while the app is open, as on the computer (SES-023): going back
  // to the list loses nothing, and a message on its way still says so.
  const [text, setText] = useKept(id, "text", "");
  const [error, setError] = useState("");
  // The conversation keeps its newest message in view while the reader is at its end: as
  // events arrive, as the keyboard opens or closes (what the page can show shrinks or
  // grows) and as the message box grows. Scrolled up, it stays where the reader put it
  // (issue 059).
  const atEnd = useRef(true);
  const composer = useRef<HTMLElement>(null);
  const conversation = useRef<HTMLElement>(null);
  useEffect(() => {
    const view = window.visualViewport;
    const shown = () => view?.height ?? window.innerHeight;
    let settled = shown();
    const onScroll = () => {
      // While what the page can show changes size, the browser scrolls by itself; only a
      // scroll at a settled size says where the reader is.
      if (shown() !== settled) return;
      const bottom = view ? view.pageTop + view.height : window.scrollY + window.innerHeight;
      atEnd.current = document.documentElement.scrollHeight - bottom < 80;
    };
    const onResize = () => {
      settled = shown();
      if (atEnd.current) toEnd();
    };
    const grown = new ResizeObserver(() => atEnd.current && toEnd());
    for (const el of [composer.current, conversation.current]) if (el) grown.observe(el);
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onResize);
    view?.addEventListener("resize", onResize);
    return () => {
      grown.disconnect();
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onResize);
      view?.removeEventListener("resize", onResize);
    };
  }, []);
  useEffect(() => {
    // One update per frame, however many events arrive (NFR-PERF-001).
    // The stream opens at the session's end, so the first events say where it starts.
    const batcher = createBatcher<TranscriptEvent>((batch) =>
      setTr((cur) => apply(cur.length === 0 && batch.length > 0 ? transcriptFrom(batch.reduce((m, ev) => Math.min(m, ev.seq), Infinity)) : cur, batch).transcript),
    );
    const stop = followSession(id, 0, (ev) => batcher.push(ev), () => {}, PHONE_TAIL);
    return () => {
      stop();
      batcher.cancel();
    };
  }, [id]);
  const view = useMemo(() => viewOf(tr), [tr]);
  const running = turnRuns(view, tr.firstSeq, status);
  useEffect(() => {
    if (atEnd.current) toEnd();
  }, [tr.lastSeq]);
  // The message box grows with what is typed, up to its CSS max-height, and shrinks back.
  const field = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const el = field.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight + el.offsetHeight - el.clientHeight}px`;
  }, [text]);
  // Pictures for the next message (issue 058), scaled down as on the computer.
  const [pictures, setPictures] = useKept(id, "pictures", NO_PICTURES);
  // Typing, the keyboard covers the home bar, so the message box drops the room it
  // keeps for it (issue 060).
  const [typing, setTyping] = useState(false);
  const [sending, setSending] = useKept(id, "sending", false);
  // A message the server holds back until the phone shows its passkey (OQ-052).
  const [held, setHeld] = useState<Exclude<Need, ""> | null>(null);
  const chooser = useRef<HTMLInputElement>(null);
  const attach = (files: Blob[]) => {
    const take = files.slice(0, room(pictures.length, files.length));
    setError(take.length < files.length ? t("attach.tooManyPictures", { max: MAX_IMAGES }) : "");
    for (const file of take)
      prepareImage(file)
        .then(({ mediaType, data, url }) => {
          // Shown from its data, which the page's policy allows, not from the object URL.
          URL.revokeObjectURL(url);
          setPictures((cur) => (cur.length < MAX_IMAGES ? [...cur, { mediaType, data, id: nextPicture++ }] : cur));
        })
        .catch((err) => setError(String(err.message ?? err)));
  };
  const send = () => {
    const msg = text.trim();
    if (!msg && pictures.length === 0) return;
    setError("");
    setSending(true);
    // What the reader sends is what they look at next.
    atEnd.current = true;
    toEnd();
    api
      .prompt(
        id,
        msg,
        pictures.map(({ mediaType, data }) => ({ mediaType, data })),
      )
      .then(() => {
        // What was typed or attached meanwhile stays.
        setText((now) => unsentText(now, text));
        setPictures((now) => unsentOf(now, pictures));
      })
      .catch((err) => (err instanceof PasskeyNeeded ? setHeld(err.need) : setError(String(err.message ?? err))))
      .finally(() => setSending(false));
  };
  return (
    <div className="phone-session-screen">
      <header className="phone-bar">
        <button className="phone-back" onClick={onBack} aria-label={t("phone.back")}>
          ‹
        </button>
        <h1>{title}</h1>
      </header>
      <main className="phone-conversation" ref={conversation}>
        {tr.firstSeq > 1 && <p className="phone-muted">{t("phone.session.earlier")}</p>}
        {view.items.map((item) => (
          <PhoneItem key={item.key} item={item} sid={id} />
        ))}
      </main>
      <footer className="phone-composer" ref={composer} data-keyboard={typing ? "" : undefined}>
        {banner}
        {error && <p role="alert">{error}</p>}
        {held && (
          <PasskeyCheck
            need={held}
            onDone={() => {
              setHeld(null);
              send();
            }}
            onCancel={() => setHeld(null)}
          />
        )}
        {pictures.length > 0 && (
          <ul className="phone-pictures" aria-label={t("composer.pictures")}>
            {pictures.map((p, i) => (
              <li key={p.id}>
                <img src={`data:${p.mediaType};base64,${p.data}`} alt={t("composer.picture", { n: i + 1 })} />
                <button className="phone-picture-remove" aria-label={t("composer.removePicture", { n: i + 1 })} onClick={() => setPictures((cur) => cur.filter((q) => q.id !== p.id))}>
                  ×
                </button>
              </li>
            ))}
          </ul>
        )}
        <div className="phone-compose-row">
          <button className="phone-add-picture" aria-label={t("phone.composer.addPicture")} onClick={() => chooser.current?.click()}>
            <svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
              <rect x="3" y="5" width="18" height="14" rx="2" />
              <circle cx="9" cy="10" r="1.6" />
              <path d="m21 16-5-5-8 8" />
            </svg>
          </button>
          {/* The phone's photo picker or camera; a pasted screenshot is attached as well. */}
          <input
            ref={chooser}
            type="file"
            accept="image/*"
            multiple
            hidden
            onChange={(e) => {
              attach([...(e.target.files ?? [])]);
              e.target.value = "";
            }}
          />
          <textarea
            ref={field}
            value={text}
            onChange={(e) => setText(e.target.value)}
            onFocus={() => setTyping(true)}
            onBlur={() => setTyping(false)}
            onPaste={(e) => {
              const pasted = pastedPictures(e.clipboardData.files);
              if (pasted.length === 0) return;
              e.preventDefault();
              attach(pasted);
            }}
            placeholder={t("phone.composer.placeholder")}
            aria-label={t("phone.composer.label")}
            rows={1}
          />
          {running && (
            <button className="phone-stop" aria-label={t("phone.composer.stop")} onClick={() => api.cancel(id).catch((err) => setError(String(err.message ?? err)))}>
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <rect x="7" y="7" width="10" height="10" rx="1.5" fill="currentColor" />
              </svg>
            </button>
          )}
          <button className="primary" onClick={send} disabled={sending || (!text.trim() && pictures.length === 0)}>
            {running ? t("phone.composer.queue") : t("phone.composer.send")}
          </button>
        </div>
      </footer>
    </div>
  );
}

// The pictures a message carried (issue 058), read with the phone's key once and kept
// while the app is open: data URLs, or "" for one that could not be read. They are the
// user's own attachments; nothing a model writes is ever shown as a picture.
const sentPictures = new Map<string, string>();

function SentPictures({ sid, images }: { sid: string; images: { name: string }[] }) {
  const [, setLoaded] = useState(0);
  useEffect(() => {
    let live = true;
    for (const img of images) {
      const key = `${sid}/${img.name}`;
      if (sentPictures.has(key)) continue;
      api
        .attachment(sid, img.name)
        .then((a) => sentPictures.set(key, a.mediaType.startsWith("image/") ? `data:${a.mediaType};base64,${a.data}` : ""))
        .catch(() => sentPictures.set(key, ""))
        .finally(() => live && setLoaded((n) => n + 1));
    }
    return () => {
      live = false;
    };
  }, [sid, images]);
  return (
    <div className="phone-sent-pictures">
      {images.map((img, i) => {
        const src = sentPictures.get(`${sid}/${img.name}`);
        if (src === "") return <span key={img.name} className="phone-muted">{t("transcript.picture.missing")}</span>;
        if (!src) return <span key={img.name} className="phone-picture-loading" role="img" aria-label={t("transcript.picture.loading")} />;
        return <img key={img.name} src={src} alt={t("transcript.picture.alt", { number: i + 1 })} />;
      })}
    </div>
  );
}

const PhoneItem = memo(function PhoneItem({ item, sid }: { item: Item; sid: string }) {
  switch (item.kind) {
    case "user":
      return (
        <div className="phone-msg phone-user">
          {(item.images ?? []).length > 0 && <SentPictures sid={sid} images={item.images!} />}
          {item.via === "check" && (
            <details>
              <summary className="phone-muted">{sentByApp(item.via)}</summary>
              {item.text}
            </details>
          )}
          {item.via !== "check" && item.text}
          {item.via !== "check" && fromApp(item.via) && <div className="phone-muted">{sentByApp(item.via)}</div>}
          {phoneName(item.via) && <div className="phone-muted">{t("session.item.fromPhone", { name: phoneName(item.via) })}</div>}
        </div>
      );
    case "agent":
      return (
        <div className="phone-msg phone-agent">
          <Markdown text={item.text} />
        </div>
      );
    case "tool": {
      const request = requestOf(item);
      const command = toolCommand(item.input);
      const [mark, state] = item.status === "failed" ? ["✗", t("phone.tool.failed")] : item.status === "completed" ? ["✓", t("phone.tool.done")] : ["…", t("phone.tool.running")];
      // One line; tapping it shows the whole title and the command (issue 057).
      const call = (
        <details className={`phone-tool phone-tool-${item.status}`}>
          <summary>
            <span className="phone-tool-mark" role="img" aria-label={state}>
              {mark}
            </span>
            <span className="phone-tool-title">{item.title}</span>
          </summary>
          <div className="phone-tool-full">
            <span>{item.title}</span>
            {command && command !== item.title && <pre>{command}</pre>}
          </div>
        </details>
      );
      if (!request) return call;
      return (
        <div className="phone-call">
          {call}
          <RequestCard req={request} />
        </div>
      );
    }
    case "check": {
      const mark = item.status === "running" ? "…" : item.status === "passed" ? "✓" : "✗";
      const follows = checkFollows(item);
      return (
        <details className={`phone-tool phone-tool-${item.status === "passed" ? "completed" : item.status === "running" ? "running" : "failed"}`}>
          <summary>
            <span className="phone-tool-mark" aria-hidden="true">
              {mark}
            </span>
            <span className="phone-tool-title">{[checkTitle(item), checkRound(item)].filter(Boolean).join(" · ")}</span>
          </summary>
          <div className="phone-tool-full">
            <pre>{visibleCommand(item.command)}</pre>
            {(item.error || item.output) && <pre>{item.error || item.output}</pre>}
            {follows && <span>{follows}</span>}
          </div>
        </details>
      );
    }
    case "error":
      return <p className="phone-warn">{item.message}</p>;
    case "notice":
      return <p className="phone-muted">{item.message}</p>;
    default:
      return null;
  }
});

function Settings({ onLanguage, onSignedOut }: { onLanguage: (l: Language) => void; onSignedOut: () => void }) {
  const [error, setError] = useState("");
  return (
    <div className="phone-settings">
      <label>
        {t("phone.settings.language")}
        <select value={language()} onChange={(e) => onLanguage(e.target.value as Language)}>
          <Options of={LANGUAGES} />
        </select>
      </label>
      <Notify />
      <PasskeySetting />
      <p className="phone-note">{t("phone.settings.about")}</p>
      <p className="phone-note">{t("phone.settings.install")}</p>
      <button
        onClick={() =>
          api
            .logout()
            .then(onSignedOut)
            .catch((err) => setError(String(err.message ?? err)))
        }
      >
        {t("phone.settings.signOut")}
      </button>
      {error && <p role="alert">{error}</p>}
    </div>
  );
}

// PasskeySetting says whether the phone has its passkey, and offers to add one.
function PasskeySetting() {
  const { need } = useContext(PasskeyState);
  if (need === null) return null;
  if (need === "missing" || need === "pair-again") return <PasskeyCheck need={need} onDone={() => {}} />;
  return <p className="phone-note">{t("phone.passkey.has")}</p>;
}

// Notify is the phone's switch for push: on a tap it asks the browser's permission,
// subscribes with the computer's key and hands the subscription to the computer; off
// takes it back. The browser's own subscription is the truth about whether it is on.
function Notify() {
  const supported = pushSupported({
    serviceWorker: "serviceWorker" in navigator ? navigator.serviceWorker : undefined,
    PushManager: "PushManager" in window ? PushManager : undefined,
    Notification: "Notification" in window ? Notification : undefined,
  });
  const [on, setOn] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!supported) return;
    navigator.serviceWorker.ready
      .then((reg) => reg.pushManager.getSubscription())
      .then((sub) => setOn(sub !== null))
      .catch(() => {});
  }, [supported]);
  if (!supported) return <p className="phone-note">{t("phone.settings.notify.unsupported")}</p>;
  const turnOn = async () => {
    if ((await Notification.requestPermission()) !== "granted") throw new Error(t("phone.settings.notify.denied"));
    const reg = await navigator.serviceWorker.ready;
    const { key } = await api.pushKey();
    const sub = (await reg.pushManager.getSubscription()) ?? (await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: applicationServerKey(key) }));
    try {
      await api.pushSubscribe(pushBody(sub));
    } catch (err) {
      await sub.unsubscribe().catch(() => {});
      throw err;
    }
    setOn(true);
  };
  const turnOff = async () => {
    const reg = await navigator.serviceWorker.ready;
    const sub = await reg.pushManager.getSubscription();
    await api.pushUnsubscribe();
    await sub?.unsubscribe();
    setOn(false);
  };
  return (
    <>
      <button
        disabled={busy}
        onClick={() => {
          setBusy(true);
          setError("");
          (on ? turnOff() : turnOn()).catch((err) => setError(String(err.message ?? err))).finally(() => setBusy(false));
        }}
      >
        {on ? t("phone.settings.notify.on") : t("phone.settings.notify")}
      </button>
      <p className="phone-note">{t("phone.settings.notify.hint")}</p>
      {error && <p role="alert">{error}</p>}
    </>
  );
}
