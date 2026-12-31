// A card that asks for an answer takes no click until it has stood where it is for a
// moment (GUI-006). Answering one takes it away and the next moves up, under the pointer
// in time for the second click of a double click, which allowed a call nobody had read. So
// does a row of a list, such as a rule that was deleted.
import { useEffect, useEffectEvent, useState, type MouseEvent, type RefObject } from "react";
import { approvalClock, coveredByDialog, keyTime } from "./shortcuts.ts";

// As long as macOS and Windows let a double click take, unless the user set another time.
export const CLICK_GRACE_MS = 500;

// How far a card may drift and still stand where it did: less than a button is high, so
// no other one has come under the pointer.
const DRIFT = 12;

// How long after the user's wheel or finger a card still moves because of them. Rolling on
// by itself, the page keeps sending scrolls closer together than this.
const OWN_SCROLL_MS = 150;

interface Place {
  left: number;
  top: number;
  // How far everything around the card is scrolled.
  scrolled: number;
}

// Standing remembers whose card is where in the window, and since when.
export class Standing {
  #id = "";
  #at: Place | null = null;
  #since = 0;
  #scrolled = -Infinity;

  // note says where the card of request id is now, or null while it takes no click, and
  // returns since when it has stood there.
  note(id: string, at: Place | null, now: number): number {
    const was = this.#at;
    const beside = at && was && id === this.#id && Math.abs(at.left - was.left) <= DRIFT;
    if (beside && Math.abs(at.top - was.top) <= DRIFT) return this.#since;
    // Scrolled by the user, it stands where they brought it, unless the page around it
    // changed as well: a finger that wobbles as it taps scrolls nothing.
    const brought = beside && now - this.#scrolled < OWN_SCROLL_MS && Math.abs(at.top + at.scrolled - was.top - was.scrolled) <= DRIFT;
    this.#id = id;
    this.#at = at;
    if (!brought) this.#since = now;
    return this.#since;
  }

  // scrolls says that the user turned the wheel or moved a finger, or, rolling, that
  // something scrolled, which is theirs only while it follows on from them.
  scrolls(now: number, rolling: boolean) {
    if (!rolling || now - this.#scrolled < OWN_SCROLL_MS) this.#scrolled = now;
  }
}

// clickCounts is the guard a click on a card passes, as approvalKey is a key's: since is
// when the card came to stand where it is, and the click is judged by when it was made
// (keyTime). One from the keyboard or a screen reader (detail 0) goes to the button it is
// meant for, wherever that stands.
export function clickCounts(e: { detail: number; timeStamp: number }, since: number): boolean {
  return e.detail === 0 || keyTime(e) - since >= CLICK_GRACE_MS;
}

// placeOf measures where a card is: nowhere while it is not drawn or a dialog is over it.
function placeOf(card: HTMLElement | null): Place | null {
  if (!card || coveredByDialog(card)) return null;
  const { left, top, height } = card.getBoundingClientRect();
  if (height === 0) return null;
  let scrolled = 0;
  for (let box = card.parentElement; box; box = box.parentElement) scrolled += box.scrollTop;
  return { left, top, scrolled };
}

const SCROLLING = ["wheel", "touchmove", "scroll"];

// How often a card looks again at where it is, for what moves it without a change to the
// page: a picture that has loaded, another size of the window.
const LOOK_AGAIN_MS = 250;

// useSteady gives a card its onClickCapture, which keeps an early click from the card's
// buttons. id is the request the card is for, none while it shows none; for a list it is
// what the list holds.
export function useSteady(card: RefObject<HTMLElement | null>, id = ""): (e: MouseEvent) => void {
  const [standing] = useState(() => new Standing());
  const look = () => standing.note(id, placeOf(card.current), approvalClock());
  const lookNow = useEffectEvent(look);
  useEffect(() => {
    if (id === "") return;
    const seen = () => void lookNow();
    seen();
    // Seen as it happens, or the moment would start late and a click that was meant would
    // be lost: mostly another card goes or closes, and this one is not drawn again for that.
    const changed = new MutationObserver(seen);
    changed.observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true });
    const scrolled = (e: Event) => {
      standing.scrolls(approvalClock(), e.type === "scroll");
      seen();
    };
    // Captured, since scrolling does not bubble.
    for (const type of SCROLLING) window.addEventListener(type, scrolled, { capture: true, passive: true });
    const timer = setInterval(seen, LOOK_AGAIN_MS);
    return () => {
      changed.disconnect();
      for (const type of SCROLLING) window.removeEventListener(type, scrolled, { capture: true });
      clearInterval(timer);
    };
  }, [id, standing]);
  return (e) => {
    // Only a button answers. A form's choices are seen, and can be changed, before it is sent.
    if (!(e.target instanceof Element && e.target.closest("button")) || clickCounts(e, look())) return;
    e.preventDefault();
    e.stopPropagation();
  };
}
