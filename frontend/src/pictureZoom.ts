// The zoom and place of a picture in the full-window view (SES-015, PictureViewer.tsx):
// scale is screen pixels per picture pixel, x and y where the picture's top left
// corner is in the view. A zoom keeps the picture's point under the pointer where it
// is, to the last pixel: one that also kept the picture centred, or its edges at the
// view's, slid away from a corner while the picture was narrower than the window. The
// picture only has to cover the middle of the view, so it never wanders off and any
// corner can be brought to the middle of the screen; fitted, it is centred.

export interface PictureView {
  scale: number;
  x: number;
  y: number;
}

export interface Size {
  w: number;
  h: number;
}

export interface Point {
  x: number;
  y: number;
}

// The room left around a fitted picture.
export const MARGIN = 24;
// The most a picture is enlarged: eight screen pixels to one of its own.
export const MAX_SCALE = 8;
// What + and - and the toolbar's buttons zoom by.
export const ZOOM_STEP = 1.25;

// fitScale shows the whole picture in the view, and a small one at its own size,
// never enlarged past it.
export function fitScale(pic: Size, view: Size): number {
  if (pic.w <= 0 || pic.h <= 0) return 1;
  return Math.max(0.01, Math.min(1, (view.w - 2 * MARGIN) / pic.w, (view.h - 2 * MARGIN) / pic.h));
}

// fitView is the picture fitted and centred, as the view opens.
export function fitView(pic: Size, view: Size): PictureView {
  const scale = fitScale(pic, view);
  return { scale, x: (view.w - pic.w * scale) / 2, y: (view.h - pic.h * scale) / 2 };
}

// clampView keeps the middle of the view on the picture, on both axes.
export function clampView(v: PictureView, pic: Size, view: Size): PictureView {
  const axis = (at: number, size: number, room: number) => Math.min(room / 2, Math.max(room / 2 - size, at));
  return { scale: v.scale, x: axis(v.x, pic.w * v.scale, view.w), y: axis(v.y, pic.h * v.scale, view.h) };
}

// zoomAt zooms to scale, held between fitted and MAX_SCALE, keeping the picture's
// point under at where it is: the pointer for a scroll or a pinch, the middle for a key.
// Zoomed all the way out, the picture is fitted and centred again.
export function zoomAt(v: PictureView, scale: number, at: Point, pic: Size, view: Size): PictureView {
  const fit = fitScale(pic, view);
  if (scale <= fit) return fitView(pic, view);
  const next = Math.min(MAX_SCALE, scale);
  const px = (at.x - v.x) / v.scale;
  const py = (at.y - v.y) / v.scale;
  return clampView({ scale: next, x: at.x - px * next, y: at.y - py * next }, pic, view);
}

// panBy moves the picture by dx and dy, until an edge reaches the middle of the view.
export function panBy(v: PictureView, dx: number, dy: number, pic: Size, view: Size): PictureView {
  return clampView({ scale: v.scale, x: v.x + dx, y: v.y + dy }, pic, view);
}

// isFitted reports a view at its fitted scale, which a resize of the window fits again.
export function isFitted(v: PictureView, pic: Size, view: Size): boolean {
  return Math.abs(v.scale - fitScale(pic, view)) < 1e-6;
}

// toggleView is a double-click's view: from fitted to the picture's own size, or
// twice the fitted size for a picture already shown at its own, around at; from any
// other zoom back to fitted.
export function toggleView(v: PictureView, at: Point, pic: Size, view: Size): PictureView {
  const fit = fitScale(pic, view);
  if (!isFitted(v, pic, view)) return fitView(pic, view);
  return zoomAt(v, fit < 1 ? 1 : 2 * fit, at, pic, view);
}

// wheelFactor is what one wheel event zooms by: scrolling up or away zooms in. A pinch
// on a trackpad comes as a wheel event with Ctrl held and small steps, so it counts
// for more; a mouse wheel that scrolls by lines counts each line as 16 pixels.
export function wheelFactor(deltaY: number, deltaMode: number, pinch: boolean): number {
  const pixels = deltaMode === 1 ? deltaY * 16 : deltaMode === 2 ? deltaY * 400 : deltaY;
  const step = Math.max(-200, Math.min(200, pixels));
  return Math.exp(-step * (pinch ? 0.01 : 0.002));
}
