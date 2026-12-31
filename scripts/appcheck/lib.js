// Helpers shared by the app check's scenarios (scenario.js, lived-in.js), put in front
// of each: the body of an async function run in the page, which returns one result per
// check.
const results = [];
// Where the driver finds what ran and the step under way, when a run takes too long.
window.__appcheck = { results, step: "" };
const check = (name, ok, detail = "") => {
  results.push({ name, ok: !!ok, detail: String(detail) });
  // A picture of what failed, for a run no one watched (scripts/appcheck/drive.swift).
  if (!ok) window.webkit.messageHandlers.snap?.postMessage(name)?.catch(() => {});
};
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
// heard does act, which changes target, and waits for the page to have had the event that
// sends, a scroll or a toggle: a busy machine sends it late, and a step that went on first
// changed the page before the app knew where the reader was. At most a second, since a
// change to what already is sends none.
const heard = async (target, type, act) => {
  const got = new Promise((r) => target.addEventListener(type, r, { once: true }));
  act();
  await Promise.race([got, sleep(1000)]);
};
const until = async (what, fn, ms = 15000) => {
  const end = Date.now() + ms;
  for (;;) {
    const v = fn();
    if (v) return v;
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`);
    await sleep(50);
  }
};
// soon checks what an action brings about, once it has: it waits up to ms for ok and
// then checks, with detail read at the end. A fixed pause read once failed on a slow
// runner and wasted time on a fast one. A check that something does not happen keeps
// its pause: waiting for it would pass at once.
const soon = async (name, ok, detail = () => "", ms = 3000) => {
  const end = Date.now() + ms;
  while (!ok() && Date.now() < end) await sleep(50);
  check(name, ok(), detail());
};
// still waits until the element find gives keeps its place for three looks in a row and
// is what the page has at its middle, and gives that point, for a real mouse event: one
// sent where a fixed pause after scrolling had measured it hit whatever the settling
// view had put there by then. find is asked again each time, as a redraw replaces it.
const still = async (what, find, ms = 5000) => {
  let last = "";
  let same = 0;
  return until(`${what} to hold still`, () => {
    const el = find();
    if (!el) return false;
    const r = el.getBoundingClientRect();
    const at = `${r.left},${r.top},${r.width},${r.height}`;
    same = at === last ? same + 1 : 0;
    last = at;
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    return same >= 2 && el.contains(document.elementFromPoint(x, y)) && [x, y];
  }, ms);
};
// earlyClick makes a click the moment find first gives something, as the second half of a
// double click is made when what the first one answered goes and the next moves up. It
// returns that click, once made. The app judges one by its own time, so when it is sent
// decides nothing.
const earlyClick = (find) => {
  let click = null;
  const watch = new MutationObserver(() => {
    if (!find()) return;
    watch.disconnect();
    click = new MouseEvent("click", { bubbles: true, cancelable: true, detail: 2 });
  });
  watch.observe(document.body, { subtree: true, childList: true });
  return () => click;
};
// What the page has at x, y, for a check's detail.
const atPoint = (x, y) => document.elementFromPoint(x, y)?.outerHTML.slice(0, 100) ?? "nothing";
const all = (sel, root = document) => [...root.querySelectorAll(sel)];
const withText = (sel, text, root = document) => all(sel, root).find((e) => e.textContent.includes(text));
// Icon-only controls are found by their accessible name, as VoiceOver finds them (GUI-041).
const named = (sel, name, root = document) => all(sel, root).find((e) => e.getAttribute("aria-label") === name);
const openSession = (title) => withText(".session-row", title).click();
// type puts text in a text box or a field, or chooses it in a menu, as a user does.
const type = (box, text) => {
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(box), "value").set.call(box, text);
  box.dispatchEvent(new Event(box instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
};
const activePane = () => document.querySelector(".pane-active") ?? document;
const toTheEnd = (el) => el.scrollHeight - el.scrollTop - el.clientHeight;
const step = async (name, fn) => {
  window.__appcheck.step = name;
  try {
    await fn();
  } catch (e) {
    check(name, false, e.message);
  }
};
// A turn's end, not the notices and mode or model changes shown the same way.
const endedTurns = (pane) => all(".turn-stop", pane).length;
// One turn of the demo, approving whatever it asks. Returns what the sidebar said while
// a request waited.
const turn = async (title, afterSend = () => {}, text = "go") => {
  const pane = activePane();
  const before = endedTurns(pane);
  const box = await until("the message box", () => pane.querySelector(".composer textarea"));
  box.focus();
  type(box, text);
  await sleep(50);
  (await until("Send to be enabled", () => { const b = named(".composer-actions button.primary", "Send", pane); return b && !b.disabled && b; })).click();
  afterSend();
  return turnEnds(title, pane, before);
};
// turnEnds is the rest of a turn that was sent, in a pane that had shown before so many.
const turnEnds = async (title, pane, before) => {
  let waitingLine = "";
  let cardAt = 0;
  await until("the turn to end", () => {
    const allow = pane.querySelector(".approval-buttons button.primary");
    if (allow) {
      // The row follows the session's status, which can come a moment after the request's
      // card: on CI's runner the row still said what ran (dry run of 5b1640e). What it says
      // is read once its dot shows the session waiting, or after three seconds without.
      const row = withText(".session-row", title);
      cardAt = cardAt || Date.now();
      if (!waitingLine && !row?.querySelector(".status-waiting_permission") && Date.now() - cardAt < 3000) return false;
      waitingLine = waitingLine || row?.title || "";
      waitingDot = waitingDot || row?.querySelector(".status-dot")?.getAttribute("aria-label") || "";
      allow.click();
      cardAt = 0;
    }
    return endedTurns(pane) > before;
  }, 30000);
  return waitingLine;
};
// The status dot a session's row showed while it waited for an approval, from the last turn.
let waitingDot = "";
// openPalette opens the command palette, or keeps it open, and types query into it.
const openPalette = async (query) => {
  if (!document.querySelector(".palette")) window.dispatchEvent(new KeyboardEvent("keydown", { key: "k", metaKey: true, bubbles: true }));
  const box = await until("the palette", () => document.querySelector(".palette input"), 4000);
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(box, query);
  box.dispatchEvent(new Event("input", { bubbles: true }));
  await sleep(100);
  return box;
};
