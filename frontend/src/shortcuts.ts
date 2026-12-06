import { isMac, keyLabel, chord, systemName } from "./platform.ts";
import { t, type PlainKey } from "./i18n.ts";

// Keyboard shortcuts for the approval card (GUI-006). Single letters work
// when no text field has focus; the ⌘ forms (Ctrl on Windows and Linux) work
// everywhere, the composer included, so an approval can be answered without
// leaving it.

export { ariaKeys, keyLabel } from "./platform.ts";

export type ApprovalKind = "allow_once" | "allow_always" | "reject";

export interface Keys {
  key: string;
  metaKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}

// The approval card's letters and the app's own shortcuts can be changed
// (SET-006); these are what they start as. A global one is written like
// "Meta+K", modifiers in the order Meta, Ctrl, Alt, Shift. Meta is the primary
// key: ⌘ on a Mac, Ctrl on Windows and Linux, so a config.yaml means the same
// on each. Outside a Mac, Ctrl is the primary key and is written Meta, and the
// Windows or Super key is written Super.
export interface ShortcutInfo {
  id: string;
  // A catalogue key (GUI-048).
  label: PlainKey;
  key: string;
  // A letter works only outside text fields, and on the approval card.
  letter?: boolean;
}

function pane(id: string, label: PlainKey, arrow: string): ShortcutInfo {
  return {
    id,
    label,
    get key() {
      return `${isMac ? "Ctrl" : "Alt"}+Shift+${arrow}`;
    },
  };
}

export const SHORTCUTS: ShortcutInfo[] = [
  { id: "palette", label: "shortcut.palette", key: "Meta+K" },
  { id: "settings", label: "shortcut.settings", key: "Meta+," },
  { id: "attention", label: "shortcut.attention", key: "Meta+0" },
  { id: "textLarger", label: "shortcut.textLarger", key: "Meta++" },
  { id: "textSmaller", label: "shortcut.textSmaller", key: "Meta+-" },
  // Starts and stops voice input in the message box (GUI-050).
  { id: "dictate", label: "shortcut.dictate", key: "Meta+Shift+D" },
  // ⌃⇧ and an arrow on a Mac. Elsewhere Ctrl+Shift and an arrow selects a word in a
  // text field, so Alt+Shift and an arrow.
  pane("paneLeft", "shortcut.paneLeft", "ArrowLeft"),
  pane("paneRight", "shortcut.paneRight", "ArrowRight"),
  pane("paneUp", "shortcut.paneUp", "ArrowUp"),
  pane("paneDown", "shortcut.paneDown", "ArrowDown"),
  { id: "allow_once", label: "shortcut.allowOnce", key: "y", letter: true },
  { id: "allow_always", label: "shortcut.allowAlways", key: "a", letter: true },
  { id: "reject", label: "shortcut.reject", key: "n", letter: true },
];

// Keys the system or the app's fixed shortcuts need: edit commands, closing and
// hiding, ⌘1 to ⌘9 for the sessions listed first. Ctrl+Y is redo outside a Mac.
const RESERVED_KEYS = ["C", "V", "X", "A", "Z", "Shift+Z", "Q", "W", "H", "M", "F", "R", "1", "2", "3", "4", "5", "6", "7", "8", "9"];
function reserved(combo: string): boolean {
  return [...RESERVED_KEYS, ...(isMac ? [] : ["Y"])].some((k) => combo === `Meta+${k}`);
}

// normal writes a binding the way a key press is written on this system: outside a
// Mac, Ctrl is the primary key, Meta.
function normal(binding: string): string {
  if (isMac || !binding.includes("Ctrl")) return binding;
  const parts = binding.endsWith("++") ? [...binding.slice(0, -2).split("+"), "+"] : binding.split("+");
  const key = parts.pop()!;
  const mods = new Set(parts.map((p) => (p === "Ctrl" ? "Meta" : p)));
  return [...["Meta", "Super", "Alt", "Shift"].filter((m) => mods.has(m)), key].join("+");
}

export type Bindings = Record<string, string | undefined>;

let bindings: Bindings = {};

// setBindings takes the user's changes from config.yaml.
// One edited by hand into something unusable, such as ⌘C, is ignored.
export function setBindings(b: Bindings | undefined | null) {
  const given = b ?? {};
  bindings = {};
  for (const [id, key] of Object.entries(given)) {
    const info = SHORTCUTS.find((s) => s.id === id);
    if (info && key && !bindingProblem(id, info.letter ? key.toUpperCase() : normal(key), given)) bindings[id] = info.letter ? key : normal(key);
  }
}

export function bindingOf(id: string): string {
  return bindings[id] || SHORTCUTS.find((s) => s.id === id)?.key || "";
}

// defaultKey is what a shortcut starts as, on this system.
export function defaultKey(id: string): string {
  return SHORTCUTS.find((s) => s.id === id)?.key ?? "";
}

// comboOf writes a key press in the form bindings use.
export function comboOf(k: Keys): string {
  if (["Meta", "Control", "Alt", "Shift", "OS"].includes(k.key)) return "";
  const parts = [];
  if (isMac) {
    if (k.metaKey) parts.push("Meta");
    if (k.ctrlKey) parts.push("Ctrl");
  } else {
    if (k.ctrlKey) parts.push("Meta");
    if (k.metaKey) parts.push("Super");
  }
  if (k.altKey) parts.push("Alt");
  if (k.shiftKey) parts.push("Shift");
  parts.push(k.key.length === 1 ? k.key.toUpperCase() : k.key);
  return parts.join("+");
}

// The text size keys as keyboards have them, taken while the shortcut is its default:
// ⌘+ is ⌘= with Shift on a US keyboard, its own key on a German one and ⌘⇧1 on a Swiss
// one, where = is ⌘⇧0; - with Shift is _ (NFR-A11Y-002).
const SPELLINGS: Record<string, string[]> = {
  textLarger: ["Meta++", "Meta+Shift++", "Meta+=", "Meta+Shift+="],
  textSmaller: ["Meta+-", "Meta+Shift+-", "Meta+_", "Meta+Shift+_"],
};

// combosOf lists the key presses a shortcut takes, given the bindings in current.
function combosOf(id: string, current: Bindings): string[] {
  const set = current[id];
  return set ? [normal(set)] : (SPELLINGS[id] ?? [normal(defaultKey(id))]);
}

// pressed reports a key press matching a global shortcut.
export function pressed(k: Keys, id: string): boolean {
  return combosOf(id, bindings).includes(comboOf(k));
}

// bindingProblem says why a key cannot be used for a shortcut, or "".
export function bindingProblem(id: string, combo: string, current: Bindings): string {
  const info = SHORTCUTS.find((s) => s.id === id);
  if (!info || !combo) return t("shortcuts.problem.pressKey");
  if (info.letter) {
    if (!/^[A-Z]$/.test(combo)) return t("shortcuts.problem.letter");
  } else {
    // Alt with a letter types a character on a Mac and opens a menu elsewhere, so
    // Alt goes only with a named key such as an arrow.
    const key = combo.endsWith("++") ? "+" : combo.slice(combo.lastIndexOf("+") + 1);
    if (!/(^|\+)(Meta|Ctrl)\+/.test(combo) && !(/(^|\+)Alt\+/.test(combo) && key.length > 1)) {
      return t(isMac ? "shortcuts.problem.modifierMac" : "shortcuts.problem.modifier");
    }
    if (reserved(normal(combo))) return t("shortcuts.problem.reserved", { key: keyLabel(combo), system: systemName() });
  }
  const wanted = info.letter ? combo.toLowerCase() : normal(combo);
  const taken = SHORTCUTS.find((s) => s.id !== id && (info.letter ? (current[s.id] || s.key) === wanted : combosOf(s.id, current).includes(wanted)));
  return taken ? t("shortcuts.problem.taken", { key: keyLabel(wanted), label: t(taken.label) }) : "";
}

export function approvalHint(kind: ApprovalKind): string {
  return t("approval.hint", { letter: bindingOf(kind).toUpperCase(), chord: approvalChord(kind) });
}

// approvalChord is the fixed form of an approval shortcut: ⌘↩, ⌘⇧↩ and ⌘⇧⌫ on a
// Mac, Ctrl+Enter, Ctrl+Shift+Enter and Ctrl+Shift+Backspace elsewhere.
export function approvalChord(kind: ApprovalKind): string {
  return kind === "allow_once" ? chord("Enter") : kind === "allow_always" ? chord("Enter", true) : chord("Backspace", true);
}

// A card ignores shortcuts this long after it becomes the one they answer and, in the
// conversation, after it comes into view (ApprovalSight), so a key pressed for
// something else cannot approve a call nobody has read.
export const APPROVAL_GRACE_MS = 400;

// KeyPress is a key event as the approval keys read it.
export interface KeyPress extends Keys {
  repeat: boolean;
  defaultPrevented: boolean;
  isComposing: boolean;
}

// approvalKey is the guard every approval key passes, on the conversation's card and
// in Attention alike (GUI-006, GUI-017). It names the answer a key press asks for, or
// null: a held key's repeats, a key another handler took or one composing text, and
// any key while a dialog covers what it would answer ask for none. A key pressed
// within APPROVAL_GRACE_MS of the request becoming the one the keys answer is early:
// the caller takes it, so it types nothing, and answers nothing. since and now are on
// the page's clock (approvalClock), now the key's own time (keyTime).
export function approvalKey(k: KeyPress, at: { inField: boolean; covered: boolean; since: number; now: number }): { kind: ApprovalKind; early: boolean } | null {
  if (k.repeat || k.defaultPrevented || k.isComposing || at.covered) return null;
  const kind = approvalShortcut(k, at.inField);
  return kind && { kind, early: at.now - at.since < APPROVAL_GRACE_MS };
}

// approvalClock is the page's clock, performance.now(), which a key's own time shares.
export const approvalClock = () => performance.now();

// keyTime is when a key was pressed, by the event's own time: a second press that
// waited behind a busy moment is judged by when it was pressed, not by when it was
// handled, which once came 1.8 s later and answered the next request. An event
// without a time falls back to now.
export function keyTime(e: { timeStamp: number }): number {
  return e.timeStamp > 0 ? e.timeStamp : approvalClock();
}

// Box is where something stands on the page, top to bottom, as a bounding rectangle
// gives it.
export interface Box {
  top: number;
  bottom: number;
}

// A rectangle's edge may sit a fraction of a pixel outside what holds it.
const EDGE = 1;

// approvalShows is the rule for a request's card being on screen, which the approval
// keys need before they answer it (issue 107): a key must never decide what the user
// has not seen. The card is the approval block (what is asked, the note and the
// buttons), area the conversation's visible part, and open is false when a collapsed
// tool card holds it. It shows when it is not in a collapsed card and the whole block
// lies inside the area; a block taller than the area shows once its buttons lie wholly
// inside it. Something with no height is not drawn, so it does not show.
export function approvalShows(at: { card: Box | null; buttons: Box | null; area: Box | null; open: boolean }): boolean {
  const { card, buttons, area } = at;
  if (!at.open || !card || !buttons || !area) return false;
  if (card.bottom <= card.top || buttons.bottom <= buttons.top || area.bottom <= area.top) return false;
  const inside = (b: Box) => b.top >= area.top - EDGE && b.bottom <= area.bottom + EDGE;
  if (inside(card)) return true;
  return card.bottom - card.top > area.bottom - area.top && inside(buttons);
}

// approvalSide says where a request out of view is, for the control that scrolls to
// it: above when it begins above the visible area, else below.
export function approvalSide(of: Box, area: Box): "above" | "below" {
  return of.top < area.top ? "above" : "below";
}

// ApprovalSight remembers which request the approval keys answer and since when its
// card has been showing: the grace period runs from when the card came into view, by
// the request's ID. So a redraw, such as a note being typed, does not start it again;
// a second request on the same tool call starts its own, though the card's element is
// the same; and a card that left the view and came back starts it anew.
export class ApprovalSight {
  #id: string | null = null;
  #since = 0;

  // note says which request the keys would answer now and whether its card shows. It
  // returns since when that request has been showing, or null when none is: then the
  // keys answer nothing.
  note(id: string | null, shows: boolean, now: number): number | null {
    if (id === null || !shows) {
      this.#id = null;
      return null;
    }
    if (id !== this.#id) {
      this.#id = id;
      this.#since = now;
    }
    return this.#since;
  }
}

export function approvalShortcut(k: Keys, inField: boolean): ApprovalKind | null {
  const primary = isMac ? k.metaKey : k.ctrlKey;
  const other = isMac ? k.ctrlKey : k.metaKey;
  if (other || k.altKey) return null;
  if (primary) {
    if (k.key === "Enter") return k.shiftKey ? "allow_always" : "allow_once";
    if (k.key === "Backspace" && k.shiftKey) return "reject";
    return null;
  }
  if (inField || k.shiftKey) return null;
  const letter = k.key.toLowerCase();
  for (const kind of ["allow_once", "allow_always", "reject"] as const) {
    if (bindingOf(kind) === letter) return kind;
  }
  return null;
}

// optionKind maps a permission option's kind onto a shortcut.
export function optionKind(kind: string): ApprovalKind | null {
  if (kind === "allow_once" || kind === "allow_always") return kind;
  return kind.startsWith("reject") ? "reject" : null;
}

// optionLabel names an approval button after what it does. An external agent
// chooses its options' names as well as their kinds, and only the kind counts: a
// button it named "Deny" with the kind allow_always allowed the call.
export function optionLabel(kind: string, name: string): string {
  switch (kind) {
    case "allow_once":
      return t("approval.allowOnce");
    case "allow_always":
      return t("approval.allowAlways");
    case "reject_once":
      return t("approval.deny");
    case "reject_always":
      return t("approval.alwaysDeny");
  }
  return name;
}

export function isTextField(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  return el.isContentEditable || el.tagName === "INPUT" || el.tagName === "TEXTAREA" || el.tagName === "SELECT";
}

// coveredByDialog reports a modal dialog open over el, such as the palette: the
// approval keys answer nothing under one.
export function coveredByDialog(el: Element | null): boolean {
  return [...document.querySelectorAll('[aria-modal="true"]')].some((d) => !el || !d.contains(el));
}

// formLabel names a form's buttons (MCP-008, HRN-021): it answers, or it is skipped.
// The kind decides, as for any approval.
export function formLabel(kind: string): string {
  return t(kind.startsWith("allow") ? "approval.send" : "approval.skip");
}

