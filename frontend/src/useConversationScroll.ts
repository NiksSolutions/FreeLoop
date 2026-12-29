// How a session's conversation scrolls (GUI-003, issue 046): it follows the end as it
// grows, unless the reader scrolled up or a search hit is shown; it draws its last items,
// and earlier or later ones as the reader nears the top or the bottom; and it scrolls to
// a search hit. Taken out of SessionView.tsx, which gives it the view, the search hit and
// the box the items are found in, and wires what this returns to the conversation.
import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState, type RefObject } from "react";
import type { viewOf } from "./transcript.ts";
import { itemForSeq } from "./search.ts";
import { around, endFor, shownFrom, startFor } from "./shownRuns.ts";
import { drawOnce, HOLD_PLACE, READER_PAUSE, settledPlace } from "./scrollPlace.ts";

type View = ReturnType<typeof viewOf>;

// layoutBox is the component's own ref, the same object at every render, so the effects
// that list it run as they did when it was a ref of theirs.
export function useConversationScroll({ view, focus, layoutBox }: { view: View; focus?: { seq: number; n: number }; layoutBox: RefObject<HTMLDivElement | null> }) {
  // Follow the conversation as it grows, unless the reader scrolled up or a search
  // hit is shown.
  const holdBottom = useRef(false);
  const conversation = useRef<HTMLDivElement>(null);
  const lastTop = useRef(0);
  // When the reader last touched the conversation and last moved up, and whether they
  // still are: new content waits while they do.
  const lastInput = useRef(-Infinity);
  const lastUp = useRef(-Infinity);
  const pointerDown = useRef(false);
  const settle = useRef<ReturnType<typeof setTimeout> | null>(null);
  const toTheEnd = (el: HTMLElement) => el.scrollHeight - el.scrollTop - el.clientHeight;
  const followEnd = () => {
    const el = conversation.current;
    if (!el || holdBottom.current || pointerDown.current || performance.now() - lastUp.current < READER_PAUSE) return;
    el.scrollTop = el.scrollHeight;
  };
  const readerInput = () => {
    lastInput.current = performance.now();
  };
  // The reader moved up, or may have: their input can scroll something else or nothing,
  // so where the view ends up decides.
  const readerMovedUp = () => {
    readerInput();
    lastUp.current = performance.now();
    if (settle.current) clearTimeout(settle.current);
    settle.current = setTimeout(() => {
      const el = conversation.current;
      if (!el) return;
      holdBottom.current = settledPlace(holdBottom.current, toTheEnd(el));
      followEnd();
    }, READER_PAUSE);
  };
  // Before the frame is drawn, so the view never shows itself away from the end.
  useLayoutEffect(followEnd, [view]);
  // The conversation changes size without any event too: the composer grows, a pane
  // becomes active and shows its controls, a hidden tab comes back. So do its items: one
  // has a placeholder height until first drawn, and a picture or a card can grow later.
  useEffect(() => {
    const el = conversation.current;
    if (!el) return;
    const resized = new ResizeObserver(followEnd);
    resized.observe(el);
    for (const item of el.children) resized.observe(item, { box: "border-box" });
    const items = new MutationObserver((changes) => {
      for (const c of changes) {
        c.addedNodes.forEach((n) => n instanceof Element && resized.observe(n, { box: "border-box" }));
        c.removedNodes.forEach((n) => n instanceof Element && resized.unobserve(n));
      }
    });
    items.observe(el, { childList: true });
    const hold = () => {
      holdBottom.current = true;
    };
    el.addEventListener(HOLD_PLACE, hold);
    const released = () => {
      pointerDown.current = false;
    };
    // WebKit may not report the release of a scroll bar.
    const moved = (e: PointerEvent) => {
      if (e.buttons === 0) pointerDown.current = false;
    };
    window.addEventListener("pointerup", released);
    window.addEventListener("pointercancel", released);
    window.addEventListener("pointermove", moved);
    return () => {
      resized.disconnect();
      items.disconnect();
      el.removeEventListener(HOLD_PLACE, hold);
      if (settle.current) clearTimeout(settle.current);
      window.removeEventListener("pointerup", released);
      window.removeEventListener("pointercancel", released);
      window.removeEventListener("pointermove", moved);
    };
  }, []);
  useEffect(() => (conversation.current ? drawOnce(conversation.current) : undefined), []);

  // The conversation draws its last items, and earlier ones as the reader nears the top
  // (shownRuns.ts, issue 046). from is the key of the first item drawn, kept once there,
  // so what arrives before or after it moves nothing on screen.
  const [from, setFrom] = useState<string | null>(null);
  const start = shownFrom(view.runs, from);
  // After a jump far back, until is the key of the first item not drawn, and later ones
  // are drawn as the reader nears the bottom; null draws to the end and follows it.
  const [until, setUntil] = useState<string | null>(null);
  const end = until === null ? view.runs.length : Math.max(shownFrom(view.runs, until), start + 1);
  const drawnRuns = start > 0 || end < view.runs.length ? view.runs.slice(start, end) : view.runs;
  const firstDrawn = view.runs[start]?.items[0]?.key ?? null;
  useEffect(() => {
    if (firstDrawn !== null && firstDrawn !== from) setFrom(firstDrawn);
  }, [firstDrawn, from]);
  // The app check reads when the conversation was first drawn, through the probe App.tsx
  // describes: a layout effect runs where timers in a window behind others wait a second.
  useLayoutEffect(() => {
    const probe = (window as unknown as { __freeloopCount?: { drawn?: number } }).__freeloopCount;
    if (probe && probe.drawn === undefined && drawnRuns.length > 0) probe.drawn = performance.now();
  });
  // Earlier items are drawn with the place kept: what was drawn first stays where it was
  // on screen, whatever else changes in the same moment (a jump also draws later items).
  const keepPlace = useRef<{ el: Element; top: number } | null>(null);
  const drawEarlier = () => {
    const box = conversation.current;
    if (!box || start === 0 || keepPlace.current !== null) return;
    const first = [...box.children].find((c) => c.matches("[data-item], details.tool-run"));
    keepPlace.current = first ? { el: first, top: first.getBoundingClientRect().top } : null;
    setFrom(view.runs[startFor(view.runs, start)].items[0].key);
  };
  const drawLater = () => {
    if (until === null) return;
    const next = endFor(view.runs, end);
    setUntil(next >= view.runs.length ? null : view.runs[next].items[0].key);
  };
  // Back to the end, which the view follows again.
  const drawTheEnd = () => {
    holdBottom.current = false;
    setUntil(null);
    setFrom(null);
  };
  useLayoutEffect(() => {
    const box = conversation.current;
    const kept = keepPlace.current;
    if (!box || !kept) return;
    keepPlace.current = null;
    if (kept.el.isConnected) box.scrollTop += kept.el.getBoundingClientRect().top - kept.top;
  }, [from]);
  // What is drawn fills two screens at least, so there is something to scroll up into.
  const fillEarlier = useEffectEvent(() => {
    const el = conversation.current;
    if (el && start > 0 && el.scrollHeight < 2 * el.clientHeight) drawEarlier();
  });
  useEffect(() => {
    fillEarlier();
  }, [start, view.runs]);

  // Scroll to a search hit once its item is there and mark it for a moment. n is the
  // jump's, so a second one to the same item scrolls and marks again.
  const [focused, setFocused] = useState<{ key: string; n: number } | null>(null);
  const shown = useRef(0);
  // A search hit from outside, or a link in the panel.
  const aims = useRef(0);
  const [aim, setAim] = useState<{ seq: number; n: number } | null>(null);
  useEffect(() => {
    if (focus) setAim({ seq: focus.seq, n: ++aims.current });
  }, [focus]);
  useEffect(() => {
    if (!aim || shown.current === aim.n) return;
    const key = itemForSeq(view.items, aim.seq);
    if (!key) return;
    // An item not drawn is drawn first, with what is around it; this runs again once it is.
    const at = shownFrom(view.runs, key);
    if (at < start || at >= end) {
      const near = around(view.runs, at);
      setFrom(view.runs[near.start].items[0].key);
      setUntil(near.end >= view.runs.length ? null : view.runs[near.end].items[0].key);
      return;
    }
    const el = layoutBox.current?.querySelector<HTMLElement>(`[data-item="${key}"]`);
    if (!el) return;
    shown.current = aim.n;
    holdBottom.current = true;
    setFocused({ key, n: aim.n });
  }, [aim, view.items, view.runs, start, end, layoutBox]);
  // The mark goes by a timer of its own: the effect above runs again with every event of
  // a session at work, which ended the timer it had and set none.
  useEffect(() => {
    if (!focused) return;
    const timer = setTimeout(() => setFocused(null), 2500);
    return () => clearTimeout(timer);
  }, [focused]);
  // The hit is scrolled to once it is drawn as found: in a run of tool calls, that is what
  // opens the run, and before it the item has no place on the page to scroll to.
  useLayoutEffect(() => {
    if (!focused) return;
    const el = layoutBox.current?.querySelector<HTMLElement>(`[data-item="${focused.key}"]`);
    if (!el) return;
    el.scrollIntoView({ block: "center" });
    // Items above have estimated heights until drawn; scroll again once they settle.
    const again = setTimeout(() => el.scrollIntoView({ block: "center" }), 80);
    return () => clearTimeout(again);
  }, [focused, layoutBox]);

  return { holdBottom, conversation, lastTop, lastInput, pointerDown, readerInput, readerMovedUp, toTheEnd, start, until, drawnRuns, drawEarlier, drawLater, drawTheEnd, focused: focused?.key ?? null, setAim, aims };
}
