// Whether a request's card is on screen (issue 107). The approval keys answer only a
// card the user can see, the grace period runs from when it came into view, and a
// request waiting out of view is announced at the conversation's edge. The rule and
// the grace are pure functions in shortcuts.ts; this reads the page for them.
import { useEffect, useEffectEvent, useLayoutEffect, useState, type RefObject } from "react";
import { ApprovalSight, approvalClock, approvalShows, approvalSide, type Box } from "./shortcuts.ts";

// Where a pane's first waiting card is: on screen, or out of view above or below.
export type ApprovalPlace = "shown" | "above" | "below";

// The request the approval keys answer, the first waiting card of the active pane
// (GUI-017), and since when it has been showing.
const sight = new ApprovalSight();

// firstApproval finds the first waiting card under root.
export function firstApproval(root: ParentNode | null): HTMLElement | null {
  return (root ?? document).querySelector<HTMLElement>(".approval");
}

// visibleArea is the part of the conversation that holds card which the window shows.
function visibleArea(card: Element): Box {
  const box = card.closest(".conversation")?.getBoundingClientRect();
  const page = { top: 0, bottom: window.innerHeight };
  return box ? { top: Math.max(box.top, page.top), bottom: Math.min(box.bottom, page.bottom) } : page;
}

// approvalPlace measures where a waiting card is, by the rule approvalShows states.
export function approvalPlace(card: HTMLElement): ApprovalPlace {
  const area = visibleArea(card);
  let open = true;
  for (let d = card.parentElement?.closest("details"); d; d = d.parentElement?.closest("details")) {
    if (!d.open) open = false;
  }
  const buttons = card.querySelector(".approval-buttons") ?? card;
  if (approvalShows({ card: card.getBoundingClientRect(), buttons: buttons.getBoundingClientRect(), area, open })) return "shown";
  // Which side it is on goes by its buttons or, where they are not drawn (a collapsed
  // card, an item the page has not laid out), by the nearest thing around them that is.
  let stand: Element = buttons;
  while (stand.getBoundingClientRect().height === 0 && stand.parentElement && !stand.parentElement.classList.contains("conversation")) stand = stand.parentElement;
  return approvalSide(stand.getBoundingClientRect(), area);
}

// noteApprovalTarget looks again at the card the keys answer, after what can change it
// or whether it shows: a card appearing or answered, another request on the same call,
// another pane becoming the active one, scrolling, a card opened or closed.
export function noteApprovalTarget() {
  const card = firstApproval(document.querySelector(".pane-active"));
  sight.note(card?.dataset.request ?? null, !!card && approvalPlace(card) === "shown", approvalClock());
}

// approvalSince is since when card's request has been showing, measured now, for a key
// pressed at `now`; null when it does not show, and then a key answers nothing. A card
// first found showing by the key itself has shown since that key, so the key is early.
export function approvalSince(card: HTMLElement, now: number): number | null {
  return sight.note(card.dataset.request ?? null, approvalPlace(card) === "shown", now);
}

// revealApproval scrolls a waiting card into view, opening a collapsed card that holds
// it. It decides nothing: the grace period then runs from when the card shows.
export function revealApproval(card: HTMLElement) {
  for (let d = card.parentElement?.closest("details"); d; d = d.parentElement?.closest("details")) {
    if (!d.open) d.open = true;
  }
  const area = visibleArea(card);
  // A card taller than the view is shown by its buttons, as the rule has it.
  if (card.getBoundingClientRect().height <= area.bottom - area.top) card.scrollIntoView({ block: "center" });
  else (card.querySelector(".approval-buttons") ?? card).scrollIntoView({ block: "end" });
}

// How often a pane with a request waiting looks again at where its card is: what moves
// a card without an event (a picture above it loading) is rare, and must still be seen.
const LOOK_AGAIN_MS = 250;

// useApprovalPlace follows where the first waiting card of a conversation is, for the
// control that announces a request out of view. waiting is how many requests wait and
// fallback says where the first is when it is not drawn at all. It measures after each
// render, on scrolling, on a card opening or closing, on the conversation changing
// size, and a few times a second while a request waits; each look also tells the
// approval keys what they answer (noteApprovalTarget).
export function useApprovalPlace(conversation: RefObject<HTMLElement | null>, waiting: number, fallback: "above" | "below"): ApprovalPlace {
  const [place, setPlace] = useState<ApprovalPlace>("shown");
  const look = useEffectEvent(() => {
    noteApprovalTarget();
    if (waiting === 0) return setPlace("shown");
    const box = conversation.current;
    if (!box) return;
    const card = firstApproval(box);
    setPlace(card ? approvalPlace(card) : fallback);
  });
  useLayoutEffect(() => {
    look();
  });
  const waits = waiting > 0;
  useEffect(() => {
    const box = conversation.current;
    if (!box || !waits) return;
    const resized = new ResizeObserver(() => look());
    resized.observe(box);
    const seen = () => look();
    box.addEventListener("scroll", seen, { passive: true });
    // A toggle does not bubble.
    box.addEventListener("toggle", seen, true);
    const timer = setInterval(seen, LOOK_AGAIN_MS);
    return () => {
      resized.disconnect();
      box.removeEventListener("scroll", seen);
      box.removeEventListener("toggle", seen, true);
      clearInterval(timer);
    };
  }, [conversation, waits]);
  return place;
}
