// The widths the user dragged the window's parts to (GUI-032). They belong to this
// viewer and this window's shape, so they stay in the page's storage, and every access
// is guarded: without it the parts simply keep their usual widths.

const SIDEBAR_KEY = "freeloop.sidebarWidth";
const PANEL_KEY = "freeloop.panelWidth";
// The dividers between two columns of panes and between three, remembered apart.
const SPLIT_KEYS: Record<number, readonly string[]> = {
  2: ["freeloop.paneSplit"],
  3: ["freeloop.paneSplitLeft", "freeloop.paneSplitRight"],
};

// The conversation beside a panel keeps this much, as does a pane beside another.
const ROOM = 280;
export const PANE_ROOM = 300;

export const SIDEBAR_MIN = 180;
export const PANEL_MIN = 260;

// clampSidebar keeps the sidebar readable, and from taking most of the window.
export function clampSidebar(px: number, windowWidth: number): number {
  return Math.round(Math.max(SIDEBAR_MIN, Math.min(px, Math.max(SIDEBAR_MIN, windowWidth / 2))));
}

// sidebarMax is the widest clampSidebar lets it be.
export function sidebarMax(windowWidth: number): number {
  return clampSidebar(Infinity, windowWidth);
}

// clampPanel leaves the conversation room beside the panel.
export function clampPanel(px: number, available: number): number {
  return Math.round(Math.max(PANEL_MIN, Math.min(px, Math.max(PANEL_MIN, available - ROOM))));
}

export function panelMax(available: number): number {
  return clampPanel(Infinity, available);
}

// A split is where a divider between two columns of panes stands, as a share of the
// width, so there is one fewer than there are columns. evenSplits has columns alike.
export function evenSplits(columns: number): number[] {
  return Array.from({ length: columns - 1 }, (_, i) => (i + 1) / columns);
}

// columnShares is how much of the width each column takes.
export function columnShares(splits: readonly number[]): number[] {
  return [...splits, 1].map((end, i) => end - (i > 0 ? splits[i - 1] : 0));
}

// leastShare is the least a column of panes may take.
function leastShare(columns: number, width: number): number {
  return width > 0 ? Math.min(1 / columns, PANE_ROOM / width) : 1 / columns;
}

// clampSplits keeps every column of panes usable.
export function clampSplits(splits: readonly number[], width: number): number[] {
  const least = leastShare(splits.length + 1, width);
  const out: number[] = [];
  splits.forEach((split, i) => {
    const before = i > 0 ? out[i - 1] : 0;
    const columnsAfter = splits.length - i;
    out.push(Math.max(before + least, Math.min(split, 1 - columnsAfter * least)));
  });
  return out;
}

// splitBounds is how far left and right divider i can go, the others staying.
export function splitBounds(splits: readonly number[], i: number, width: number): [number, number] {
  const least = leastShare(splits.length + 1, width);
  const before = i > 0 ? splits[i - 1] : 0;
  const after = i < splits.length - 1 ? splits[i + 1] : 1;
  return [before + least, after - least];
}

// moveSplit moves divider i alone, as far as the columns beside it let it.
export function moveSplit(splits: readonly number[], i: number, to: number, width: number): number[] {
  const [min, max] = splitBounds(splits, i, width);
  return splits.map((split, j) => (j === i ? Math.max(min, Math.min(to, max)) : split));
}

function stored(key: string): number | null {
  try {
    const raw = localStorage.getItem(key);
    const n = raw === null ? NaN : Number(raw);
    return Number.isFinite(n) && n > 0 ? n : null;
  } catch {
    return null;
  }
}

function remember(key: string, value: number | null) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, String(value));
  } catch {
    // Only a convenience: it is back to the usual width next time.
  }
}

export const storedSidebar = () => stored(SIDEBAR_KEY);
export const rememberSidebar = (px: number | null) => remember(SIDEBAR_KEY, px);
export const storedPanel = () => stored(PANEL_KEY);
// storedSplits is the dividers kept for so many columns, or null unless all of them are.
export function storedSplits(columns: 2 | 3): number[] | null {
  const splits = SPLIT_KEYS[columns].map((key) => stored(key) ?? 1);
  return splits.every((split) => split < 1) ? splits : null;
}
export function rememberSplits(columns: 2 | 3, splits: readonly number[] | null) {
  SPLIT_KEYS[columns].forEach((key, i) => remember(key, splits ? splits[i] : null));
}

// setPanelWidth applies a panel width to the whole window, since whichever pane is active
// shows the panel; null goes back to its usual width, which depends on the tab.
export function setPanelWidth(px: number | null) {
  if (px === null) document.documentElement.style.removeProperty("--panel-width");
  else document.documentElement.style.setProperty("--panel-width", `${px}px`);
  remember(PANEL_KEY, px);
}
