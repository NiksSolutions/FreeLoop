import { useEffect, useEffectEvent, type RefObject } from "react";

// useDismiss closes a <details> menu on a click outside it and on Escape, which returns
// focus to its summary, as a Mac menu does.
export function useDismiss(ref: RefObject<HTMLDetailsElement | null>) {
  useEffect(() => {
    const outside = (e: PointerEvent) => {
      const menu = ref.current;
      if (menu?.open && !menu.contains(e.target as Node)) menu.open = false;
    };
    const escape = (e: KeyboardEvent) => {
      const menu = ref.current;
      if (!menu?.open || e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      menu.open = false;
      menu.querySelector("summary")?.focus();
    };
    window.addEventListener("pointerdown", outside, true);
    window.addEventListener("keydown", escape, true);
    return () => {
      window.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("keydown", escape, true);
    };
  }, [ref]);
}

// outsideAll says a click's target is in none of parts: not the menu, nor the button
// that opens it, which toggles it itself.
export function outsideAll(target: unknown, parts: readonly ({ contains(node: unknown): boolean } | null | undefined)[]): boolean {
  return !parts.some((p) => p?.contains(target));
}

// useDismissOpen closes a menu that state keeps open, such as the composer's resource
// picker, on a click outside it and its button, as useDismiss does for a <details> one.
export function useDismissOpen(open: boolean, menu: RefObject<HTMLElement | null>, button: RefObject<HTMLElement | null>, close: () => void) {
  const shut = useEffectEvent(close);
  useEffect(() => {
    if (!open) return;
    const outside = (e: PointerEvent) => {
      if (outsideAll(e.target, [menu.current, button.current])) shut();
    };
    window.addEventListener("pointerdown", outside, true);
    return () => window.removeEventListener("pointerdown", outside, true);
  }, [open, menu, button]);
}
