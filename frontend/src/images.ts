// Pictures in prompts (SES-015): the limits the page holds them to before
// they reach the engine. Pure, so images.test.ts covers it; the canvas work
// is in imageprep.ts.

export const MAX_IMAGES = 10;
// A picture is scaled down only as far as current models read it: Claude's
// high-resolution models (4.7 and later) take up to 2,576 px on the longer
// side and 4,784 patches of 28×28 px, and scale anything larger down
// themselves; others scale it to what they read. Fitting it here to the same
// rule keeps a screenshot's text as sharp as those models can see it, and
// within every provider's limit, also Anthropic's 3,000 px for a request of
// more than twenty pictures.
export const MAX_SIDE = 2576;
export const MAX_PATCHES = 4784;
const PATCH = 28;
export const MAX_BYTES = 3_750_000;
export const IMAGE_TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp"];

// patches is what a picture of w×h costs a model that reads it in 28 px patches.
export function patches(w: number, h: number): number {
  return Math.ceil(w / PATCH) * Math.ceil(h / PATCH);
}

function fits(w: number, h: number, side: number, most: number): boolean {
  return Math.ceil(w / PATCH) * PATCH <= side && Math.ceil(h / PATCH) * PATCH <= side && patches(w, h) <= most;
}

// fit returns the size a picture of w×h is drawn at: unchanged when it
// fits, else the largest size of its shape within side and most patches,
// as Anthropic's reference for how Claude resizes a picture computes it.
export function fit(w: number, h: number, side = MAX_SIDE, most = MAX_PATCHES): { w: number; h: number } {
  if (fits(w, h, side, most)) return { w, h };
  if (h > w) {
    const t = fit(h, w, side, most);
    return { w: t.h, h: t.w };
  }
  const shape = w / h;
  const short = (long: number) => Math.max(1, roundHalfEven(long / shape));
  let lo = 1;
  let hi = w;
  while (lo + 1 < hi) {
    const mid = Math.floor((lo + hi) / 2);
    if (fits(mid, short(mid), side, most)) lo = mid;
    else hi = mid;
  }
  return { w: lo, h: short(lo) };
}

// roundHalfEven rounds a tie to the even neighbour, as the API does.
function roundHalfEven(x: number): number {
  const f = Math.floor(x);
  if (x - f !== 0.5) return Math.round(x);
  return f % 2 === 0 ? f : f + 1;
}

// keepAsIs reports whether a picture can go unchanged.
export function keepAsIs(type: string, bytes: number, w: number, h: number): boolean {
  return IMAGE_TYPES.includes(type) && bytes <= MAX_BYTES && fits(w, h, MAX_SIDE, MAX_PATCHES);
}

// halvings returns the sizes a picture is drawn at on its way from w×h down
// to to: halved while more than half is still to go, so no step skips pixels
// and thin strokes, such as a screenshot's text, survive.
export function halvings(w: number, h: number, to: { w: number; h: number }): { w: number; h: number }[] {
  const out: { w: number; h: number }[] = [];
  while (w / 2 > to.w && h / 2 > to.h) {
    w = Math.round(w / 2);
    h = Math.round(h / 2);
    out.push({ w, h });
  }
  out.push(to);
  return out;
}

// room returns how many of n new pictures fit beside have already attached.
export function room(have: number, n: number): number {
  return Math.max(0, Math.min(n, MAX_IMAGES - have));
}

// The pictures a user message carried, read from the session's attachments once and kept
// for the rest of the app's run. A read that failed is not kept: the next view to show
// the picture asks again.
const kept = new Map<string, string>();

// keptPicture is a picture already read, as a data URL.
export function keptPicture(key: string): string | undefined {
  return kept.get(key);
}

// readPicture reads a picture and keeps it. Only an image type is shown as a picture:
// anything else fails.
export async function readPicture(key: string, read: () => Promise<{ mediaType: string; data: string }>): Promise<string> {
  const have = kept.get(key);
  if (have) return have;
  const a = await read();
  if (!a.mediaType.startsWith("image/")) throw new TypeError(a.mediaType);
  const url = `data:${a.mediaType};base64,${a.data}`;
  kept.set(key, url);
  return url;
}
