import { useEffect, useEffectEvent, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { createPortal } from "react-dom";
import { CloseIcon } from "./icons.tsx";
import { t } from "./i18n.ts";
import { fitView, isFitted, panBy, toggleView, wheelFactor, zoomAt, ZOOM_STEP, type PictureView, type Point, type Size } from "./pictureZoom.ts";
import { useModalFocus } from "./useModalFocus.ts";

// PictureViewer shows a picture over the whole window, to read a screenshot to its
// corners (SES-015). It is drawn at the top of the document: in the transcript an
// item's content-visibility, and in a split pane the pane's container query, confine
// and clip anything fixed inside them, which kept the old view to the message's own
// box. It opens fitted; scrolling or a pinch zooms where the pointer is, a drag moves
// the picture, a double-click goes between fitted and its own size, and + - 0 and the
// arrows do the same from the keyboard. Escape, Close or a click beside it closes it.

export default function PictureViewer({ src, alt, onClose }: { src: string; alt: string; onClose: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const stage = useRef<HTMLDivElement>(null);
  const [pic, setPic] = useState<Size | null>(null);
  const [room, setRoom] = useState<Size>({ w: window.innerWidth, h: window.innerHeight });
  const [view, setView] = useState<PictureView | null>(null);
  const [dragging, setDragging] = useState(false);
  // The dialog itself takes the focus, so the keys work at once and no button looks chosen.
  useModalFocus(box, false);

  // A resize fits a fitted picture again and keeps a zoomed one in bounds.
  const measure = useEffectEvent(() => {
    const el = stage.current;
    if (!el) return;
    const next = { w: el.clientWidth, h: el.clientHeight };
    setRoom(next);
    if (pic && view) setView(isFitted(view, pic, room) ? fitView(pic, next) : panBy(view, 0, 0, pic, next));
  });
  useEffect(() => {
    measure();
    const onResize = () => measure();
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  // From the view as it is now: a trackpad sends several wheel events a frame.
  const zoom = (scale: (s: number) => number, at?: Point) => {
    if (!pic) return;
    setView((v) => v && zoomAt(v, scale(v.scale), at ?? { x: room.w / 2, y: room.h / 2 }, pic, room));
  };
  const point = (e: { clientX: number; clientY: number }): Point => {
    const r = stage.current?.getBoundingClientRect();
    return { x: e.clientX - (r?.left ?? 0), y: e.clientY - (r?.top ?? 0) };
  };

  // Wheel and pinch events need a listener that is not passive, to keep the page from
  // scrolling or zooming itself. WebKit gives a trackpad's pinch as gesture events with
  // a scale from the gesture's start; elsewhere it is a wheel event with Ctrl held.
  const pinch = useRef<number | null>(null);
  const onWheel = useEffectEvent((e: WheelEvent) => {
    e.preventDefault();
    if (pinch.current !== null && e.ctrlKey) return;
    const f = wheelFactor(e.deltaY, e.deltaMode, e.ctrlKey);
    zoom((s) => s * f, point(e));
  });
  const onGesture = useEffectEvent((e: Event) => {
    e.preventDefault();
    const g = e as Event & { scale?: number; clientX?: number; clientY?: number };
    if (e.type === "gesturestart") pinch.current = view?.scale ?? null;
    else if (e.type === "gestureend") pinch.current = null;
    else if (pinch.current !== null && g.scale) {
      const from = pinch.current;
      zoom(() => from * (g.scale ?? 1), g.clientX === undefined ? undefined : point({ clientX: g.clientX, clientY: g.clientY ?? 0 }));
    }
  });
  useEffect(() => {
    const el = stage.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => onWheel(e);
    const gesture = (e: Event) => onGesture(e);
    el.addEventListener("wheel", wheel, { passive: false });
    for (const type of ["gesturestart", "gesturechange", "gestureend"]) el.addEventListener(type, gesture);
    return () => {
      el.removeEventListener("wheel", wheel);
      for (const type of ["gesturestart", "gesturechange", "gestureend"]) el.removeEventListener(type, gesture);
    };
  }, []);

  // A drag moves the picture; a click beside it, not moved, closes the view.
  const drag = useRef<{ id: number; x: number; y: number; moved: boolean; onPicture: boolean } | null>(null);
  const down = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    drag.current = { id: e.pointerId, x: e.clientX, y: e.clientY, moved: false, onPicture: e.target instanceof HTMLImageElement };
    e.currentTarget.setPointerCapture(e.pointerId);
  };
  const move = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current;
    if (!d || d.id !== e.pointerId) return;
    const dx = e.clientX - d.x;
    const dy = e.clientY - d.y;
    if (!d.moved && Math.hypot(dx, dy) < 4) return;
    if (!d.moved) setDragging(true);
    d.moved = true;
    d.x = e.clientX;
    d.y = e.clientY;
    if (pic) setView((v) => v && panBy(v, dx, dy, pic, room));
  };
  const up = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current;
    if (!d || d.id !== e.pointerId) return;
    drag.current = null;
    setDragging(false);
    if (!d.moved && !d.onPicture) onClose();
  };

  const key = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const step = Math.max(40, Math.min(room.w, room.h) / 10);
    switch (e.key) {
      case "Escape":
        onClose();
        break;
      case "+":
      case "=":
        zoom((s) => s * ZOOM_STEP);
        break;
      case "-":
      case "_":
        zoom((s) => s / ZOOM_STEP);
        break;
      case "0":
        if (pic) setView(fitView(pic, room));
        break;
      case "ArrowLeft":
      case "ArrowRight":
      case "ArrowUp":
      case "ArrowDown":
        if (!pic) return;
        {
          const dx = e.key === "ArrowLeft" ? step : e.key === "ArrowRight" ? -step : 0;
          const dy = e.key === "ArrowUp" ? step : e.key === "ArrowDown" ? -step : 0;
          setView((v) => v && panBy(v, dx, dy, pic, room));
        }
        break;
      default:
        return;
    }
    // The window's own shortcuts do not see a key the view used.
    e.preventDefault();
    e.stopPropagation();
  };

  const movable = !!pic && !!view && (pic.w * view.scale > room.w + 0.5 || pic.h * view.scale > room.h + 0.5);
  const viewer = (
    <div ref={box} className="picture-view" role="dialog" aria-modal="true" aria-label={t("transcript.picture.dialog")} tabIndex={-1} onKeyDown={key}>
      <div
        ref={stage}
        className={dragging ? "picture-stage picture-dragging" : movable ? "picture-stage picture-movable" : "picture-stage"}
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={up}
        onPointerCancel={up}
        onDoubleClick={(e) => pic && view && setView(toggleView(view, point(e), pic, room))}
      >
        <img
          src={src}
          alt={alt}
          draggable={false}
          style={view && pic ? { width: pic.w * view.scale, height: pic.h * view.scale, transform: `translate(${view.x}px,${view.y}px)` } : { visibility: "hidden" }}
          onLoad={(e) => {
            const size = { w: e.currentTarget.naturalWidth, h: e.currentTarget.naturalHeight };
            setPic(size);
            setView(fitView(size, room));
          }}
        />
      </div>
      <div className="picture-tools">
        <button onClick={() => zoom((s) => s / ZOOM_STEP)} aria-label={t("transcript.picture.zoomOut")} title={t("transcript.picture.zoomOut")}>
          −
        </button>
        <span className="picture-zoom">{view ? t("transcript.picture.zoom", { percent: Math.round(view.scale * 100) }) : ""}</span>
        <button onClick={() => zoom((s) => s * ZOOM_STEP)} aria-label={t("transcript.picture.zoomIn")} title={t("transcript.picture.zoomIn")}>
          +
        </button>
        <button onClick={() => pic && setView(fitView(pic, room))}>{t("transcript.picture.fit")}</button>
        <button onClick={onClose} aria-label={t("transcript.picture.close")} title={t("transcript.picture.close")}>
          <CloseIcon />
        </button>
      </div>
      <p className="picture-hint">{t("transcript.picture.hint")}</p>
    </div>
  );
  return createPortal(viewer, document.body);
}
